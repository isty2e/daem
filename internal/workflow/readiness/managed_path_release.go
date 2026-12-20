package readiness

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// PathRelease keeps the selected owner and the transition together. Only the
// ordinary assessment sees the projected epoch; the writer needs the original.
type PathRelease struct {
	reconcileprojection.ManagedPathRelease
	After           durable.Snapshot
	ScriptChanges   []reconcile.HookAssetChange
	Owner           stateauthority.Authority
	Carriers        []durablecarrier.ManagedCarrierIdentity
	GlobalClaims    *durablecarrier.OwnRelease
	remainingClaims durablecarrier.GlobalCarrierClaims
}

func PlanPathRelease(ctx context.Context, input Input) (*PathRelease, error) {
	if input.Environment.Unmanaged().Empty() {
		return nil, nil
	}
	return planRelease(ctx, input, desired.UnmanagedSet{})
}

// PlanLocalRelease has no ordinary remainder. Even a retry with no
// remaining claims must establish the owner and the selected exclusions.
func PlanLocalRelease(ctx context.Context, input Input, units desired.UnmanagedSet) (*PathRelease, error) {
	if !input.SelectedProjections.Restricted() || units.Empty() {
		return nil, fmt.Errorf("release requires selected exclusions")
	}
	release, err := planRelease(ctx, input, units)
	if err != nil {
		return nil, err
	}
	retired := make(map[topology.SubjectID]bool, len(release.Retiring))
	for _, row := range release.Retiring {
		retired[row.Subject()] = true
	}
	for _, subject := range input.SelectedProjections.Subjects() {
		if !retired[subject] {
			return nil, fmt.Errorf("%q must remain managed; use ordinary apply to reconcile its users", subject)
		}
	}
	return release, nil
}

func planRelease(ctx context.Context, input Input, localUnits desired.UnmanagedSet) (*PathRelease, error) {
	local := !localUnits.Empty()
	var kind entity.Kind
	if local {
		kind = localUnits.Units()[0].Resource().Kind()
	}
	if input.PersistenceEpoch == nil {
		return nil, fmt.Errorf("management release requires selected State")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}
	targets, err := reconciliationTargets(input.Selection)
	if err != nil {
		return nil, err
	}
	paths := slices.DeleteFunc(before.ManagedPaths(), func(row durable.ManagedPathState) bool {
		return aggregate.IsAgentConfigDocumentSubject(row.Subject()) || row.Scope() == target.ScopeProject && !row.IsHookAsset()
	})
	if local && kind != entity.KindHook {
		paths = slices.DeleteFunc(paths, func(row durable.ManagedPathState) bool { return !input.SelectedProjections.Includes(row.Subject()) })
	}

	// Resolve ownership by address, without reading a retiring file or tree.
	registry, err := loadOutputRegistry(ctx, input.Paths)
	if err != nil {
		return nil, err
	}
	settings, err := selectSettingReleases(ctx, input, before, targets, local)
	if err != nil {
		return nil, err
	}
	own, err := ownershipobserve.Build(ownershipobserve.Input{
		Paths: input.Paths, Resolver: ownershipobserve.DestinationResolver(input.Resolver),
		StatePaths: paths, RecordedAggregates: settings.ordinary,
		Selection: input.Selection, Registry: registry,
	})
	if err != nil {
		return nil, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return nil, err
	}
	if err := own.ObserveRegistrations(ctx, input.Paths, before, budget); err != nil {
		return nil, err
	}
	for _, item := range own.Observations {
		if item.Destination().OrdinaryHome() != output.RootCodexHome {
			continue
		}
		home, err := assessOrdinaryCodexHome(ctx, input.Paths, before, budget)
		if err != nil {
			return nil, err
		}
		home.apply(&own.ControlFacts)
		break
	}
	selected := reconcileprojection.ManagedPathReleaseInput{
		Context: input.Context,
		Paths:   before.ManagedPaths(), SelectedTargets: targets, SelectedProjections: input.SelectedProjections, Control: control.Checks{Owner: own.Owner, Facts: own.ControlFacts},
	}
	var plan reconcileprojection.ManagedPathRelease
	if !local || kind == entity.KindInstructions || kind == entity.KindSkill {
		expectations, err := managedPathExpectations(input.Environment, input.Lockfile.Locked)
		if err != nil {
			return nil, err
		}
		if local {
			excluded, err := lockrefine.ExcludedPathPlacements(input.Environment)
			if err != nil {
				return nil, err
			}
			transition, err := reconcileprojection.PlanManagedPathRelease(selected, excluded, expectations)
			if err != nil {
				return nil, err
			}
			plan = transition
		} else {
			plan, err = planPathRelease(input.Environment, input.Lockfile.Locked, selected, expectations)
			if err != nil {
				return nil, err
			}
		}
	}
	var evidence observe.SettingRelease
	for _, member := range settings.members {
		if !member.Selected || member.Authority == setting.RecordOnly {
			continue
		}
		if err := own.ObserveRelease(&evidence, registry, member.Document, member.Unit); err != nil {
			return nil, err
		}
	}
	if err := settings.include(ctx, own.Owner, own.ControlFacts, evidence, &plan); err != nil {
		return nil, err
	}
	installed, err := includeHookAssetReleases(input, before.ManagedAggregates(), selected, &plan)
	if err != nil {
		return nil, err
	}
	if plan.Outputs != nil {
		if err := plan.Outputs.RequireBefore(registry); err != nil {
			return nil, err
		}
	}
	release := &PathRelease{ManagedPathRelease: plan, Owner: own.Owner}
	if err := release.project(before, installed); err != nil {
		return nil, err
	}
	if local || !input.SelectedProjections.Restricted() {
		units := input.Environment.Unmanaged()
		if local {
			units = localUnits
		}
		if err := release.includeCarriers(ctx, input, units); err != nil {
			return nil, err
		}
	}
	if !local && len(release.Retiring) == 0 && len(release.Carriers) == 0 {
		return nil, nil
	}
	if !input.PersistenceEpoch.owner.ExactEqual(own.Owner) {
		return nil, fmt.Errorf("management owner changed since State was read")
	}
	return release, nil
}

func includeHookAssetReleases(input Input, records []durable.ManagedAggregateState, selected reconcileprojection.ManagedPathReleaseInput, plan *reconcileprojection.ManagedPathRelease) (reconcile.HookAssetUses, error) {
	excluded := make(map[topology.SubjectID]bool)
	for _, unit := range input.Environment.Unmanaged().Units() {
		if unit.Resource().Kind() != entity.KindHookAsset {
			continue
		}
		subject, err := topologyhook.AssetSubjectID(unit.Resource(), unit.Scope())
		if err != nil {
			return nil, err
		}
		excluded[subject] = true
	}
	if len(excluded) == 0 && !slices.ContainsFunc(plan.Retiring, func(row reconcile.PathRelease) bool {
		id, _ := topologyprojection.EntityID(row.Subject())
		return id.Kind() == entity.KindHook
	}) {
		return nil, nil
	}

	assets, err := recordedHookAssets(selected.Paths, input.Resolver)
	if err != nil {
		return nil, err
	}
	installed, err := assets.installedUses(records, input.Codecs)
	if err != nil {
		return nil, err
	}
	return installed, plan.IncludeHookAssetReleases(selected, excluded, installed)
}

// Project all approved departures together. Rights and last-use decisions
// have already been made; only this adapter needs the complete State.
func (release *PathRelease) project(before durable.Snapshot, installed reconcile.HookAssetUses) error {
	subjects := make([]topology.SubjectID, len(release.Retiring))
	for i, row := range release.Retiring {
		subjects[i] = row.Subject()
	}
	after, err := before.WithoutManagedProjections(subjects)
	if err != nil {
		return err
	}
	if len(release.RetainedScripts) != 0 {
		paths := after.ManagedPaths()
		positions := make(map[topology.SubjectID]int, len(paths))
		for i, path := range paths {
			positions[path.Subject()] = i
		}
		for _, update := range release.RetainedScripts {
			i, ok := positions[update.Subject()]
			if !ok || paths[i].Destination() != update.Destination() {
				return fmt.Errorf("missing installation for retained script %q", update.Subject())
			}
			paths[i] = update
		}
		after, err = after.WithManagedPaths(paths)
		if err != nil {
			return err
		}
	}
	release.After = after
	if len(installed) != 0 {
		release.ScriptChanges = reconcile.ReleasedScripts(scriptInventory(before), scriptInventory(after), installed, release.Retiring)
	}
	return nil
}

func (release PathRelease) RemainingInput(input Input) Input {
	projected := *input.PersistenceEpoch
	projected.currentState = release.After
	projected.releasing = release.Outputs
	if release.GlobalClaims != nil {
		projected.globalCarrierClaims = release.remainingClaims
	}
	input.PersistenceEpoch = &projected
	return input
}

func ordinaryPathExpectations(
	environment desired.Environment,
	locked lock.LockedSection,
	input reconcileprojection.ManagedPathReleaseInput,
) ([]reconcileprojection.ManagedPathExpectation, reconcileprojection.ManagedPathConstraints, error) {
	expectations, err := managedPathExpectations(environment, locked)
	if err != nil {
		return nil, reconcileprojection.ManagedPathConstraints{}, err
	}
	if environment.Unmanaged().Empty() {
		return expectations, reconcileprojection.ManagedPathConstraints{}, nil
	}

	release, err := planPathRelease(environment, locked, input, expectations)
	if err != nil {
		return nil, reconcileprojection.ManagedPathConstraints{}, err
	}
	// Ordinary reconciliation would treat the suppressed paths as removals.
	// It must not proceed on the pre-release snapshot.
	if len(release.Retiring) != 0 {
		return nil, reconcileprojection.ManagedPathConstraints{}, fmt.Errorf("management release required before reconciling %q", release.Retiring[0].Destination())
	}
	return expectations, release.Constraints, nil
}

func planPathRelease(
	environment desired.Environment,
	locked lock.LockedSection,
	input reconcileprojection.ManagedPathReleaseInput,
	expectations []reconcileprojection.ManagedPathExpectation,
) (reconcileprojection.ManagedPathRelease, error) {
	excluded, err := lockrefine.ExcludedPathPlacements(environment)
	if err != nil {
		return reconcileprojection.ManagedPathRelease{}, err
	}
	for _, state := range input.Paths {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() == entity.KindSkill && len(excluded[state.Subject()]) != 0 {
			if err := requireExpandedSkills(environment, locked); err != nil {
				return reconcileprojection.ManagedPathRelease{}, err
			}
			break
		}
	}
	return reconcileprojection.PlanManagedPathRelease(input, excluded, expectations)
}

// Suppressing a placement is only safe after accounting for generated users.
// A missing expansion cannot prove that another consumer has gone away.
func requireExpandedSkills(environment desired.Environment, locked lock.LockedSection) error {
	sets := environment.SkillSets()
	if len(sets) == 0 {
		return nil
	}
	children, err := locked.SkillSetChildren(nil, sets, environment.Unmanaged())
	if err != nil {
		return err
	}
	recipes := make(map[entity.ID]skill.Skill)
	for _, value := range environment.Skills() {
		recipes[value.ID()] = value
	}
	for _, child := range children {
		if recipe, present := recipes[child.ID()]; !present || !recipe.Equal(child) {
			return fmt.Errorf("missing expanded recipe for locked skill %q", child.ID().Name())
		}
	}
	return nil
}
