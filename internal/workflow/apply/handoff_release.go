package apply

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// With no manifest the only selectable authority is a recorded whole
// configuration. A missing input file or a broken symlink is not sufficient.
func (h localHandoff) retainedConfigurations(before durable.Snapshot) (desired.Environment, error) {
	var units []desired.ManagementUnit
	add := func(id entity.ID, scope target.Scope, consumer target.Target) error {
		if !h.includes(id, scope, consumer) {
			return nil
		}
		unit, err := desired.NewManagementUnit(id, scope, consumer, h.Key)
		if err != nil {
			return err
		}
		units = append(units, unit)
		return nil
	}
	for _, state := range before.ManagedPaths() {
		id, ok := topologyprojection.EntityID(state.Subject())
		if !ok || id.Kind() != entity.KindAgentConfig {
			continue
		}
		for _, consumer := range state.ConsumerTargets() {
			if err := add(id, state.Scope(), consumer); err != nil {
				return desired.Environment{}, err
			}
		}
	}
	for _, state := range before.ManagedAggregates() {
		if id, _, ok := topologyprojection.AgentConfigKeyIdentity(state.Subject()); ok {
			value := state.Contribution()
			if err := add(id, value.Scope(), value.Target()); err != nil {
				return desired.Environment{}, err
			}
		}
	}
	policy, err := desired.NewUnmanagedSet(units)
	if err != nil {
		return desired.Environment{}, err
	}
	defaults, err := desired.NewDefaults(target.ScopeProject, skill.InstallModeCopy)
	if err != nil {
		return desired.Environment{}, err
	}
	return desired.New(desired.Spec{Targets: target.SupportedTargets(), Defaults: defaults, Unmanaged: policy})
}

// An old installed child can have a surviving use under a selector even
// without a current listing. Project the named candidates, never fetch them.
func (h localHandoff) releaseSkills(env desired.Environment) (desired.Environment, error) {
	if h.kind() != entity.KindSkill || len(env.SkillSets()) == 0 {
		return env, nil
	}
	var children []skill.Skill
	for _, id := range h.Resources {
		for _, set := range env.SkillSets() {
			matched, err := set.Selects(id.Name())
			if err != nil {
				return desired.Environment{}, err
			}
			if !matched {
				continue
			}
			source, err := set.Source().Child(id.Name())
			if err != nil {
				return desired.Environment{}, err
			}
			child, err := set.Child(id.Name(), source)
			if err != nil {
				return desired.Environment{}, err
			}
			children = append(children, child)
		}
	}
	return env.WithGeneratedSkills(children)
}

func (h localHandoff) releasePolicy(env desired.Environment) (desired.UnmanagedSet, error) {
	var selected []desired.ManagementUnit
	matched := make(map[entity.ID]bool)
	for _, unit := range env.Unmanaged().Units() {
		id := unit.Resource()
		if !h.includes(id, unit.Scope(), unit.Target()) || !unit.Key().IsRoot() && unit.Key() != h.Key {
			continue
		}
		if !h.Key.IsRoot() {
			for _, config := range env.AgentConfigs() {
				if config.ID() == id && config.Scope() == unit.Scope() && config.Target() == unit.Target() && config.Ownership() != agentconfig.OwnershipKeys {
					return desired.UnmanagedSet{}, fmt.Errorf("cannot select a key of whole configuration %q", id)
				}
			}
		}
		selected = append(selected, unit)
		matched[id] = true
	}
	for _, id := range h.Resources {
		if !matched[id] {
			return desired.UnmanagedSet{}, fmt.Errorf("release requires an explicit exclusion for %q or qualifying retained configuration when the manifest is absent", id)
		}
	}
	return desired.NewUnmanagedSet(selected)
}

func (h localHandoff) selectRelease(loaded *commandContext, before durable.Snapshot) error {
	env, err := h.releaseSkills(loaded.RuntimeEnvironment)
	if err != nil {
		return err
	}
	policy, err := h.releasePolicy(env)
	if err != nil {
		return err
	}
	loaded.releaseUnits = policy
	loaded.RuntimeEnvironment = env
	excluded, err := lockrefine.ExcludedPathPlacements(env)
	if err != nil {
		return err
	}

	var subjects []topology.SubjectID
	placements := make(map[entity.ID]topology.SubjectID)
	add := func(id entity.ID, subject topology.SubjectID) error {
		if previous, ok := placements[id]; ok && previous != subject && id.Kind() != entity.KindAgentConfig {
			return ambiguousPlacement(id)
		}
		placements[id] = subject
		subjects = append(subjects, subject)
		return nil
	}
	configs := make(map[entity.ID]desired.ManagementUnit)
	for _, unit := range policy.Units() {
		id := unit.Resource()
		if id.Kind() == entity.KindAgentConfig || id.Kind() == entity.KindExtension {
			if old, ok := configs[id]; ok && (old.Scope() != unit.Scope() || old.Target() != unit.Target()) {
				return ambiguousPlacement(id)
			}
			configs[id] = unit
		}
	}
	for _, state := range before.ManagedPaths() {
		subject := state.Subject()
		id, ok := topologyprojection.EntityID(subject)
		if !ok || !h.names(id) || h.Scope != "" && state.Scope() != h.Scope {
			continue
		}
		switch {
		case realization.HasDirectPathUses(id):
			if !loaded.Selection.IncludesAny(reconcileprojection.PathExclusionTargets(state, excluded[subject])) {
				continue
			}
		case id.Kind() == entity.KindHookAsset:
			if !policy.ExcludesResource(id, state.Scope(), "") {
				continue
			}
		case id.Kind() == entity.KindAgentConfig:
			if !slices.ContainsFunc(state.ConsumerTargets(), func(t target.Target) bool {
				return policy.ExcludesKey(id, state.Scope(), t, h.Key)
			}) {
				continue
			}
			if !h.Key.IsRoot() {
				return fmt.Errorf("whole configuration %q is managed; use ordinary apply to change ownership", id)
			}
		default:
			continue
		}
		if err := add(id, subject); err != nil {
			return err
		}
	}
	for _, state := range before.ManagedAggregates() {
		subject := state.Subject()
		value := state.Contribution()
		id, key, native := topologyprojection.AgentConfigKeyIdentity(subject)
		if native {
			if !h.Key.IsRoot() && key != h.Key || !policy.ExcludesKey(id, value.Scope(), value.Target(), key) {
				continue
			}
		} else {
			if name, ok := topologymcp.ServerID(subject); ok {
				id, err = entity.New(entity.KindMCPServer, name)
				if err != nil {
					return err
				}
			} else {
				id, _ = topologyprojection.EntityID(subject)
			}
			if !policy.ExcludesResource(id, value.Scope(), value.Target()) {
				continue
			}
		}
		if err := add(id, subject); err != nil {
			return err
		}
	}
	loaded.SelectedProjections, err = reconcile.NewSelectedProjections(subjects)
	return err
}
