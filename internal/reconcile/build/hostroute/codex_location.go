package hostroute

import (
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	reconcile "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func codexRelationLocation(
	input RelationInput,
	item carrierRelationRecord,
	correlation relationobserve.CorrelationResult,
) reconcile.CodexRelationLocation {
	if item.relation.Target() != target.TargetCodex || item.lockBlock != reconcile.ReasonNone {
		return reconcile.CodexLocationOrdinary
	}
	observed := input.Observations.CodexHome()
	subject := item.contract.SubjectID()
	hasPending, unqualified := false, false
	for _, pending := range input.PendingInstalls {
		if pending.Owner().Equal(input.CurrentOwner) && pending.Identity().RelationSubject() == subject {
			hasPending = true
			unqualified = unqualified || locatedInAnotherCodexHome(pending.CodexHome(), observed)
		}
	}
	for _, pending := range input.PendingRemovals {
		if pending.Owner().Equal(input.CurrentOwner) && pending.Claim().Identity().RelationSubject() == subject {
			hasPending = true
		}
	}
	for _, claim := range input.ManagedClaims {
		if claim.Owner().Equal(input.CurrentOwner) && claim.Identity().RelationSubject() == subject {
			unqualified = unqualified || locatedInAnotherCodexHome(claim.CodexHome(), observed)
			if !hasPending && claim.MatchesLockedRecord(item.contract) &&
				(unqualified || correlation.State() == relationobserve.StateUnavailableEvidence) {
				return reconcile.CodexLocationRetain
			}
			break
		}
	}

	if unqualified {
		return reconcile.CodexLocationBlocked
	}
	return reconcile.CodexLocationOrdinary
}

// A known home must match by physical namespace, not by locator spelling.
func locatedInAnotherCodexHome(recorded, selected pathauthority.Reference) bool {
	return !recorded.IsZero() && (selected.IsZero() || !recorded.Identity().Equal(selected.Identity()))
}
