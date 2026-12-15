package authoring

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/target"
)

// PolicyRequest addresses portable recipe uses. An omitted key selects a
// resource; an explicit root pointer must not turn into a whole-resource edit.
type PolicyRequest struct {
	Operands []string
	Scope    target.Scope
	Targets  []target.Target
	Key      *string
}

type policySelector struct {
	ids     []entity.ID
	scope   target.Scope
	targets []target.Target
	key     keypath.KeyPath
}

func (request PolicyRequest) selector() (policySelector, error) {
	if len(request.Operands) == 0 {
		return policySelector{}, fmt.Errorf("specify a resource kind and one or more IDs")
	}
	selector := policySelector{scope: request.Scope}
	if request.Scope != "" {
		if _, err := target.ParseScope(string(request.Scope)); err != nil {
			return policySelector{}, err
		}
	}
	var err error
	selector.targets, err = target.CanonicalSet(request.Targets)
	if err != nil {
		return policySelector{}, err
	}
	if len(request.Operands) == 1 {
		id, err := entity.ParsePublicReference(request.Operands[0])
		if err != nil {
			return policySelector{}, err
		}
		selector.ids = []entity.ID{id}
	} else {
		kind, err := entity.ParsePublicKind(request.Operands[0])
		if err != nil {
			return policySelector{}, err
		}
		for _, name := range request.Operands[1:] {
			id, err := entity.New(kind, name)
			if err != nil {
				return policySelector{}, err
			}
			selector.ids = append(selector.ids, id)
		}
	}
	if request.Key != nil {
		if len(selector.ids) != 1 || selector.ids[0].Kind() != entity.KindAgentConfig {
			return policySelector{}, fmt.Errorf("--key requires one agent-config ID")
		}
		selector.key, err = keypath.ParseKeyPath(*request.Key)
		if err != nil {
			return policySelector{}, err
		}
		if selector.key.IsRoot() {
			return policySelector{}, fmt.Errorf("--key requires a non-root JSON Pointer")
		}
	}
	slices.SortFunc(selector.ids, entity.Compare)
	selector.ids = slices.Compact(selector.ids)
	return selector, nil
}

// PolicyPlacement distinguishes who can read this destination from the
// consumers for whom daem would still manage it after the edit.
type PolicyPlacement struct {
	Resource    entity.ID
	Scope       target.Scope
	Destination string
	Consumers   []target.Target
	Managed     []target.Target
}

type policySelection struct {
	units      desired.UnmanagedSet
	placements []PolicyPlacement
}

func (selector policySelector) resolve(env desired.Environment) (policySelection, error) {
	recipes := make(map[entity.ID][]desired.ManagementUnit)
	for _, unit := range env.RecipeUnits() {
		if selector.scope == "" || selector.scope == unit.Scope() {
			recipes[unit.Resource()] = append(recipes[unit.Resource()], unit)
		}
	}
	paths, err := selectedRecipePaths(env, selector.ids)
	if err != nil {
		return policySelection{}, err
	}

	var selection policySelection
	var units []desired.ManagementUnit
	for _, id := range selector.ids {
		uses := recipes[id]
		consumers := selector.targets
		if id.Kind() == entity.KindHookAsset {
			if len(consumers) != 0 {
				return policySelection{}, fmt.Errorf("hook assets do not accept --target")
			}
			consumers = []target.Target{""}
		} else if len(consumers) == 0 {
			if len(uses) == 0 {
				return policySelection{}, fmt.Errorf("no qualified recipe for %q; run daem lock or specify --scope and --target", id)
			}
			if len(uses) > 1 && len(paths[id]) != 1 {
				return policySelection{}, fmt.Errorf("multiple placements for %q; specify --scope or --target", id)
			}
			for _, use := range uses {
				consumers = append(consumers, use.Target())
			}
		}

		for _, consumer := range consumers {
			scope := selector.scope
			if scope == "" {
				for _, use := range uses {
					if use.Target() != consumer {
						continue
					}
					if scope != "" && scope != use.Scope() {
						return policySelection{}, fmt.Errorf("multiple scopes for %q; specify --scope", id)
					}
					scope = use.Scope()
				}
				if scope == "" {
					return policySelection{}, fmt.Errorf("cannot infer scope for %q at target %q; specify --scope", id, consumer)
				}
			}
			unit, err := desired.NewManagementUnit(id, scope, consumer, selector.key)
			if err != nil {
				return policySelection{}, err
			}
			units = append(units, unit)
		}
		for _, placement := range paths[id] {
			if selector.scope != "" && placement.Scope() != selector.scope {
				continue
			}
			peers := placement.ConsumerTargets()
			if slices.ContainsFunc(peers, func(t target.Target) bool { return slices.Contains(consumers, t) }) {
				selection.placements = append(selection.placements, PolicyPlacement{
					Resource: id, Scope: placement.Scope(), Destination: placement.Destination().String(), Consumers: peers,
				})
			}
		}
	}
	selection.units, err = desired.NewUnmanagedSet(units)
	if err != nil {
		return policySelection{}, err
	}
	return selection, nil
}

func selectedRecipePaths(env desired.Environment, ids []entity.ID) (map[entity.ID][]realization.ManagedPathProjection, error) {
	paths := make(map[entity.ID][]realization.ManagedPathProjection)
	add := func(rows []lock.LockedSubjectContract, err error) error {
		if err != nil {
			return err
		}
		for _, row := range rows {
			spec, _ := row.Realization()
			placement, ok := spec.ManagedPathProjection()
			if !ok {
				return fmt.Errorf("missing path for %q", row.EntityID())
			}
			paths[row.EntityID()] = append(paths[row.EntityID()], placement)
		}
		return nil
	}
	for _, value := range env.Skills() {
		if _, selected := slices.BinarySearchFunc(ids, value.ID(), entity.Compare); selected {
			if err := add(refine.SkillPathProjections(value)); err != nil {
				return nil, err
			}
		}
	}
	for _, value := range env.Instructions() {
		if _, selected := slices.BinarySearchFunc(ids, value.ID(), entity.Compare); selected {
			if err := add(refine.InstructionsPathProjections(value)); err != nil {
				return nil, err
			}
		}
	}
	return paths, nil
}
