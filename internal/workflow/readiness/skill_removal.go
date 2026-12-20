package readiness

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	daempaths "github.com/isty2e/daem/internal/paths"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
)

func qualifySkillRemovals(ctx context.Context, paths daempaths.Paths, sets []skill.SkillSet, policy desired.UnmanagedSet, decisions []reconcile.ManagedPathDecision) error {
	if len(sets) == 0 {
		return ctx.Err()
	}
	pending := installation.SkillDeletions(decisions)
	if len(pending) == 0 {
		return ctx.Err()
	}
	excluded := make(map[installation.SkillUse]bool)
	for _, unit := range policy.Units() {
		if unit.Resource().Kind() == entity.KindSkill {
			excluded[installation.SkillUse{Name: unit.Resource().Name(), Scope: unit.Scope(), Target: unit.Target()}] = true
		}
	}
	checks := make(control.ReturnChecks)
	budget := skill.NewExpansionBudget()
	if err := budget.CheckGroupCount(len(sets)); err != nil {
		return err
	}
	listingBudget := source.NewRootListingBudget()
	options, err := (acquisition.OperationOptions{}).WithRootListingBudget(listingBudget)
	if err != nil {
		return err
	}
	resolver, err := sourceresolution.NewResolver(paths)
	if err != nil {
		return err
	}
	type directory struct {
		names     []string
		available bool
	}
	roots := make(map[source.LocalSource]directory)

	for _, set := range sets {
		root, local := set.Source().Local()
		if !local {
			continue
		}
		targets := set.Targets()
		placements, err := lockrefine.SkillPlacements(set.Scope(), targets, set.TargetPlacements())
		if err != nil {
			return err
		}
		candidates, err := pending.Candidates(ctx, set.Scope(), targets, placements, excluded)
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
			membership := control.Unavailable
			if view.available {
				membership = control.Absent
				if _, returned := slices.BinarySearch(view.names, name); returned {
					membership = control.Stale
				}
			}
			for _, subject := range candidates[name] {
				checks.Observe(subject, membership)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return installation.QualifySkillRemovals(decisions, checks)
}
