package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ExplicitPathRelease identifies recorded placements selected by an exclusion.
// It does not grant release: the planner still checks every shared consumer.
func ExplicitPathRelease(unmanaged desired.UnmanagedSet, state durable.ManagedPathState) (entity.ID, bool) {
	id, _ := topologyprojection.EntityID(state.Subject())
	if id.Kind() == entity.KindInstructions || id.Kind() == entity.KindSkill {
		for _, consumer := range state.ConsumerTargets() {
			if unmanaged.ExcludesResource(id, state.Scope(), consumer) {
				return id, true
			}
		}
	}
	return entity.ID{}, false
}

// PathRelease keeps the selected owner and the transition together. Only the
// ordinary assessment sees the projected epoch; the writer needs the original.
type PathRelease struct {
	reconcileprojection.ManagedPathRelease
	Owner stateauthority.Authority
}

func PlanPathRelease(ctx context.Context, input Input) (*PathRelease, error) {
	if input.Environment.Unmanaged().Empty() {
		return nil, nil
	}
	if input.PersistenceEpoch == nil {
		return nil, fmt.Errorf("management release requires selected State")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return nil, err
	}
	expectations, err := managedPathExpectations(input.Environment, input.Lockfile.Locked)
	if err != nil {
		return nil, err
	}

	// Resolve ownership by address, without reading a retiring file or tree.
	own, err := buildOwnershipObservations(ctx, input.Paths, liveDestinationResolver(input.Resolver), nil, nil, before, input.Selection)
	if err != nil {
		return nil, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return nil, err
	}
	observations, _, err := qualifyOrdinaryCodexPlacement(ctx, input.Paths, before, own.Observations, budget)
	if err != nil {
		return nil, err
	}
	plan, err := planPathRelease(input.Environment, input.Lockfile.Locked, reconcileprojection.ManagedPathReleaseInput{
		Before: before, SelectedTargets: targets, SelectedProjections: input.SelectedProjections, Owner: own.Owner, Ownership: observations,
	}, expectations)
	if err != nil || len(plan.Retiring) == 0 {
		return nil, err
	}
	if !input.PersistenceEpoch.owner.ExactEqual(own.Owner) {
		return nil, fmt.Errorf("management owner changed since State was read")
	}
	return &PathRelease{ManagedPathRelease: plan, Owner: own.Owner}, nil
}

func (release PathRelease) RemainingInput(input Input) Input {
	projected := *input.PersistenceEpoch
	projected.currentState = release.After
	input.PersistenceEpoch = &projected
	return input
}

func ordinaryPathExpectations(
	environment desired.Environment,
	locked lock.LockedSection,
	input reconcileprojection.ManagedPathReleaseInput,
) ([]reconcileprojection.ManagedPathExpectation, error) {
	expectations, err := managedPathExpectations(environment, locked)
	if err != nil {
		return nil, err
	}
	if environment.Unmanaged().Empty() {
		return expectations, nil
	}

	release, err := planPathRelease(environment, locked, input, expectations)
	if err != nil {
		return nil, err
	}
	// Ordinary reconciliation would treat the suppressed paths as removals.
	// It must not proceed on the pre-release snapshot.
	if len(release.Retiring) != 0 {
		return nil, fmt.Errorf("management release required before reconciling %q", release.Retiring[0].Destination())
	}
	return expectations, nil
}

func planPathRelease(
	environment desired.Environment,
	locked lock.LockedSection,
	input reconcileprojection.ManagedPathReleaseInput,
	expectations []reconcileprojection.ManagedPathExpectation,
) (reconcileprojection.ManagedPathRelease, error) {
	explicit := make(map[topology.SubjectID]struct{})
	for _, state := range input.Before.ManagedPaths() {
		if _, ok := ExplicitPathRelease(environment.Unmanaged(), state); ok {
			explicit[state.Subject()] = struct{}{}
		}
	}

	release, err := reconcileprojection.PlanManagedPathRelease(input, explicit, expectations)
	if err != nil {
		return reconcileprojection.ManagedPathRelease{}, err
	}
	for _, state := range release.Retiring {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() == entity.KindSkill {
			if err := requireExpandedSkills(environment, locked); err != nil {
				return reconcileprojection.ManagedPathRelease{}, err
			}
			break
		}
	}
	return release, nil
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
