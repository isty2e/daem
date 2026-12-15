package desired

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/target"
)

// ManagementRequest addresses portable recipe uses. An omitted key selects a
// resource; an explicit root pointer must not turn into a whole-resource edit.
type ManagementRequest struct {
	Operands []string
	Scope    target.Scope
	Targets  []target.Target
	Key      *string
}

type ManagementSelection struct {
	Resources []entity.ID
	Scope     target.Scope
	Targets   []target.Target
	Key       keypath.KeyPath
}

func (request ManagementRequest) Resolve() (ManagementSelection, error) {
	if len(request.Operands) == 0 {
		return ManagementSelection{}, fmt.Errorf("specify a resource kind and one or more IDs")
	}
	selector := ManagementSelection{Scope: request.Scope}
	if request.Scope != "" {
		if _, err := target.ParseScope(string(request.Scope)); err != nil {
			return ManagementSelection{}, err
		}
	}
	var err error
	selector.Targets, err = target.CanonicalSet(request.Targets)
	if err != nil {
		return ManagementSelection{}, err
	}
	if len(request.Operands) == 1 {
		id, err := entity.ParsePublicReference(request.Operands[0])
		if err != nil {
			return ManagementSelection{}, err
		}
		selector.Resources = []entity.ID{id}
	} else {
		kind, err := entity.ParsePublicKind(request.Operands[0])
		if err != nil {
			return ManagementSelection{}, err
		}
		for _, name := range request.Operands[1:] {
			id, err := entity.New(kind, name)
			if err != nil {
				return ManagementSelection{}, err
			}
			selector.Resources = append(selector.Resources, id)
		}
	}
	if request.Key != nil {
		if len(selector.Resources) != 1 || selector.Resources[0].Kind() != entity.KindAgentConfig {
			return ManagementSelection{}, fmt.Errorf("--key requires one agent-config ID")
		}
		selector.Key, err = keypath.ParseKeyPath(*request.Key)
		if err != nil {
			return ManagementSelection{}, err
		}
		if selector.Key.IsRoot() {
			return ManagementSelection{}, fmt.Errorf("--key requires a non-root JSON Pointer")
		}
	}
	if selector.Resources[0].Kind() == entity.KindHookAsset && len(selector.Targets) != 0 {
		return ManagementSelection{}, fmt.Errorf("hook assets do not accept --target")
	}
	slices.SortFunc(selector.Resources, entity.Compare)
	selector.Resources = slices.Compact(selector.Resources)
	return selector, nil
}

// ManagementIntent distinguishes a managed recipe, explicit non-management,
// and omission. It grants no authority over installed outputs.
type ManagementIntent uint8

const (
	ManagementOmitted ManagementIntent = iota
	ManagementManaged
	ManagementUnmanaged
)

// ManagementUnit identifies a portable unit before resolving its host footprint.
// A zero key selects the resource at this scope and target, not a key subtree.
type ManagementUnit struct {
	resource entity.ID
	scope    target.Scope
	target   target.Target
	key      keypath.KeyPath
}

// NewManagementUnit validates the dimensions of a portable management unit.
func NewManagementUnit(resource entity.ID, scope target.Scope, selected target.Target, key keypath.KeyPath) (ManagementUnit, error) {
	if err := resource.Validate(); err != nil {
		return ManagementUnit{}, err
	}
	if _, err := target.ParseScope(string(scope)); err != nil {
		return ManagementUnit{}, err
	}

	if resource.Kind() == entity.KindHookAsset {
		if selected != "" {
			return ManagementUnit{}, fmt.Errorf("hook assets are not target-bound")
		}
	} else if _, err := target.ParseTarget(string(selected)); err != nil {
		return ManagementUnit{}, err
	}
	if !key.IsRoot() && resource.Kind() != entity.KindAgentConfig {
		return ManagementUnit{}, fmt.Errorf("a key requires an agent-config resource")
	}

	return ManagementUnit{resource: resource, scope: scope, target: selected, key: key}, nil
}

// Resource returns the public resource's underlying authored ID.
func (unit ManagementUnit) Resource() entity.ID { return unit.resource }

// Scope returns the explicitly selected scope.
func (unit ManagementUnit) Scope() target.Scope { return unit.scope }

// Target returns the explicitly selected target, or empty for targetless assets.
func (unit ManagementUnit) Target() target.Target { return unit.target }

// Key returns the selected native key, or root for the entire resource.
func (unit ManagementUnit) Key() keypath.KeyPath { return unit.key }

// UnmanagedSet is the normalized set of exact explicitly unmanaged units.
type UnmanagedSet struct {
	units []ManagementUnit
}

// NewUnmanagedSet validates and sorts addresses and coalesces identical selections.
func NewUnmanagedSet(units []ManagementUnit) (UnmanagedSet, error) {
	normalized := slices.Clone(units)
	for _, unit := range normalized {
		if _, err := NewManagementUnit(unit.resource, unit.scope, unit.target, unit.key); err != nil {
			return UnmanagedSet{}, err
		}
	}
	slices.SortFunc(normalized, compareManagementUnits)
	return UnmanagedSet{units: slices.Clip(slices.Compact(normalized))}, nil
}

// Units returns an independent copy in canonical order.
func (set UnmanagedSet) Units() []ManagementUnit { return slices.Clone(set.units) }

// Empty reports whether there are no explicit unmanaged selections.
func (set UnmanagedSet) Empty() bool { return len(set.units) == 0 }

// Equal compares explicit exclusions, not their effect on the current recipes.
func (set UnmanagedSet) Equal(other UnmanagedSet) bool { return slices.Equal(set.units, other.units) }

// Without removes exact entries only. Clearing a whole resource leaves any
// separately declared key exclusions in place.
func (set UnmanagedSet) Without(removed UnmanagedSet) UnmanagedSet {
	return UnmanagedSet{units: slices.DeleteFunc(set.Units(), removed.contains)}
}

// Lift requires the exact uses supplied by the recipes before exclusions.
// A key cannot be enabled while the entire configuration is excluded.
func (set UnmanagedSet) Lift(selected UnmanagedSet, recipes []ManagementUnit) (UnmanagedSet, error) {
	supplied := make(map[ManagementUnit]bool, len(recipes))
	for _, unit := range recipes {
		supplied[unit] = true
	}
	for _, unit := range selected.units {
		if !unit.key.IsRoot() && set.contains(unit.placement()) {
			return UnmanagedSet{}, fmt.Errorf("cannot manage key %q while the whole configuration %q is excluded", unit.key, unit.resource.Name())
		}
		if !supplied[unit] {
			return UnmanagedSet{}, fmt.Errorf("no recipe supplies %s/%s at scope %s with target %q and key %q",
				unit.resource.Kind().PublicName(), unit.resource.Name(), unit.scope, unit.target, unit.key)
		}
	}

	return set.Without(selected), nil
}

func (set UnmanagedSet) forAgentConfigs() UnmanagedSet {
	var native []ManagementUnit
	for _, unit := range set.units {
		if unit.resource.Kind() == entity.KindAgentConfig {
			native = append(native, unit)
		}
	}
	return UnmanagedSet{units: native}
}

// ForConfig selects exclusions at this declaration's placement.
func (set UnmanagedSet) ForConfig(config agentconfig.Config) UnmanagedSet {
	placement := ManagementUnit{resource: config.ID(), scope: config.Scope(), target: config.Target()}
	start, _ := slices.BinarySearchFunc(set.units, placement, compareManagementUnits)
	end := start
	for end < len(set.units) && set.units[end].placement() == placement {
		end++
	}
	return UnmanagedSet{units: set.units[start:end:end]}
}

func (unit ManagementUnit) placement() ManagementUnit {
	unit.key = keypath.KeyPath{}
	return unit
}

// Resolve gives explicit state precedence over a matching recipe. Only an
// exact leaf or its whole resource matches; footprint conflicts qualify later.
func (set UnmanagedSet) Resolve(unit ManagementUnit, hasRecipe bool) ManagementIntent {
	if set.contains(unit) || !unit.key.IsRoot() && set.contains(unit.placement()) {
		return ManagementUnmanaged
	}
	if hasRecipe {
		return ManagementManaged
	}
	return ManagementOmitted
}

func (set UnmanagedSet) contains(unit ManagementUnit) bool {
	_, ok := slices.BinarySearchFunc(set.units, unit, compareManagementUnits)
	return ok
}

func compareManagementUnits(left, right ManagementUnit) int {
	if order := entity.Compare(left.resource, right.resource); order != 0 {
		return order
	}
	if order := cmp.Compare(left.scope, right.scope); order != 0 {
		return order
	}
	if order := cmp.Compare(left.target, right.target); order != 0 {
		return order
	}
	return cmp.Compare(left.key.String(), right.key.String())
}
