package desired

import (
	"slices"

	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/desired/hook"
	"github.com/isty2e/daem/internal/desired/hookasset"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/target"
)

// PathRecipeUnits returns the declared instruction and skill uses, including
// excluded targets. Selector-backed members must already be expanded.
func (environment Environment) PathRecipeUnits() []ManagementUnit {
	var units []ManagementUnit
	add := func(id entity.ID, scope target.Scope, targets []target.Target) {
		for _, consumer := range targets {
			units = append(units, ManagementUnit{resource: id, scope: scope, target: consumer})
		}
	}
	for _, value := range environment.skills {
		add(value.ID(), value.Scope(), value.Targets())
	}
	for _, value := range environment.instructions {
		add(value.ID(), value.Scope(), value.Targets())
	}
	return units
}

// RecipeUnits includes every declared resource placement before exclusions.
// It does not imply that a configuration supplies any particular key.
func (environment Environment) RecipeUnits() []ManagementUnit {
	units := environment.PathRecipeUnits()
	for _, hook := range environment.hooks {
		for _, consumer := range hook.Targets() {
			units = append(units, ManagementUnit{resource: hook.ID(), scope: hook.Scope(), target: consumer})
		}
	}
	for _, asset := range environment.hookAssets {
		units = append(units, ManagementUnit{resource: asset.ID(), scope: asset.Scope()})
	}
	for _, server := range environment.mcpServers {
		for _, binding := range server.Bindings() {
			units = append(units, ManagementUnit{resource: server.ID(), scope: binding.Scope(), target: binding.Target()})
		}
	}
	for _, extension := range environment.extensions {
		units = append(units, ManagementUnit{resource: extension.ID(), scope: extension.Scope(), target: extension.Target()})
	}
	for _, config := range environment.agentConfigs {
		units = append(units, ManagementUnit{resource: config.ID(), scope: config.Scope(), target: config.Target()})
	}
	return units
}

// ManagedHooks narrows a handler independently of the assets it references.
func (environment Environment) ManagedHooks() ([]hook.Hook, error) {
	if environment.unmanaged.Empty() {
		return environment.Hooks(), nil
	}
	var hooks []hook.Hook
	for _, value := range environment.hooks {
		consumers := environment.unmanaged.managedTargets(value.ID(), value.Scope(), value.Targets())
		if len(consumers) == 0 {
			continue
		}
		active, err := value.RestrictTargets(consumers)
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, active)
	}
	return hooks, nil
}

// ManagedHookAssets selects targetless asset recipes, not their path projections.
func (environment Environment) ManagedHookAssets() []hookasset.HookAsset {
	return slices.DeleteFunc(environment.HookAssets(), func(asset hookasset.HookAsset) bool {
		return environment.unmanaged.ExcludesResource(asset.ID(), asset.Scope(), "")
	})
}

// ManagedAgentConfigs keeps key-owned sources even when no keys remain active.
func (environment Environment) ManagedAgentConfigs() []agentconfig.Config {
	return slices.DeleteFunc(environment.AgentConfigs(), func(value agentconfig.Config) bool {
		return environment.unmanaged.ExcludesResource(value.ID(), value.Scope(), value.Target())
	})
}

// ManagedExtensions preserves the relative order of surviving declarations.
func (environment Environment) ManagedExtensions() []extension.Extension {
	return slices.DeleteFunc(environment.Extensions(), func(value extension.Extension) bool {
		return environment.unmanaged.ExcludesResource(value.ID(), value.Scope(), value.Target())
	})
}

// ManagedMCPServers keeps each active binding's own transport and backend.
// Provider declarations are separate resources.
func (environment Environment) ManagedMCPServers() ([]mcp.Server, error) {
	if environment.unmanaged.Empty() {
		return environment.MCPServers(), nil
	}
	servers := make([]mcp.Server, 0, len(environment.mcpServers))
	for _, server := range environment.mcpServers {
		bindings := slices.DeleteFunc(server.Bindings(), func(binding mcp.Binding) bool {
			return environment.unmanaged.ExcludesResource(server.ID(), binding.Scope(), binding.Target())
		})
		if len(bindings) == 0 {
			continue
		}
		active, err := mcp.New(mcp.Spec{Name: server.ID().Name(), Bindings: bindings})
		if err != nil {
			return nil, err
		}
		servers = append(servers, active)
	}
	return servers, nil
}

// ExcludesResource matches a whole resource at one placement. A key-only
// selection does not exclude the containing document.
func (set UnmanagedSet) ExcludesResource(id entity.ID, scope target.Scope, consumer target.Target) bool {
	unit := ManagementUnit{resource: id, scope: scope, target: consumer}
	return set.Resolve(unit, true) == ManagementUnmanaged
}

// ExcludesKey matches an atomic key or its entire configuration.
func (set UnmanagedSet) ExcludesKey(id entity.ID, scope target.Scope, consumer target.Target, key keypath.KeyPath) bool {
	unit := ManagementUnit{resource: id, scope: scope, target: consumer, key: key}
	return set.Resolve(unit, true) == ManagementUnmanaged
}

// ExcludesExactKey distinguishes an explicit key selection from an inherited
// whole-configuration exclusion when resolving a named release.
func (set UnmanagedSet) ExcludesExactKey(id entity.ID, scope target.Scope, consumer target.Target, key keypath.KeyPath) bool {
	return !key.IsRoot() && set.contains(ManagementUnit{resource: id, scope: scope, target: consumer, key: key})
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
