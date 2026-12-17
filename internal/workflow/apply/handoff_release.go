package apply

import (
	"context"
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

func (h localHandoff) selectRelease(ctx context.Context, loaded *commandContext, before durable.Snapshot) error {
	env := loaded.RuntimeEnvironment
	policy, err := h.releasePolicy(env)
	if err != nil {
		return err
	}
	loaded.releaseUnits = policy
	excluded, err := lockrefine.ExcludedPathPlacements(env)
	if err != nil {
		return err
	}

	var subjects []topology.SubjectID
	var skills []skillReleaseSite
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
		case id.Kind() == entity.KindSkill:
			uses := excluded[subject]
			if len(uses) == 0 {
				continue
			}
			targets, allExcluded := reconcileprojection.LocalReleaseExclusions(state, uses)
			selected := loaded.Selection.IncludesAny(targets)
			skills = append(skills, skillReleaseSite{id: id, state: state, selected: selected, allExcluded: allExcluded})
			if !selected {
				continue
			}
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
	if len(skills) != 0 {
		loaded.possibleSkillUsers, err = assessSkillReleaseGroups(ctx, env, policy, skills)
		if err != nil {
			return err
		}
	}
	loaded.SelectedProjections, err = reconcile.NewSelectedProjections(subjects)
	return err
}
