package lock

import (
	"slices"

	"github.com/isty2e/daem/internal/realization/delegate"
	"github.com/isty2e/daem/internal/supply/artifact"
)

// SubjectChange identifies a difference between two locked subject contracts.
type SubjectChange uint8

const (
	SubjectChangeContract SubjectChange = iota
	SubjectChangeEntityID
	SubjectChangeSourceID
	SubjectChangeResolvedRef
	SubjectChangeArtifactKind
	SubjectChangeContentHash
	SubjectChangeExactSupply
	SubjectChangeExactFileUse
	SubjectChangeAgentConfigDestination
	SubjectChangeRealization
	SubjectChangeDerivation
	SubjectChangeRepairRecipe
	SubjectChangeDelegatePlan
	SubjectChangeMCPEnvironmentSources
	SubjectChangeMCPProviderContribution
	SubjectChangeSkillSetMember
	SubjectChangeOwnership
	SubjectChangeOnAbsent
	SubjectChangeReplay
	SubjectChangeOperations
)

// ChangeReasons explains a matched subject's change in deterministic facet order.
func (contract LockedSubjectContract) ChangeReasons(other LockedSubjectContract) []SubjectChange {
	var reasons []SubjectChange
	if contract.entityID != other.entityID {
		reasons = append(reasons, SubjectChangeEntityID)
	}
	reasons = append(reasons, exactSupplyChanges(contract.exactSupply, other.exactSupply)...)

	if !optionalExactFileUseEqual(contract.exactFileUse, other.exactFileUse) {
		reasons = append(reasons, SubjectChangeExactFileUse)
	}
	beforePlacement, afterPlacement := contract.agentConfigPlacement, other.agentConfigPlacement
	if beforePlacement != nil && afterPlacement != nil && beforePlacement.Destination() != afterPlacement.Destination() {
		reasons = append(reasons, SubjectChangeAgentConfigDestination)
	}
	if !optionalRealizationEqual(contract.realization, other.realization) {
		reasons = append(reasons, SubjectChangeRealization)
	}
	if !optionalDerivationEqual(contract.derivation, other.derivation) {
		reasons = append(reasons, SubjectChangeDerivation)
	}
	if !optionalSkillRepairRecipeEqual(contract.repairRecipe, other.repairRecipe) {
		reasons = append(reasons, SubjectChangeRepairRecipe)
	}
	if !delegateIdentityEqual(contract.delegatePlan, other.delegatePlan) {
		reasons = append(reasons, SubjectChangeDelegatePlan)
	}

	if !slices.Equal(contract.mcpEnvironmentSources, other.mcpEnvironmentSources) {
		reasons = append(reasons, SubjectChangeMCPEnvironmentSources)
	}
	if !optionalMCPProviderContributionEqual(contract.mcpProviderContribution, other.mcpProviderContribution) {
		reasons = append(reasons, SubjectChangeMCPProviderContribution)
	}
	if !optionalSkillSetCorrelationEqual(contract.skillSetMemberCorrelation, other.skillSetMemberCorrelation) {
		reasons = append(reasons, SubjectChangeSkillSetMember)
	}

	if contract.ownership != other.ownership {
		reasons = append(reasons, SubjectChangeOwnership)
	}
	if contract.onAbsent != other.onAbsent {
		reasons = append(reasons, SubjectChangeOnAbsent)
	}
	if !replayCoverageEqual(contract.replay, other.replay) {
		reasons = append(reasons, SubjectChangeReplay)
	}
	if !operationContractMapsEqual(contract.operationContracts, other.operationContracts) {
		reasons = append(reasons, SubjectChangeOperations)
	}
	if len(reasons) == 0 && !contract.Equal(other) {
		reasons = append(reasons, SubjectChangeContract)
	}
	return reasons
}

func exactSupplyChanges(before, after *artifact.ExactIdentity) []SubjectChange {
	if before == nil || after == nil {
		if before != after {
			return []SubjectChange{SubjectChangeExactSupply}
		}
		return nil
	}
	return exactIdentityChangeReasons(before.Changes(*after))
}

func exactIdentityChangeReasons(changes artifact.ExactIdentityChanges) []SubjectChange {
	var reasons []SubjectChange
	if changes.SourceID {
		reasons = append(reasons, SubjectChangeSourceID)
	}
	if changes.ResolvedRef {
		reasons = append(reasons, SubjectChangeResolvedRef)
	}
	if changes.Kind {
		reasons = append(reasons, SubjectChangeArtifactKind)
	}
	if changes.ContentHash {
		reasons = append(reasons, SubjectChangeContentHash)
	}
	if changes.Unclassified {
		reasons = append(reasons, SubjectChangeExactSupply)
	}
	return reasons
}

func delegateIdentityEqual(before, after *delegate.DelegatePlan) bool {
	if before == nil || after == nil {
		return before == after
	}
	return before.IdentityKey() == after.IdentityKey()
}
