package apply

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Count physical projections rather than target uses. Several atomic keys
// can belong to one configuration, but an omitted key is not a match.
func (h localHandoff) selectAdoption(locked lock.LockedSection, before durable.Snapshot, env desired.Environment) (reconcile.SelectedProjections, error) {
	if h.kind() == entity.KindExtension {
		return reconcile.NewSelectedProjections(nil)
	}
	active := make(map[desired.ManagementUnit]bool)
	for _, unit := range env.RecipeUnits() {
		id := unit.Resource()
		if h.includes(id, unit.Scope(), unit.Target()) && !env.Unmanaged().ExcludesKey(id, unit.Scope(), unit.Target(), h.Key) {
			active[unit] = false
		}
	}
	matches := func(id entity.ID, scope target.Scope, consumer target.Target) bool {
		unit, err := desired.NewManagementUnit(id, scope, consumer, output.KeyPath{})
		if err != nil {
			return false
		}
		if _, ok := active[unit]; !ok {
			return false
		}
		active[unit] = true
		return true
	}
	var subjects []topology.SubjectID
	matched := make(map[entity.ID]bool)
	for _, contract := range locked.Subjects() {
		id := contract.EntityID()
		if !h.names(id) {
			continue
		}
		spec, ok := contract.Realization()
		if !ok {
			continue
		}
		subject := contract.SubjectID()
		if path, ok := spec.ManagedPathProjection(); ok {
			selected := false
			if id.Kind() == entity.KindHookAsset {
				selected = matches(id, path.Scope(), "")
			} else {
				for _, consumer := range path.ConsumerTargets() {
					if matches(id, path.Scope(), consumer) {
						selected = true
					}
				}
			}
			if !selected || !h.Key.IsRoot() {
				continue
			}
		} else if part, ok := spec.ManagedAggregateContribution(); ok {
			if !matches(id, part.Scope(), part.Target()) {
				continue
			}
			if _, key, native := topologyprojection.AgentConfigKeyIdentity(subject); native {
				if !h.Key.IsRoot() && h.Key != key {
					continue
				}
				if env.Unmanaged().ExcludesKey(id, part.Scope(), part.Target(), key) {
					return reconcile.SelectedProjections{}, fmt.Errorf("excluded key %q is still locked; run daem lock", key)
				}
			}
		} else {
			continue
		}
		if matched[id] && id.Kind() != entity.KindAgentConfig {
			return reconcile.SelectedProjections{}, ambiguousPlacement(id)
		}
		subjects = append(subjects, subject)
		matched[id] = true
	}
	for _, id := range h.Resources {
		if !matched[id] {
			return reconcile.SelectedProjections{}, fmt.Errorf("adoption requires an active recipe and current lock for %q", id)
		}
	}
	for unit, locked := range active {
		if !locked {
			return reconcile.SelectedProjections{}, fmt.Errorf("missing active placement of %q; run daem lock", unit.Resource())
		}
	}
	if h.kind() == entity.KindHook {
		var err error
		subjects, err = hookDependencies(env, locked, subjects)
		if err != nil {
			return reconcile.SelectedProjections{}, err
		}
	}
	selected, err := reconcile.SelectForAdoption(subjects)
	if err != nil {
		return reconcile.SelectedProjections{}, err
	}
	if h.kind() == entity.KindAgentConfig {
		if err := h.checkConfigScope(env, before, selected); err != nil {
			return reconcile.SelectedProjections{}, err
		}
	}
	return selected, nil
}

// A hook cannot take management of a command whose provisioned script is
// missing or different. Include that path in qualification and approval.
func hookDependencies(env desired.Environment, locked lock.LockedSection, subjects []topology.SubjectID) ([]topology.SubjectID, error) {
	hooks, err := env.ManagedHooks()
	if err != nil {
		return nil, err
	}
	model, err := topologyhook.Lower(env.ManagedHookAssets(), hooks)
	if err != nil {
		return nil, err
	}
	seen := make(map[topology.SubjectID]bool)
	for _, subject := range subjects {
		for _, asset := range model.AssetSubjectsOf(subject) {
			if seen[asset] {
				continue
			}
			if _, ok := locked.Subject(asset); !ok {
				return nil, fmt.Errorf("hook %q requires a locked script; run daem lock", subject)
			}
			subjects = append(subjects, asset)
			seen[asset] = true
		}
	}
	return subjects, nil
}

func (h localHandoff) checkConfigScope(env desired.Environment, before durable.Snapshot, selected reconcile.SelectedProjections) error {
	configs := make(map[entity.ID]agentconfig.Config)
	for _, config := range env.AgentConfigs() {
		if h.names(config.ID()) {
			configs[config.ID()] = config
		}
	}
	for _, row := range before.ManagedPaths() {
		id, ok := topologyprojection.EntityID(row.Subject())
		config, named := configs[id]
		if ok && named && (config.Ownership() != agentconfig.OwnershipDocument || !selected.Includes(row.Subject()) || config.Scope() != row.Scope() || !slices.Contains(row.ConsumerTargets(), config.Target())) {
			return fmt.Errorf("use ordinary apply to change ownership of %q", id)
		}
	}
	for _, row := range before.ManagedAggregates() {
		id, key, ok := topologyprojection.AgentConfigKeyIdentity(row.Subject())
		config, named := configs[id]
		if !ok || !named {
			continue
		}
		if config.Ownership() != agentconfig.OwnershipKeys || config.Target() != row.Contribution().Target() || config.Scope() != row.Contribution().Scope() || (h.Key.IsRoot() || key == h.Key) && !selected.Includes(row.Subject()) {
			return fmt.Errorf("use ordinary apply to reconcile recorded keys of %q", id)
		}
	}
	return nil
}
