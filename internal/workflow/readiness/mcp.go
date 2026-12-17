package readiness

import (
	"fmt"

	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	"github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

func selectedMCPProjectionContracts(
	locked lock.File,
	selection targetselection.Selection,
) ([]lock.LockedSubjectContract, error) {
	contracts := make([]lock.LockedSubjectContract, 0)
	for _, contract := range locked.Locked.Subjects() {
		subject := contract.SubjectID()
		if _, ok := catalog.Product().LookupMCPBySubject(subject); !ok {
			continue
		}
		realization, ok := contract.Realization()
		if !ok {
			return nil, fmt.Errorf("MCP projection subject %q is missing a realization", subject.Key())
		}
		contribution, ok := realization.ManagedAggregateContribution()
		if !ok {
			return nil, fmt.Errorf("MCP projection subject %q is not a managed aggregate contribution", subject.Key())
		}
		if selection.Includes(contribution.Target()) {
			contracts = append(contracts, contract)
		}
	}
	return contracts, nil
}

func observationCoveredMCPProjectionContracts(
	contracts []lock.LockedSubjectContract,
	observations aggregateDocumentObservations,
) ([]lock.LockedSubjectContract, error) {
	// An upgrade may observe one entry through both its recorded and requested codecs.
	type projectionView struct {
		address aggregate.ProjectionAddress
		codec   aggregate.CodecContractID
	}
	covered := make(map[projectionView]aggregate.ProjectionContract)
	addSelection := func(selection aggregate.Selection) error {
		for _, contract := range selection.Contracts() {
			view := projectionView{contract.Address(), contract.CodecContractID()}
			if previous, duplicate := covered[view]; duplicate && !previous.Equal(contract) {
				return fmt.Errorf("aggregate observation coverage changes contract at %q", view.address.KeyPath().String())
			}
			covered[view] = contract
		}
		return nil
	}
	for _, item := range observations.evidence {
		selection, err := item.Snapshot().Selection()
		if err != nil {
			return nil, fmt.Errorf("MCP aggregate evidence selection: %w", err)
		}
		if err := addSelection(selection); err != nil {
			return nil, err
		}
	}
	for _, item := range observations.failures {
		if err := addSelection(item.Selection()); err != nil {
			return nil, err
		}
	}

	result := make([]lock.LockedSubjectContract, 0, len(contracts))
	for _, contract := range contracts {
		contribution, present, err := contract.ManagedAggregateContribution()
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, fmt.Errorf("MCP projection subject %q has no aggregate contribution", contract.SubjectID())
		}
		projection := mcpobserve.ObservationContract(contribution.Contribution().Contract(), observations.retainedPiMCP)
		observed, present := covered[projectionView{projection.Address(), projection.CodecContractID()}]
		if !present || !observed.Equal(projection) {
			continue
		}
		result = append(result, contract)
	}
	return result, nil
}
