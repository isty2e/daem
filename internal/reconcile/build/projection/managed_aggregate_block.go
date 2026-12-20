package projection

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

func blockedAggregateDocument(
	groups []setting.Group,
	address aggregate.DocumentAddress,
	codecContractID aggregate.CodecContractID,
	reason reconcile.ActionReason,
	detail string,
	liveFailure *observe.AggregateObservationFailure,
) aggregateDecision {
	projections := make([]setting.Projection, 0, len(groups))
	hasLockBlocker := aggregateGroupsHaveLockReadinessBlocker(groups)
	for _, group := range groups {
		desired, _ := setting.Contributions(group.Desired)
		projection := group.InitialProjection(desired, aggregate.ProjectionState{})
		if projection.Kind == reconcile.AggregateBlocked {
			projections = append(projections, projection)
			continue
		}
		if hasLockBlocker {
			siblingReason, siblingDetail := setting.SiblingBlock(true)
			projections = append(projections, setting.Block(projection, siblingReason, siblingDetail))
			continue
		}
		projection = setting.Block(projection, reason, detail)
		for i := range projection.Subjects {
			projection.Subjects[i].LiveFailure = liveFailure
		}
		projections = append(projections, projection)
	}
	return aggregateDecision{
		documentAddress: address, codecContractID: codecContractID, projections: projections,
	}
}

func finalizeBlockedAggregateDocument(
	address aggregate.DocumentAddress,
	codecContractID aggregate.CodecContractID,
	projections []setting.Projection,
	evidence observe.AggregateEvidence,
) aggregateDecision {
	return aggregateDecision{
		documentAddress: address, codecContractID: codecContractID, projections: projections,
		document: evidence.Document(), snapshot: evidence.Snapshot(), evidence: evidence,
	}
}
