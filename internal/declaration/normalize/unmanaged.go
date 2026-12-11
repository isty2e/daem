package normalize

import (
	"fmt"

	"github.com/isty2e/daem/internal/declaration"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/target"
)

// Unmanaged converts portable authored rows to a common desired selection set.
func Unmanaged(rows []declaration.Unmanaged) (desired.UnmanagedSet, error) {
	var units []desired.ManagementUnit
	for index, row := range rows {
		expanded, err := unmanagedUnits(row)
		if err != nil {
			return desired.UnmanagedSet{}, fmt.Errorf("unmanaged[%d]: %w", index, err)
		}
		units = append(units, expanded...)
	}

	return desired.NewUnmanagedSet(units)
}

func unmanagedUnits(row declaration.Unmanaged) ([]desired.ManagementUnit, error) {
	if len(row.Resources) == 0 {
		return nil, fmt.Errorf("resources must contain at least one exact resource")
	}
	scope, err := target.ParseScope(row.Scope)
	if err != nil {
		return nil, err
	}

	targets := []target.Target{""}
	if row.Targets != nil {
		targets, err = normalizeTargets(row.Targets, "targets")
		if err != nil {
			return nil, err
		}
	}
	keys, err := unmanagedKeys(row)
	if err != nil {
		return nil, err
	}

	var units []desired.ManagementUnit
	for _, reference := range row.Resources {
		resource, err := entity.ParsePublicReference(reference)
		if err != nil {
			return nil, err
		}
		for _, selected := range targets {
			for _, key := range keys {
				unit, err := desired.NewManagementUnit(resource, scope, selected, key)
				if err != nil {
					return nil, err
				}
				units = append(units, unit)
			}
		}
	}
	return units, nil
}

func unmanagedKeys(row declaration.Unmanaged) ([]keypath.KeyPath, error) {
	if row.Keys == nil {
		return []keypath.KeyPath{{}}, nil
	}
	if len(row.Keys) == 0 {
		return nil, fmt.Errorf("keys must not be empty")
	}
	if len(row.Resources) != 1 || len(row.Targets) != 1 {
		return nil, fmt.Errorf("keys require one agent-config resource and one target")
	}

	keys := make([]keypath.KeyPath, 0, len(row.Keys))
	for _, pointer := range row.Keys {
		key, err := keypath.ParseKeyPath(pointer)
		if err != nil {
			return nil, err
		}
		if key.IsRoot() {
			return nil, fmt.Errorf("keys must select exact non-root values")
		}
		keys = append(keys, key)
	}
	return keys, nil
}
