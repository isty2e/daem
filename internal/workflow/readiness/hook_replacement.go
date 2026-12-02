package readiness

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/desired/hook"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func assessHookReplacement(ctx context.Context, input Input, selection topologyprojection.HookReplacementSelection) (Assessment, error) {
	if input.PersistenceEpoch == nil {
		return Assessment{}, fmt.Errorf("selected Hook requires its persistence epoch")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return Assessment{}, err
	}
	facts, assets, err := selectedHookFacts(input, selection, true)
	if err != nil {
		return Assessment{}, err
	}
	contributions, claims, err := qualifySelectedContributions(ctx, input, before, facts)
	if err != nil {
		return Assessment{}, err
	}
	for i := range contributions {
		contributions[i].Assets = assets[contributions[i].Before.Subject()]
	}
	out, err := selectedContributionAssessment(input, before, contributions)
	out.Ownership = claims
	return out, err
}

func selectedHookFacts(input Input, selection topologyprojection.HookReplacementSelection, resolveAssets bool) (managedAggregatePlanningInputs, map[topology.SubjectID][]ReferencedHookAsset, error) {
	var facts managedAggregatePlanningInputs
	if err := selection.Validate(); err != nil {
		return facts, nil, err
	}
	values := input.Environment.Hooks()
	index := slices.IndexFunc(values, func(value hook.Hook) bool { return value.ID() == selection.Declaration() })
	if index < 0 {
		return facts, nil, fmt.Errorf("selected Hook is no longer declared")
	}
	selected := values[index]
	// Full topology retains the target set of an asset shared with other Hooks.
	model, err := topologyhook.Lower(input.Environment.HookAssets(), values)
	if err != nil {
		return facts, nil, err
	}
	portable, err := lockrefine.HookContributions(values, model, input.HookContributionEncoder)
	if err != nil {
		return facts, nil, err
	}
	assets := make(map[topology.SubjectID][]ReferencedHookAsset)
	for _, p := range model.Projections() {
		if p.EntityID() != selected.ID() || !input.Selection.Includes(p.Target()) {
			continue
		}
		index := slices.IndexFunc(portable, func(c lock.LockedSubjectContract) bool { return c.SubjectID() == p.SubjectID() })
		if index < 0 {
			return facts, nil, fmt.Errorf("selected Hook has no portable contribution")
		}
		expected := portable[index]
		locked, ok := input.Lockfile.Locked.Subject(p.SubjectID())
		if !ok || !locked.Equal(expected) {
			return facts, nil, fmt.Errorf("selected Hook does not match its locked contribution")
		}
		var item aggregate.SubjectContribution
		if !resolveAssets {
			item, ok, err = locked.ManagedAggregateContribution()
			if err != nil {
				return facts, nil, err
			}
			if !ok {
				return facts, nil, fmt.Errorf("selected Hook has no direct configuration contribution")
			}
		} else {
			command, referenced, err := selectedHookCommand(input, model, p, selected)
			if err != nil {
				return facts, nil, err
			}
			item, err = commandhook.Contribution(selected, p, command, input.HookContributionEncoder)
			if err != nil {
				return facts, nil, err
			}
			assets[p.SubjectID()] = referenced
		}
		facts.expected = append(facts.expected, expected)
		facts.desired = append(facts.desired, item)
	}
	if len(facts.desired) == 0 {
		return facts, nil, fmt.Errorf("no selected Hook placement")
	}
	return facts, assets, nil
}

func selectedHookCommand(input Input, model topologyhook.Model, projection topologyhook.Projection, selected hook.Hook) (string, []ReferencedHookAsset, error) {
	if len(selected.AssetReferences()) == 0 {
		return selected.Command(), nil, nil
	}
	if input.Resolver == nil {
		return "", nil, fmt.Errorf("selected HookAsset path resolver is unavailable")
	}
	paths := map[hook.AssetReference]string{}
	var assessments []ReferencedHookAsset
	for _, id := range model.AssetSubjectsOf(projection.SubjectID()) {
		entityID, ok := topologyprojection.EntityID(id)
		if !ok {
			return "", nil, fmt.Errorf("selected HookAsset identity is unavailable")
		}
		asset, ok := input.Lockfile.Locked.Subject(id)
		if !ok || asset.EntityID() != entityID {
			return "", nil, fmt.Errorf("selected HookAsset %q has no matching locked path", entityID.Name())
		}
		realized, ok := asset.Realization()
		if !ok {
			return "", nil, fmt.Errorf("selected HookAsset %q has no path realization", entityID.Name())
		}
		path, ok := realized.ManagedPathProjection()
		if !ok || !slices.Equal(path.ConsumerTargets(), model.ConsumerTargetsOf(id)) {
			return "", nil, fmt.Errorf("selected HookAsset %q does not match its consumer topology", entityID.Name())
		}
		resolved, err := input.Resolver(path.Destination())
		if err != nil {
			return "", nil, err
		}
		if !filepath.IsAbs(resolved) {
			return "", nil, fmt.Errorf("selected HookAsset path is not absolute")
		}
		for _, ref := range selected.AssetReferences() {
			if ref.ID() == entityID.Name() {
				paths[ref] = resolved
			}
		}
		// Path realization is not evidence of the script's live state.
		assessments = append(assessments, ReferencedHookAsset{Name: entityID.Name(), State: "unknown"})
	}
	command, err := selected.RenderCommand(paths)
	return command, assessments, err
}
