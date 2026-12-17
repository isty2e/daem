package lock

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

// validateAdmittedMCPProjection replays the static MCP refinement facts that
// are available without Desired input or current host evidence.
func validateAdmittedMCPProjection(
	contract LockedSubjectContract,
) (bool, error) {
	placement, ok := aggregate.MCPPlacementForSubject(contract.SubjectID())
	if !ok {
		return false, nil
	}
	serverID, entityBacked := topologymcp.ServerID(contract.SubjectID())
	if !entityBacked || contract.EntityID().Kind() != entity.KindMCPServer || contract.EntityID().Name() != serverID {
		return true, fmt.Errorf(
			"MCP projection entity %q does not match subject %q",
			contract.EntityID(),
			contract.SubjectID(),
		)
	}
	realization, realized := contract.Realization()
	if !realized {
		return true, fmt.Errorf("MCP projection requires managed aggregate realization")
	}
	physicalPlacement, ok := profile.Profile(placement.Target()).MCPPlacement(placement.ID())
	if !ok {
		return true, fmt.Errorf("MCP placement %q is not admitted by target profile %q", placement.ID(), placement.Target())
	}
	contribution, ok := realization.ManagedAggregateContribution()
	if !ok {
		return true, fmt.Errorf("MCP projection requires managed aggregate realization")
	}
	profilePlacement, ok := aggregate.MCPPlacementForCodec(physicalPlacement.ID(), contribution.CodecContractID())
	if !ok {
		return true, fmt.Errorf("MCP codec %q is not admitted at placement %q", contribution.CodecContractID(), physicalPlacement.ID())
	}
	expectedRealization, err := mcpAggregateRealization(
		profilePlacement,
		contract.EntityID().Name(),
		contribution.CanonicalContribution(),
	)
	if err != nil {
		return true, err
	}
	if !realization.Equal(expectedRealization) {
		return true, fmt.Errorf("MCP realization does not match the admitted placement profile")
	}
	spec, ok := storedMCPProjectionLockSpec(profilePlacement)
	if !ok {
		return true, fmt.Errorf("MCP placement %q has no admitted lock refinement", profilePlacement.ID())
	}
	providerContribution, hasProviderContribution := contract.MCPProviderContribution()
	requiresProvider := profilePlacement.CodecContractID() == aggregate.MCPCodecPiAdapterStdio
	if requiresProvider != hasProviderContribution {
		if requiresProvider {
			return true, fmt.Errorf("MCP placement %q requires a provider contribution", profilePlacement.ID())
		}
		return true, fmt.Errorf("MCP placement %q does not admit a provider contribution", profilePlacement.ID())
	}
	replay, err := spec.replayCoverage()
	if err != nil {
		return true, err
	}
	operationContracts, err := spec.operationContracts(profilePlacement)
	if err != nil {
		return true, err
	}
	input := LockedSubjectContractInput{
		EntityID: contract.EntityID(), SubjectID: contract.SubjectID(), Realization: &expectedRealization,
		MCPEnvironmentSources: contract.MCPEnvironmentSources(),
		Ownership:             OwnershipManifest,
		OnAbsent:              OnAbsentRemoveBinding,
		Replay:                replay,
		OperationContracts:    operationContracts,
	}
	if hasProviderContribution {
		input.MCPProviderContribution = &providerContribution
	}
	if delegatePlan, present := contract.DelegatePlan(); present {
		input.DelegatePlan = &delegatePlan
	}
	expected, err := NewLockedSubjectContract(input)
	if err != nil {
		return true, err
	}
	if !contract.Equal(expected) {
		return true, fmt.Errorf("MCP subject does not match the admitted lock refinement")
	}
	return true, nil
}

func validateMCPProviderContributionCollection(index lockedCollectionIndex) error {
	for _, contract := range index.mcpProviderContracts {
		reference, _ := contract.MCPProviderContribution()
		carrier, exists := index.delegatedCarriers[reference.ProviderSubjectID()]
		if !exists {
			return fmt.Errorf(
				"MCP projection %q selects missing or stale provider carrier %q",
				contract.SubjectID(),
				reference.ProviderSubjectID(),
			)
		}
		placement, ok := aggregate.MCPPlacementForSubject(contract.SubjectID())
		if !ok {
			return fmt.Errorf(
				"MCP projection %q with provider contribution has no admitted placement",
				contract.SubjectID(),
			)
		}
		if carrier.Key().Target() != placement.Target() {
			return fmt.Errorf(
				"MCP projection %q target %q does not match provider target %q",
				contract.SubjectID(),
				placement.Target(),
				carrier.Key().Target(),
			)
		}
		expected, admitted, err := profile.StoredPiMCPProviderContribution(carrier)
		if err != nil {
			return err
		}
		if !admitted || !expected.Reference().Equal(reference) {
			return fmt.Errorf(
				"MCP projection %q selects unavailable provider contribution %q",
				contract.SubjectID(),
				reference.SubjectID(),
			)
		}
	}
	return nil
}

// Earlier Native plans could not coexist with a declared Adapter. Do not
// interpret a package selector at all for the current file contract.
func validatePiMCPContextCollection(index lockedCollectionIndex) error {
	if index.piMCPCodec != aggregate.MCPCodecPiNativeStdio && index.piMCPCodec != aggregate.MCPCodecPiAdapterStdio {
		return nil
	}
	for _, carrier := range index.delegatedCarriers {
		_, admitted, err := profile.StoredPiMCPProviderContribution(carrier)
		if err != nil {
			return err
		}
		if admitted && index.piMCPCodec == aggregate.MCPCodecPiNativeStdio {
			return fmt.Errorf("native Pi MCP cannot be combined with a declared pi-mcp-adapter")
		}
	}
	return nil
}
