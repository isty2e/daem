package desired

import (
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/target"
)

// ExcludesResource matches a whole resource at one placement. A key-only
// selection does not exclude the containing document.
func (set UnmanagedSet) ExcludesResource(id entity.ID, scope target.Scope, consumer target.Target) bool {
	unit := ManagementUnit{resource: id, scope: scope, target: consumer}
	return set.Resolve(unit, true) == ManagementUnmanaged
}

// managedTargets narrows a copy of the recipe's targets, never the declaration.
func (set UnmanagedSet) managedTargets(id entity.ID, scope target.Scope, targets []target.Target) []target.Target {
	return slices.DeleteFunc(targets, func(consumer target.Target) bool {
		return set.ExcludesResource(id, scope, consumer)
	})
}

// ManagedSkill selects active consumers after either direct or group expansion.
// An inactive recipe supplies no installation, even if its source still exists.
func (set UnmanagedSet) ManagedSkill(value skill.Skill) (skill.Skill, bool, error) {
	if set.Empty() {
		return value, true, nil
	}
	targets := value.Targets()
	active := set.managedTargets(value.ID(), value.Scope(), targets)
	if len(active) == len(targets) {
		return value, true, nil
	}
	if len(active) == 0 {
		return skill.Skill{}, false, nil
	}

	placements := value.TargetPlacements()
	for consumer := range placements {
		if !slices.Contains(active, consumer) {
			delete(placements, consumer)
		}
	}
	selected, err := skill.New(skill.Spec{
		Name: value.ID().Name(), InstallName: value.InstallName(), Source: value.Source(),
		Targets: active, Placements: placements, Scope: value.Scope(), InstallMode: value.InstallMode(),
		Portable: value.Portable(), CompatRepair: value.CompatRepair(),
	})
	return selected, err == nil, err
}

// ManagedSkills selects from the current direct and already expanded recipes.
func (environment Environment) ManagedSkills() ([]skill.Skill, error) {
	if environment.unmanaged.Empty() {
		return environment.Skills(), nil
	}
	var recipes []skill.Skill
	for _, value := range environment.skills {
		active, managed, err := environment.unmanaged.ManagedSkill(value)
		if err != nil {
			return nil, err
		}
		if managed {
			recipes = append(recipes, active)
		}
	}
	return recipes, nil
}

// ManagedInstruction filters the consumers and their renderings together.
func (set UnmanagedSet) ManagedInstruction(value instructions.Instructions) (instructions.Instructions, bool, error) {
	if set.Empty() {
		return value, true, nil
	}
	targets := value.Targets()
	active := set.managedTargets(value.ID(), value.Scope(), targets)
	if len(active) == 0 {
		return instructions.Instructions{}, false, nil
	}
	if len(active) == len(targets) {
		return value, true, nil
	}

	renderings := value.Renderings()
	for consumer := range renderings {
		if !slices.Contains(active, consumer) {
			delete(renderings, consumer)
		}
	}
	selected, err := instructions.New(instructions.Spec{
		Name: value.ID().Name(), Source: value.Source(), Targets: active,
		Scope: value.Scope(), Renderings: renderings,
	})
	return selected, err == nil, err
}

// ManagedInstructions returns active instruction recipes without changing
// the renderings that authoring must retain for later re-selection.
func (environment Environment) ManagedInstructions() ([]instructions.Instructions, error) {
	if environment.unmanaged.Empty() {
		return environment.Instructions(), nil
	}
	var recipes []instructions.Instructions
	for _, value := range environment.instructions {
		active, managed, err := environment.unmanaged.ManagedInstruction(value)
		if err != nil {
			return nil, err
		}
		if managed {
			recipes = append(recipes, active)
		}
	}
	return recipes, nil
}
