package build

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
)

// DiscoveryRequest synchronizes with Previous unless Update selects an explicit advance.
type DiscoveryRequest struct {
	Previous *lock.File
	Update   *UpdateSelection
}

func (request *DiscoveryRequest) retainedListings() lock.File {
	if request == nil || request.Previous == nil || request.Update != nil {
		return lock.File{}
	}
	return *request.Previous
}

// A changed filter or placement still uses the same declared root. One
// unambiguous revision suffices even when groups were split or regrouped.
func listingTasks(sets []skill.SkillSet, previous lock.File) ([]sourceTask, []skill.SkillSetDeclarationIdentity, error) {
	prior := previous.Locked
	byDeclaration := make(map[skill.SkillSetDeclarationIdentity]lock.SkillListing)
	bySource := make(map[artifact.SourceID]artifact.ResolvedRef)
	ambiguous := make(map[artifact.SourceID]bool)
	for _, group := range prior.SkillListings() {
		byDeclaration[group.Declaration] = group
		if revision, found := bySource[group.SourceID]; found && revision != group.Revision {
			ambiguous[group.SourceID] = true
		}
		bySource[group.SourceID] = group.Revision
	}

	legacy := make(map[skill.SkillSetDeclarationIdentity]bool)
	if previous.Version == lock.LegacyVersion {
		for _, row := range prior.Subjects() {
			if link, ok := row.SkillSetMemberCorrelation(); ok {
				legacy[link.DeclarationIdentity()] = true
			}
		}
		for _, member := range prior.InactiveSkills() {
			legacy[member.Declaration] = true
		}
	}

	declarations := make([]skill.SkillSetDeclarationIdentity, len(sets))
	unmatched := len(legacy)
	for i, set := range sets {
		id, err := set.DeclarationIdentity()
		if err != nil {
			return nil, nil, fmt.Errorf("skill_group[%d] declaration identity: %w", i, err)
		}
		declarations[i] = id
		if legacy[id] {
			unmatched--
		}
	}

	tasks := make([]sourceTask, len(sets))
	for i, set := range sets {
		tasks[i] = newSkillGroupListTask(i, set)
		git, ok := set.Source().Git()
		if !ok || git.Ref().IsCommit() {
			continue
		}

		id := tasks[i].sourceID()
		revision, found := bySource[id]
		if exact, ok := byDeclaration[declarations[i]]; ok {
			if exact.SourceID != id {
				return nil, nil, fmt.Errorf("skill_group[%d]: recorded listing belongs to a different source", i)
			}
			revision = exact.Revision
		} else if ambiguous[id] || legacy[declarations[i]] || unmatched > 0 {
			return nil, nil, fmt.Errorf("skill_group[%d]: cannot establish the previous listing revision; preview daem update --dry-run with the matching manifest or declare a fixed commit", i)
		}
		if found {
			pinned, err := set.Source().AtRevision(id, revision)
			if err != nil {
				return nil, nil, fmt.Errorf("skill_group[%d]: %w", i, err)
			}
			tasks[i].sourceSpec = pinned
		}
	}
	return tasks, declarations, nil
}

// Rebind only after checking the backend's response to the pinned request.
// Expansion and the stored declaration continue to use the original selector.
func (result sourceTaskResult) declaredListing(set skill.SkillSet) (source.RootListing, error) {
	listing := result.listing
	if result.task.sourceSpec == set.Source() {
		return listing, nil
	}
	if err := listing.ValidateFor(result.task.sourceSpec); err != nil {
		return source.RootListing{}, err
	}
	return source.NewRootListing(set.Source(), listing.ResolvedRef(), listing.Kind(), listing.ChildNames())
}

// Correlate each reply with its own declaration even when the backend shares
// the request. Advancing may select a new version, never new content at the
// same immutable address.
func resolveInputs(ctx context.Context, resolver acquisition.Resolver, tasks []sourceTask, options Options) ([]sourceTaskResult, error) {
	request := options.Discovery
	if request == nil || request.Previous == nil || request.Previous.Locked.Len() == 0 {
		return sourceTaskResults(ctx, resolver, tasks, options)
	}

	type retainedInput struct {
		read     acquisition.LockedRead
		expected artifact.ExactIdentity
	}
	retained := make(map[int]retainedInput)
	for i, task := range tasks {
		row, found := request.Previous.Locked.ExactSupplySubject(task.entityID)
		if !found {
			continue
		}
		expected, _ := row.ExactSupply()
		if recipe, ok := row.RepairRecipe(); ok {
			expected = recipe.Input()
		}
		if task.sourceID() != expected.SourceID() {
			continue
		}
		read, err := acquisition.ReadForComparison(task.sourceSpec, expected)
		if err != nil {
			return nil, task.wrapSourceError(err)
		}
		if task.sourceSpec.Kind() == source.SourceKindLocal ||
			task.sourceSpec.Kind() == source.SourceKindS3 && !source.IsImmutableS3Version(string(expected.ResolvedRef())) {
			continue
		}
		if request.Update == nil {
			tasks[i].sourceSpec = read.Requested()
		}
		retained[i] = retainedInput{read: read, expected: expected}
	}

	results, err := sourceTaskResults(ctx, resolver, tasks, options)
	if err != nil {
		return nil, err
	}
	for i := range results {
		result := &results[i]
		input, ok := retained[i]
		if !ok || result.err != nil {
			continue
		}
		if request.Update == nil {
			result.task.sourceSpec = input.read.Declared()
			result.resolution, err = input.read.Correlate(result.resolution)
			if err != nil {
				return nil, result.task.wrapSourceError(err)
			}
		}
		observed := result.resolution.Identity()
		if request.Update != nil && result.task.sourceSpec.Kind() == source.SourceKindS3 && !source.IsImmutableS3Version(string(observed.ResolvedRef())) {
			return nil, result.task.wrapSourceError(fmt.Errorf("S3 no longer returned an immutable version; cannot advance this source"))
		}
		if observed.ResolvedRef() == input.expected.ResolvedRef() && !observed.Equal(input.expected) {
			return nil, result.task.wrapSourceError(fmt.Errorf("source differs from the recorded immutable input"))
		}
	}
	return results, nil
}

func withPathEdits(prior lock.File, section lock.LockedSection) (lock.File, error) {
	if prior.Version == lock.CurrentVersion {
		return lock.NewDiscoveryFile(section, prior.Locked.SkillListings(), prior.Locked.ExcludedKeys())
	}
	return lock.File{Version: prior.Version, Locked: section}, nil
}
