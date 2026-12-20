package catalog

import (
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
)

var productCatalog = mustProduct()

// Product returns the immutable compiled host-surface catalog for current owner
// catalogs. MCP and reviewed non-MCP views are active consumer inputs; each
// remaining consumer cuts over only after differential parity.
func Product() Catalog {
	return productCatalog
}

func mustProduct() Catalog {
	catalog, err := Compile(productSeed())
	if err != nil {
		panic(err)
	}
	catalog, err = catalog.withResourceSupports(profile.ResourceSupportFacts())
	if err != nil {
		panic(err)
	}
	catalog, err = catalog.withManagedPathSurfaces(productManagedPathSeed())
	if err != nil {
		panic(err)
	}
	catalog, err = catalog.withHookSurfaces(productHookSeed(), productHookAssetSeed())
	if err != nil {
		panic(err)
	}
	catalog, err = catalog.withExtensionSurfaces(productExtensionSeed())
	if err != nil {
		panic(err)
	}
	if err := catalog.compileHomes(); err != nil {
		panic(err)
	}
	return catalog
}

// HomeMember links an admitted output to the participant that can select it.
// A home requirement belongs to a placement, not to all of a target's outputs.
type HomeMember struct {
	Target      target.Target
	Destination output.Destination
}

func (catalog Catalog) OrdinaryHomeMembers(role output.RootRole) []HomeMember {
	return slices.Clone(catalog.homeMembers[role])
}

func (catalog *Catalog) compileHomes() error {
	members := make(map[output.RootRole][]HomeMember)
	add := func(selected target.Target, scope target.Scope, destination output.Destination) error {
		role := destination.OrdinaryHome()
		if role == "" {
			return nil
		}
		if err := configuration.CheckOrdinaryHome(selected, scope, destination); err != nil {
			return err
		}
		member := HomeMember{selected, destination}
		if !slices.Contains(members[role], member) {
			members[role] = append(members[role], member)
		}
		return nil
	}
	for _, view := range catalog.managedPathViews {
		if err := add(view.key.Target(), view.key.Scope(), view.placement.Root()); err != nil {
			return err
		}
	}
	for _, view := range catalog.views {
		if err := add(view.key.Target(), view.key.Scope(), view.placement.ConfigPath()); err != nil {
			return err
		}
	}
	for _, view := range catalog.hookViews {
		if err := add(view.key.Target(), view.key.Scope(), view.placement.AggregateRoot()); err != nil {
			return err
		}
	}
	catalog.homeMembers = members
	return nil
}
