package physicalhostpath

import (
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/physicalwork"
	nativehostpath "github.com/isty2e/daem/internal/output/hostpath/native"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
)

// DocumentBudget keeps traversal exhaustion distinct from a local path failure.
type DocumentBudget struct {
	*physicalwork.Budget
	Refusal error
}

func (budget *DocumentBudget) AdmitPathComponents(count int) error {
	err := budget.Budget.AdmitPathComponents(count)
	if err != nil {
		budget.Refusal = err
	}
	return err
}

func (budget *DocumentBudget) AdmitPhysicalWork(count, entries int, bytes int64) error {
	err := budget.Budget.AdmitPhysicalWork(count, entries, bytes)
	if err != nil {
		budget.Refusal = err
	}
	return err
}

// DocumentLocator selects native paths for comparison outside the observed
// document groups. It holds no capabilities and is scoped to one observation.
type DocumentLocator struct {
	Paths         daempaths.Paths
	locations     nativehostpath.Locations
	locationsErr  error
	locationsRead bool
}

func (locator *DocumentLocator) NativePath(alias aggregate.DocumentAddress) (string, error) {
	binding, err := configuration.RootBindingForAlias(configuration.AliasInput{Target: alias.Target(), Scope: alias.Scope(), Destination: alias.AggregateRoot()})
	if err != nil {
		return "", err
	}
	child, directory := binding.Coordinate().DirectoryChild()
	if !directory {
		return "", fmt.Errorf("native configuration comparison requires a directory child")
	}
	manifest, err := configuration.ProjectRootReference()
	if err != nil {
		return "", err
	}
	if binding.RootReference() == manifest {
		return filepath.Join(locator.Paths.ManifestRoot, filepath.FromSlash(child)), nil
	}
	if !locator.locationsRead {
		locator.locations, locator.locationsErr = nativehostpath.CaptureLocationsForPaths(locator.Paths)
		locator.locationsRead = true
	}
	if locator.locationsErr != nil {
		return "", locator.locationsErr
	}
	location, err := locator.locations.Resolve(binding.RootReference())
	if err != nil {
		return "", err
	}
	return location.Path() + string(filepath.Separator) + filepath.FromSlash(child), nil
}
