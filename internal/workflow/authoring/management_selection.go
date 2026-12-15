package authoring

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/target"
)

type (
	PolicyRequest  = desired.ManagementRequest
	policySelector desired.ManagementSelection
)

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
		if selector.Scope == "" || selector.Scope == unit.Scope() {
			recipes[unit.Resource()] = append(recipes[unit.Resource()], unit)
		}
	}
	paths, err := selectedRecipePaths(env, selector.Resources)
	if err != nil {
		return policySelection{}, err
	}

	var selection policySelection
	var units []desired.ManagementUnit
	for _, id := range selector.Resources {
		uses := recipes[id]
		consumers := selector.Targets
		if id.Kind() == entity.KindHookAsset {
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
			scope := selector.Scope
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
			unit, err := desired.NewManagementUnit(id, scope, consumer, selector.Key)
			if err != nil {
				return policySelection{}, err
			}
			units = append(units, unit)
		}
		for _, placement := range paths[id] {
			if selector.Scope != "" && placement.Scope() != selector.Scope {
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
