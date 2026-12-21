package piorder

import (
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

type LoadedOrderInput struct {
	Scope           target.Scope
	Capability      profile.ExtensionOrderCapability
	CommandContext  extensiontopology.LocalSourceContext
	SettingsContext extensiontopology.LocalSourceContext
	Document        aggregate.Document
	Constraint      hostrelation.RelationOrderConstraint
	Relations       []observerelation.CorrelationKey
}

// ReconstructOrder uses the supplied contract and explicit lexical contexts,
// without selecting a capability from the current catalog.
// It performs no filesystem observation and supplies no publication authority.
func ReconstructOrder(input LoadedOrderInput) (OrderObservation, error) {
	if err := input.SettingsContext.Validate(); err != nil {
		return OrderObservation{}, err
	}
	if err := input.CommandContext.Validate(); err != nil {
		return OrderObservation{}, err
	}
	if _, err := CleanPackageRoot("Pi package command root", input.CommandContext.BaseRoot()); err != nil {
		return OrderObservation{}, err
	}
	selection, err := newOrderSelection(input)
	if err != nil {
		return OrderObservation{}, err
	}
	inventory, err := readSettingsImage(input.Document)
	if err != nil {
		return OrderObservation{}, err
	}
	return selectOrder(selection, inventory, nil, observerelation.OrderHandoffs{})
}
