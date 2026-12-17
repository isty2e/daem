package readiness

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Current and prospective decisions share one assessment. A new assessment,
// including the one under the write leases, needs fresh absence observations.
type skillRemovalChecks map[topology.SubjectID]reconcile.ActionReason

type departingSkill struct {
	path      reconcile.ManagedPathDecision
	id        entity.ID
	consumers []target.Target
}

func (checks skillRemovalChecks) qualify(ctx context.Context, input assessmentPlanInput, paths []reconcile.ManagedPathDecision) error {
	sets := input.environment.SkillSets()
	if len(sets) == 0 {
		return nil
	}

	// A locked successor accounts only for the consumers that actually
	// move to it. A shared placement can lose other consumers at once.
	moving := make(map[topology.SubjectID][]target.Target)
	for _, path := range paths {
		for _, previous := range path.MoveSources() {
			for _, use := range path.Uses() {
				if use.Requested && use.Selected {
					moving[previous] = append(moving[previous], use.Target)
				}
			}
		}
	}
	var pending []departingSkill
	for _, path := range paths {
		if _, checked := checks[path.Subject()]; checked || path.Kind() != reconcile.ManagedPathRemove {
			continue
		}
		id, ok := topologyprojection.EntityID(path.Subject())
		if !ok || id.Kind() != entity.KindSkill {
			continue
		}
		departing := slices.DeleteFunc(path.PlacementConsumers(), func(consumer target.Target) bool {
			return slices.Contains(moving[path.Subject()], consumer)
		})
		if len(departing) != 0 {
			pending = append(pending, departingSkill{path: path, id: id, consumers: departing})
		}
	}
	if len(pending) != 0 {
		if err := checks.observe(ctx, input, sets, pending); err != nil {
			return err
		}
	}
	for i, path := range paths {
		if reason := checks[path.Subject()]; reason != "" && path.Kind() == reconcile.ManagedPathRemove {
			blocked, err := path.BlockSkillRemoval(reason)
			if err != nil {
				return err
			}
			paths[i] = blocked
		}
	}
	return ctx.Err()
}

// An include group supplies a child under its own name. A direct declaration
// can have a different installed name, so check both the departing use and
// the directory that another target could share.
func skillRemovalCandidates(ctx context.Context, set skill.SkillSet, policy desired.UnmanagedSet, paths []departingSkill) (map[string][]topology.SubjectID, error) {
	placements, err := lockrefine.SkillPlacements(set.Scope(), set.Targets(), set.TargetPlacements())
	if err != nil {
		return nil, err
	}
	candidates := make(map[string][]topology.SubjectID)
	targets := set.Targets()
	for _, item := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item.path.Scope() != set.Scope() {
			continue
		}
		subject := item.path.Subject()
		supplied := slices.ContainsFunc(item.consumers, func(consumer target.Target) bool {
			return slices.Contains(targets, consumer) && !policy.ExcludesResource(item.id, set.Scope(), consumer)
		})
		if supplied {
			candidates[item.id.Name()] = append(candidates[item.id.Name()], subject)
		}

		for _, placement := range placements {
			name, err := placement.ChildName(item.path.Destination())
			if err != nil || (supplied && name == item.id.Name()) {
				continue
			}
			child, err := entity.New(entity.KindSkill, name)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(placement.ConsumerTargets(), func(consumer target.Target) bool {
				return !policy.ExcludesResource(child, set.Scope(), consumer)
			}) {
				candidates[name] = append(candidates[name], subject)
				break
			}
		}
	}
	return candidates, nil
}

func (checks skillRemovalChecks) observe(ctx context.Context, input assessmentPlanInput, sets []skill.SkillSet, paths []departingSkill) error {
	budget := skill.NewExpansionBudget()
	if err := budget.CheckGroupCount(len(sets)); err != nil {
		return err
	}
	listingBudget := source.NewRootListingBudget()
	options, err := (acquisition.OperationOptions{}).WithRootListingBudget(listingBudget)
	if err != nil {
		return err
	}
	resolver, err := sourceresolution.NewResolver(input.paths)
	if err != nil {
		return err
	}
	type directory struct {
		names     []string
		available bool
	}
	roots := make(map[source.LocalSource]directory)
	for _, item := range paths {
		checks[item.path.Subject()] = ""
	}

	for _, set := range sets {
		root, local := set.Source().Local()
		if !local {
			continue
		}
		candidates, err := skillRemovalCandidates(ctx, set, input.environment.Unmanaged(), paths)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			continue
		}
		matched, err := set.MatchingCandidates(ctx, slices.Sorted(maps.Keys(candidates)), budget)
		if err != nil {
			return err
		}
		if len(matched) == 0 {
			continue
		}

		view, seen := roots[root]
		if !seen {
			if err := listingBudget.CheckRootCount(len(roots) + 1); err != nil {
				return err
			}
			listing, err := resolver.ListSourceRoot(ctx, set.Source(), options)
			if errors.Is(err, source.ErrRootListingLimitExceeded) {
				return err
			}
			if err == nil && listing.IsDirectory() && listing.ValidateFor(set.Source()) == nil {
				view = directory{names: listing.ChildNames(), available: true}
			}
			roots[root] = view
		}

		for _, name := range matched {
			_, returned := slices.BinarySearch(view.names, name)
			for _, subject := range candidates[name] {
				if returned {
					checks[subject] = reconcile.ReasonStaleLock
				} else if !view.available && checks[subject] == "" {
					checks[subject] = reconcile.ReasonMissingLiveObservation
				}
			}
		}
	}
	return ctx.Err()
}
