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
	address := projection.contract.Address()
	document := address.Document()
	if document.Scope() != target.ScopeGlobal {
		return projection
	}

	preblocked := projection.kind == reconcile.AggregateBlocked
	key := ownershipObservationKey{
		destination: document.AggregateRoot(),
		footprint:   address.Footprint(),
	}
	observation, observed := observations[key]
	if !observed || owner.IsZero() {
		if preblocked {
			return projection
		}
		return blockAggregateProjection(
			projection,
			reconcile.ReasonOwnershipObservationMissing,
			"durable ownership observation and owner authority are required for a global aggregate projection",
		)
	}
	if _, conflicted := conflicts[key]; conflicted {
		return blockAggregateProjection(
			projection,
			reconcile.ReasonOwnershipConflict,
			"global aggregate projection overlaps another managed address",
		)
	}

	if detail := observation.PlacementFailure(); detail != "" {
		return blockAggregateProjection(projection, reconcile.ReasonOwnershipConflict, detail)
	}
	claim, claimed := observation.Claim().Get()
	hasState := len(projection.previous) != 0
	if !claimed {
		if hasState {
			return blockAggregateProjection(
				projection,
				reconcile.ReasonOwnershipClaimMissing,
				"managed global aggregate state has no durable ownership claim",
			)
		}
		return projection
	}
	observedAddress, exact := observation.ExactAddress()
	matches := exact && claim.Address().Equal(observedAddress)
	if _, native := aggregate.AgentConfigSyntaxForCodec(projection.contract.CodecContractID()); native && hasState {
		matches = observation.CorrelatesClaimAddress()
	}
	if !matches || !claim.OwnedBy(owner) {
		return blockAggregateProjection(
			projection,
			reconcile.ReasonOwnershipConflict,
			fmt.Sprintf("global aggregate projection is claimed by manifest %q", claim.Owner().ManifestPath()),
		)
	}
	if claim.State() == ownership.ClaimReserved {
		return blockAggregateProjection(
			projection,
			reconcile.ReasonOwnershipReserved,
			fmt.Sprintf("global aggregate projection is reserved by interrupted operation %q", claim.OperationID()),
		)
	}
	if !hasState {
		return blockAggregateProjection(
			projection,
			reconcile.ReasonOwnershipStateConflict,
			"active durable claim has no matching local managed aggregate state",
		)
	}
	return projection
}
