package refine

import (
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ExcludedPathUse records where an excluded target would install the resource.
// A missing recipe leaves every admitted write placement possible.
type ExcludedPathUse struct {
	Consumer target.Target
	Recipe   *realization.ManagedPathProjection
}

// ExcludedPathPlacements indexes the unfiltered recipes by every placement
// where the target could have a recorded use, including a previous location.
func ExcludedPathPlacements(environment desired.Environment) (map[topology.SubjectID][]ExcludedPathUse, error) {
	units := environment.Unmanaged().Units()
	recipes := make(map[entity.ID][]lock.LockedSubjectContract)
	for _, unit := range units {
		id := unit.Resource()
		if id.Kind() == entity.KindInstructions || id.Kind() == entity.KindSkill {
			recipes[id] = nil
		}
	}
	if len(recipes) == 0 {
		return nil, nil
	}
	for _, value := range environment.Instructions() {
		if _, needed := recipes[value.ID()]; needed {
			placements, err := InstructionsPathProjections(value)
			if err != nil {
				return nil, err
			}
			recipes[value.ID()] = placements
		}
	}
	for _, value := range environment.Skills() {
		if _, needed := recipes[value.ID()]; needed {
			placements, err := SkillPathProjections(value)
			if err != nil {
				return nil, err
			}
			recipes[value.ID()] = placements
		}
	}

	excluded := make(map[topology.SubjectID][]ExcludedPathUse)
	for _, unit := range units {
		placements, ok := recipes[unit.Resource()]
		if !ok {
			continue
		}
		use := ExcludedPathUse{Consumer: unit.Target()}
		for _, contract := range placements {
			spec, _ := contract.Realization()
			path, _ := spec.ManagedPathProjection()
			if path.Scope() == unit.Scope() && slices.Contains(path.ConsumerTargets(), unit.Target()) {
				use.Recipe = &path
				break
			}
		}
		for _, placement := range profile.Profile(unit.Target()).Placements(unit.Resource().Kind(), unit.Scope()) {
			subject, err := topologyprojection.Subject(unit.Resource(), placement.ID())
			if err != nil {
				return nil, err
			}
			excluded[subject] = append(excluded[subject], use)
		}
	}
	return excluded, nil
}
