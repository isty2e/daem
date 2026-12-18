package projection

import (
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

func enforceAggregateDecisionOwnership(
	decision aggregateDecision,
	checks setting.Control,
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
	checks setting.Control,
) aggregateProjectionDecision {
	if projection.reason.IsLockReadinessError() && projection.reason != reconcile.ReasonAggregateLockBlocked {
		return projection
	}
	address := projection.contract.Address()
	for _, subject := range aggregateProjectionSubjects(projection) {
		finding := checks.Plan(subject, address.Document(), address.Footprint(), projection.kind != reconcile.AggregateNoOp)
		if finding.Reason == "" {
			continue
		}
		if finding.Reason == reconcile.ReasonOwnershipObservationMissing && projection.kind == reconcile.AggregateBlocked && preventsProjectCheck(projection.reason) {
			continue
		}
		return blockAggregateProjection(projection, finding.Reason, finding.Detail)
	}
	return projection
}
