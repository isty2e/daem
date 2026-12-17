package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

// UpdateSelection follows all movable choices unless Only names one resource.
// A selector-backed member selects its listing, never a separate child ref.
type UpdateSelection struct {
	Only *entity.ID
}

type sourceUpdate struct {
	selected map[entity.ID]bool
	groups   map[skill.SkillSetDeclarationIdentity]bool
	members  map[entity.ID]skill.SkillSetDeclarationIdentity
	retained []lock.LockedSubjectContract
	assets   []lock.LockedSubjectContract
	listings []lock.SkillListing
	inactive []lock.InactiveSkill
	expanded desired.Environment
}

func (selection UpdateSelection) includes(id entity.ID) bool {
	return selection.Only == nil || *selection.Only == id
}

// Match recipes before following any selector. Unselected artifacts need not
// be available, and must not be replaced by newer working copies.
func (selection UpdateSelection) qualify(env desired.Environment, prior lock.File, documents []nativeDocumentInput, hooks topologyhook.Model) (*sourceUpdate, error) {
	expanded, err := matchSourceRecipes(env, prior, documents, hooks)
	if err != nil {
		return nil, err
	}
	section := prior.Locked

	update := &sourceUpdate{selected: make(map[entity.ID]bool), members: make(map[entity.ID]skill.SkillSetDeclarationIdentity), expanded: expanded}
	rows := section.Subjects()
	for _, row := range rows {
		id := row.EntityID()
		pin, exact := row.ExactSupply()
		if !exact {
			continue
		}
		if link, ok := row.SkillSetMemberCorrelation(); ok {
			update.members[id] = link.DeclarationIdentity()
			continue
		}
		if !selection.includes(id) {
			continue
		}
		declared, err := source.FromID(pin.SourceID())
		if err != nil {
			return nil, err
		}
		if git, ok := declared.Git(); ok && !git.Ref().IsCommit() {
			update.selected[id] = true
		}
		if s3, ok := declared.S3(); ok && s3.VersionID() == "" && source.IsImmutableS3Version(string(pin.ResolvedRef())) {
			update.selected[id] = true
		}
	}
	for _, member := range section.InactiveSkills() {
		update.members[member.ID] = member.Declaration
	}
	if err := update.selectGroups(selection, env.SkillSets(), section); err != nil {
		return nil, err
	}
	if id := selection.Only; id != nil && !update.selected[*id] {
		return nil, fmt.Errorf("%s/%s has no movable locked version; use daem lock for working changes or edit the source declaration", id.Kind().PublicName(), id.Name())
	}

	for _, row := range rows {
		if update.selected[row.EntityID()] {
			continue
		}
		switch row.EntityID().Kind() {
		case entity.KindHookAsset:
			if _, ok := row.ExactSupply(); ok {
				update.assets = append(update.assets, row)
			}
		case entity.KindSkill, entity.KindInstructions, entity.KindAgentConfig:
			update.retained = append(update.retained, row)
		}
	}
	for _, member := range section.InactiveSkills() {
		if !update.selected[member.ID] {
			update.inactive = append(update.inactive, member)
		}
	}
	return update, nil
}

func matchSourceRecipes(env desired.Environment, prior lock.File, documents []nativeDocumentInput, hooks topologyhook.Model) (desired.Environment, error) {
	expanded, err := matchedPathRecipes(env, prior)
	if err != nil {
		return desired.Environment{}, fmt.Errorf("lock does not match the manifest; run daem lock: %w", err)
	}
	section := prior.Locked
	if prior.Version == lock.CurrentVersion {
		if err := section.CheckKeyExclusions(env.Unmanaged()); err != nil {
			return desired.Environment{}, err
		}
	}
	for _, doc := range documents {
		row, err := matchPathSupply(section, doc.config.ID(), doc.config.Source(), nil)
		if err != nil {
			return desired.Environment{}, fmt.Errorf("run daem lock: %w", err)
		}
		if placement, ok := row.AgentConfigPlacement(); !ok || placement != doc.placement {
			return desired.Environment{}, fmt.Errorf("configuration %q changed; run daem lock", doc.config.ID())
		}
	}
	assets := env.ManagedHookAssets()
	for _, asset := range assets {
		row, err := matchPathSupply(section, asset.ID(), asset.Source(), nil)
		if err != nil {
			return desired.Environment{}, fmt.Errorf("run daem lock: %w", err)
		}
		if use, ok := row.ExactFileUse(); !ok || use.Scope() != asset.Scope() || use.Executable() != asset.Executable() {
			return desired.Environment{}, fmt.Errorf("hook asset %q changed; run daem lock", asset.ID())
		}
	}
	paths, err := refine.ExpectedHookAssetPaths(assets, hooks, section)
	if err != nil {
		return desired.Environment{}, err
	}
	for _, path := range paths {
		if old, ok := section.Subject(path.SubjectID()); !ok || !old.Equal(path) {
			return desired.Environment{}, fmt.Errorf("hook asset placement changed; run daem lock")
		}
	}

	assetPaths, assetSources, configs := 0, 0, 0
	for _, row := range section.Subjects() {
		_, exact := row.ExactSupply()
		switch row.EntityID().Kind() {
		case entity.KindMCPServer:
			spec, _ := row.Realization()
			projection, _ := spec.ManagedAggregateContribution()
			switch projection.CodecContractID() {
			case aggregate.MCPCodecPiNativeStdio, aggregate.MCPCodecPiAdapterStdio:
				return desired.Environment{}, fmt.Errorf("run daem lock even if the manifest is unchanged: Pi MCP servers now request only file entries; explicit packages remain separate")
			}
		case entity.KindAgentConfig:
			if exact {
				configs++
			}
		case entity.KindHookAsset:
			if exact {
				assetSources++
			} else {
				assetPaths++
			}
		}
	}
	if configs != len(documents) || assetSources != len(assets) || assetPaths != len(paths) {
		return desired.Environment{}, fmt.Errorf("lock contains obsolete configurations or hook assets; run daem lock")
	}
	return expanded, nil
}

func (update *sourceUpdate) selectGroups(selection UpdateSelection, sets []skill.SkillSet, prior lock.LockedSection) error {
	recorded := make(map[skill.SkillSetDeclarationIdentity]lock.SkillListing)
	for _, group := range prior.SkillListings() {
		recorded[group.Declaration] = group
	}
	update.groups = make(map[skill.SkillSetDeclarationIdentity]bool)
	for i, set := range sets {
		id, err := set.DeclarationIdentity()
		if err != nil {
			return err
		}
		git, isGit := set.Source().Git()
		if isGit && !git.Ref().IsCommit() && (selection.Only == nil || update.members[*selection.Only] == id) {
			update.groups[id] = true
			continue
		}
		listing, ok := recorded[id]
		if !ok {
			// Older plans can reconstruct only what the recipe itself fixes.
			if isGit && !git.Ref().IsCommit() {
				return fmt.Errorf("skill_group[%d] has no recorded revision; preview all choices with daem update --dry-run", i)
			}
			root, err := source.SourceIDFor(set.Source())
			if err != nil {
				return err
			}
			listing = lock.SkillListing{Declaration: id, SourceID: root}
			if isGit {
				listing.Revision = artifact.ResolvedRef(git.Ref().String())
			}
		}
		update.listings = append(update.listings, listing)
	}
	for id, group := range update.members {
		if update.groups[group] {
			update.selected[id] = true
		}
	}
	return nil
}

func (update *sourceUpdate) skills(ctx context.Context, env desired.Environment, resolver acquisition.Resolver, options Options) ([]lockableSkill, []lock.InactiveSkill, []lock.SkillListing, error) {
	generated, listings, err := expandLockableSkillSetsFromListings(ctx, env.SkillSets(), update, resolver, options)
	if err != nil {
		return nil, nil, nil, err
	}
	if only := options.Discovery.Update.Only; only != nil && len(listings) > 0 {
		previous := options.Discovery.Previous.Locked
		if !slices.Contains(previous.SkillListings(), listings[0]) {
			// A new name is as much a widening as an existing sibling.
			for _, value := range update.expanded.Skills() {
				if value.ID() != *only && update.selected[value.ID()] {
					return nil, nil, nil, widerGroup(*only, value.ID())
				}
			}
			for _, child := range generated {
				if child.Resource.ID() != *only {
					return nil, nil, nil, widerGroup(*only, child.Resource.ID())
				}
			}
		}
	}

	all := slices.DeleteFunc(update.expanded.Skills(), func(value skill.Skill) bool {
		_, member := update.members[value.ID()]
		return member && update.selected[value.ID()]
	})
	if err := validateLockableSkillResources(append(all, lockableSkillResources(generated)...)); err != nil {
		return nil, nil, nil, err
	}
	for _, child := range generated {
		update.selected[child.Resource.ID()] = true
	}
	for _, value := range env.Skills() {
		if update.selected[value.ID()] {
			generated = append(generated, lockableSkill{Resource: value})
		}
	}
	active, inactive, err := activeLockableSkills(generated, env.Unmanaged())
	if err != nil {
		return nil, nil, nil, err
	}
	return active, append(update.inactive, inactive...), append(update.listings, listings...), nil
}

func widerGroup(only, other entity.ID) error {
	return fmt.Errorf("updating skill %q would also select %q from the same group; preview all changes with daem update --dry-run", only.Name(), other.Name())
}

// A legacy source row alone cannot prove that a retained key set is complete.
// Reconstruct at the recorded version and reject even a one-key difference.
func (update *sourceUpdate) verifyLegacyKeys(ctx context.Context, documents []nativeDocumentInput, resolver acquisition.Resolver, options Options, limits configdocument.Limits) error {
	prior := options.Discovery.Previous
	if prior.Version == lock.CurrentVersion {
		return nil
	}
	var verify []nativeDocumentInput
	keys := make(map[entity.ID]bool)
	for _, doc := range documents {
		if !update.selected[doc.config.ID()] && doc.placement.UsesKeyOwnership() {
			verify = append(verify, doc)
			keys[doc.config.ID()] = true
		}
	}
	if len(verify) == 0 {
		return nil
	}
	options.Discovery = &DiscoveryRequest{Previous: prior}
	results, err := resolveConcreteSources(ctx, nil, nil, nil, verify, resolver, options)
	if err != nil {
		return err
	}
	rows, err := lockResolvedNativeDocuments(ctx, verify, results.documents, limits, options)
	if err != nil {
		return err
	}
	count := 0
	for _, row := range update.retained {
		if keys[row.EntityID()] {
			count++
		}
	}
	if count != len(rows) {
		return fmt.Errorf("legacy key set changed; run daem lock")
	}
	for _, row := range rows {
		if old, ok := prior.Locked.Subject(row.SubjectID()); !ok || !row.Equal(old) {
			return fmt.Errorf("legacy configuration %q changed; run daem lock", row.EntityID())
		}
	}
	return nil
}
