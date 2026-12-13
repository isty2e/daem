package readiness

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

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
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() != entity.KindInstructions && id.Kind() != entity.KindSkill {
			continue
		}
		for _, consumer := range state.ConsumerTargets() {
			if environment.Unmanaged().ExcludesResource(id, state.Scope(), consumer) {
				explicit[state.Subject()] = struct{}{}
				break
			}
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
