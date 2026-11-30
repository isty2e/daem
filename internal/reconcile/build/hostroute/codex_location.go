package hostroute

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	reconcile "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func codexRelationLocation(
	input RelationInput,
	item carrierRelationRecord,
	correlation relationobserve.CorrelationResult,
) (reconcile.CodexRelationLocation, pathauthority.Reference) {
	if item.relation.Target() != target.TargetCodex || item.lockBlock != reconcile.ReasonNone {
		return reconcile.CodexLocationOrdinary, pathauthority.Reference{}
	}
	observed := input.Observations.CodexHome()
	subject := item.contract.SubjectID()
	var recorded pathauthority.Reference
	hasPending := false
	for _, pending := range input.PendingInstalls {
		if pending.Owner().Equal(input.CurrentOwner) && pending.Identity().RelationSubject() == subject {
			recorded = pending.CodexHome()
			if !durablecarrier.CodexHomeQualifies(recorded, observed) {
				return reconcile.CodexLocationBlocked, recorded
			}
			hasPending = true
		}
	}
	for _, pending := range input.PendingRemovals {
		if pending.Owner().Equal(input.CurrentOwner) && pending.Claim().Identity().RelationSubject() == subject {
			if !durablecarrier.CodexHomeQualifies(pending.Claim().CodexHome(), observed) {
				return reconcile.CodexLocationBlocked, pending.Claim().CodexHome()
			}
			hasPending = true
		}
	}
	for _, claim := range input.ManagedClaims {
		if !claim.Owner().Equal(input.CurrentOwner) || claim.Identity().RelationSubject() != subject {
			continue
		}
		qualified := durablecarrier.CodexHomeQualifies(claim.CodexHome(), observed)
		if !hasPending && claim.MatchesLockedRecord(item.contract) &&
			(!qualified || correlation.State() == relationobserve.StateUnavailableEvidence) {
			return reconcile.CodexLocationRetain, claim.CodexHome()
		}
		if !qualified {
			return reconcile.CodexLocationBlocked, claim.CodexHome()
		}
		if recorded.IsZero() {
			recorded = claim.CodexHome()
		}
		break
	}

	if observed.IsZero() && (correlation.State() == relationobserve.StateMissing ||
		correlation.State() == relationobserve.StateExactCorrelation) {
		return reconcile.CodexLocationBlocked, recorded
	}
	return reconcile.CodexLocationOrdinary, recorded
}
