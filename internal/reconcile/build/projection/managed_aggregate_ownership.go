package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func enforceAggregateDecisionOwnership(
	decision aggregateDecision,
	owner stateauthority.Authority,
	observations map[ownershipObservationKey]observe.OwnershipObservation,
	conflicts map[ownershipObservationKey]struct{},
) aggregateDecision {
	changed := false
	for index := range decision.projections {
		before := decision.projections[index]
		after := enforceAggregateProjectionOwnership(
			before,
			owner,
			observations,
			conflicts,
		)
		decision.projections[index] = after
		if before.kind != after.kind || before.reason != after.reason ||
			before.detail != after.detail {
			changed = true
		}
	}
	if !changed {
		return decision
	}
	decision.kind = reconcile.AggregateBlocked
	decision.reason, decision.detail = firstAggregateProjectionFailure(decision.projections)
	decision.disableHostMutation()
	return decision
}

func enforceAggregateProjectionOwnership(
	projection aggregateProjectionDecision,
	owner stateauthority.Authority,
	observations map[ownershipObservationKey]observe.OwnershipObservation,
	conflicts map[ownershipObservationKey]struct{},
) aggregateProjectionDecision {
	reason, detail := aggregateOwnershipBlock(projection.contract, len(projection.previous) != 0, owner, observations, conflicts)
	if reason == "" || reason == reconcile.ReasonOwnershipObservationMissing && projection.kind == reconcile.AggregateBlocked {
		return projection
	}
	return blockAggregateProjection(projection, reason, detail)
}

func aggregateOwnershipBlock(
	contract aggregate.ProjectionContract,
	hasState bool,
	owner stateauthority.Authority,
	observations map[ownershipObservationKey]observe.OwnershipObservation,
	conflicts map[ownershipObservationKey]struct{},
) (reconcile.ActionReason, string) {
	address := contract.Address()
	document := address.Document()
	if document.Scope() != target.ScopeGlobal {
		return "", ""
	}

	key := ownershipObservationKey{
		destination: document.AggregateRoot(),
		footprint:   address.Footprint(),
	}
	observation, observed := observations[key]
	if !observed || owner.IsZero() {
		return reconcile.ReasonOwnershipObservationMissing, "durable ownership observation and owner authority are required for a global aggregate projection"
	}
	if _, conflicted := conflicts[key]; conflicted {
		return reconcile.ReasonOwnershipConflict, "global aggregate projection overlaps another managed address"
	}

	if detail := observation.PlacementFailure(); detail != "" {
		return reconcile.ReasonOwnershipConflict, detail
	}
	claim, claimed := observation.Claim().Get()
	if !claimed {
		if hasState {
			return reconcile.ReasonOwnershipClaimMissing, "managed global aggregate state has no durable ownership claim"
		}
		return "", ""
	}
	observedAddress, exact := observation.ExactAddress()
	matches := exact && claim.Address().Equal(observedAddress)
	if _, native := aggregate.AgentConfigSyntaxForCodec(contract.CodecContractID()); native && hasState {
		matches = observation.CorrelatesClaimAddress()
	}
	if !matches || !claim.OwnedBy(owner) {
		return reconcile.ReasonOwnershipConflict, fmt.Sprintf("global aggregate projection is claimed by manifest %q", claim.Owner().ManifestPath())
	}
	if claim.State() == ownership.ClaimReserved {
		return reconcile.ReasonOwnershipReserved, fmt.Sprintf("global aggregate projection is reserved by interrupted operation %q", claim.OperationID())
	}
	if !hasState {
		return reconcile.ReasonOwnershipStateConflict, "active durable claim has no matching local managed aggregate state"
	}
	return "", ""
}
