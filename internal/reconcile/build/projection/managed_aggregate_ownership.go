package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"

	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func enforceAggregateDecisionOwnership(
	decision aggregateDecision,
	checks ownershipChecks,
) aggregateDecision {
	changed := false
	for index := range decision.projections {
		before := decision.projections[index]
		after := enforceAggregateProjectionOwnership(before, checks)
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
	checks ownershipChecks,
) aggregateProjectionDecision {
	if projection.reason.IsLockReadinessError() {
		return projection
	}
	address := projection.contract.Address()
	for _, subject := range aggregateProjectionSubjects(projection) {
		if reason, detail, handled := checks.configurationChange(subject, address.Document(), address.Footprint()); handled {
			if reason == "" {
				return projection
			}
			return blockAggregateProjection(projection, reason, detail)
		}
	}
	reason, detail := aggregateOwnershipBlock(projection.contract, len(projection.previous) != 0, checks)
	if reason == "" && projection.kind != reconcile.AggregateNoOp && checks.settings.History(address.Document(), address.Footprint()).InvalidBaseline {
		reason, detail = invalidMembership()
	}
	if reason == "" {
		return projection
	}
	if reason == reconcile.ReasonOwnershipObservationMissing && projection.kind == reconcile.AggregateBlocked {
		if projection.contract.Address().Document().Scope() == target.ScopeGlobal || preventsProjectCheck(projection.reason) {
			return projection
		}
	}
	return blockAggregateProjection(projection, reason, detail)
}

func aggregateOwnershipBlock(
	contract aggregate.ProjectionContract,
	hasState bool,
	checks ownershipChecks,
) (reconcile.ActionReason, string) {
	address := contract.Address()
	document := address.Document()
	if document.Scope() == target.ScopeProject {
		return checks.projectBlock(document, address.Footprint())
	}

	key := ownershipObservationKey{
		destination: document.AggregateRoot(),
		footprint:   address.Footprint(),
	}
	observation, observed := checks.global[key]
	if !observed || checks.owner.IsZero() {
		return reconcile.ReasonOwnershipObservationMissing, "durable ownership observation and owner authority are required for a global aggregate projection"
	}
	if _, conflicted := checks.conflicts[key]; conflicted {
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
	if !matches || !claim.OwnedBy(checks.owner) {
		return reconcile.ReasonOwnershipConflict, fmt.Sprintf("global aggregate projection is claimed by manifest %q", claim.Owner().ManifestPath())
	}
	if claim.State() == ownership.ClaimReserved {
		return reconcile.ReasonOwnershipReserved, fmt.Sprintf("global aggregate projection is reserved by interrupted operation %q", claim.OperationID())
	}
	if history := checks.settings.History(document, address.Footprint()); history.Registration == observe.ActiveRegistration && history.BindingConflict {
		return registrationBlock(history)
	}
	if !hasState {
		return reconcile.ReasonOwnershipStateConflict, "active durable claim has no matching local managed aggregate state"
	}
	return "", ""
}
