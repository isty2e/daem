package projection

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

func blockedAggregateDocument(
	groups []aggregateGroupInput,
	address aggregate.DocumentAddress,
	codecContractID aggregate.CodecContractID,
	reason reconcile.ActionReason,
	detail string,
	liveFailure *observe.AggregateObservationFailure,
) aggregateDecision {
	projections := make([]aggregateProjectionDecision, 0, len(groups))
	hasLockBlocker := aggregateGroupsHaveLockReadinessBlocker(groups)
	for _, group := range groups {
		desired, _ := aggregateContributionSet(group.desired)
		projection := group.initialProjection(desired, aggregate.ProjectionState{})
		if projection.kind == reconcile.AggregateBlocked {
			projections = append(projections, projection)
			continue
		}
		if hasLockBlocker {
			siblingReason, siblingDetail := aggregateSiblingBlock(true)
			projections = append(projections, blockAggregateProjection(projection, siblingReason, siblingDetail))
			continue
		}
		projection = blockAggregateProjection(projection, reason, detail)
		for i := range projection.deltas {
			projection.deltas[i].liveFailure = liveFailure
		}
		projections = append(projections, projection)
	}
	decisionReason, decisionDetail := firstAggregateProjectionFailure(projections)
	return aggregateDecision{
		kind: reconcile.AggregateBlocked, reason: decisionReason, detail: decisionDetail,
		documentAddress: address, codecContractID: codecContractID, projections: projections,
	}
}

func finalizeBlockedAggregateDocument(
	address aggregate.DocumentAddress,
	codecContractID aggregate.CodecContractID,
	projections []aggregateProjectionDecision,
	evidence observe.AggregateEvidence,
) aggregateDecision {
	reason, detail := firstAggregateProjectionFailure(projections)
	_, _, hasLockBlocker := firstAggregateProjectionLockFailure(projections)
	for index := range projections {
		if projections[index].kind != "" {
			continue
		}
		siblingReason, siblingDetail := aggregateSiblingBlock(hasLockBlocker)
		projections[index] = blockAggregateProjection(
			projections[index],
			siblingReason,
			siblingDetail,
		)
	}
	decision := aggregateDecision{
		kind: reconcile.AggregateBlocked, reason: reason, detail: detail,
		documentAddress: address, codecContractID: codecContractID,
		projections: cloneAggregateProjectionDecisions(projections),
		document:    evidence.Document(), snapshot: evidence.Snapshot(), evidence: evidence,
	}
	decision.disableHostMutation()
	return decision
}

func firstAggregateProjectionFailure(
	projections []aggregateProjectionDecision,
) (reconcile.ActionReason, string) {
	if reason, detail, found := firstAggregateProjectionLockFailure(projections); found {
		return reason, detail
	}
	for _, projection := range projections {
		if projection.kind == reconcile.AggregateBlocked && (projection.reason.IsOwnershipBlock() || projection.reason == reconcile.ReasonDestinationConflict) {
			return projection.reason, projection.detail
		}
	}
	for _, projection := range projections {
		if projection.kind == reconcile.AggregateBlocked && projection.reason != reconcile.ReasonAggregateSiblingBlocked {
			return projection.reason, projection.detail
		}
	}
	return reconcile.ReasonInvalidDesiredState, "aggregate document is blocked"
}

func aggregateSiblingBlock(lockReadiness bool) (reconcile.ActionReason, string) {
	if lockReadiness {
		return reconcile.ReasonAggregateLockBlocked, "aggregate projection is blocked by another contribution's lock readiness"
	}
	return reconcile.ReasonAggregateSiblingBlocked, "another entry in the same document is blocked"
}

func firstAggregateProjectionLockFailure(
	projections []aggregateProjectionDecision,
) (reconcile.ActionReason, string, bool) {
	for _, projection := range projections {
		for _, delta := range projection.deltas {
			if delta.kind == reconcile.AggregateBlocked &&
				delta.reason != reconcile.ReasonAggregateLockBlocked &&
				delta.reason.IsLockReadinessError() {
				return delta.reason, delta.detail, true
			}
		}
	}
	for _, projection := range projections {
		if projection.kind == reconcile.AggregateBlocked && projection.reason.IsLockReadinessError() {
			return projection.reason, projection.detail, true
		}
		for _, delta := range projection.deltas {
			if delta.kind == reconcile.AggregateBlocked && delta.reason.IsLockReadinessError() {
				return delta.reason, delta.detail, true
			}
		}
	}
	return "", "", false
}

func classifyAggregateDocument(
	before aggregate.Document,
	after aggregate.Document,
	projections []aggregateProjectionDecision,
) (reconcile.AggregateDecisionKind, reconcile.ActionReason) {
	projectionMutatesHost := false
	for _, projection := range projections {
		if projection.kind == reconcile.AggregateCreate ||
			projection.kind == reconcile.AggregateReplace ||
			projection.kind == reconcile.AggregateRemove {
			projectionMutatesHost = true
			break
		}
	}
	if !projectionMutatesHost {
		for _, projection := range projections {
			if projection.MutatesState() {
				return reconcile.AggregateRecord, projection.reason
			}
		}
		return reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
	}
	switch {
	case !before.Exists() && after.Exists():
		return reconcile.AggregateCreate, reconcile.ReasonMissingOutput
	case before.Exists() && !after.Exists():
		return reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
	}
	return reconcile.AggregateReplace, reconcile.ReasonContentChanged
}

func (decision *aggregateDecision) enableHostMutation() {
	if !decision.MutatesHost() {
		return
	}
	for projectionIndex := range decision.projections {
		projection := &decision.projections[projectionIndex]
		projectionMutatesHost := projection.kind == reconcile.AggregateCreate ||
			projection.kind == reconcile.AggregateReplace ||
			projection.kind == reconcile.AggregateRemove
		for deltaIndex := range projection.deltas {
			delta := &projection.deltas[deltaIndex]
			delta.mutatesHost = projectionMutatesHost && !delta.retiresAbsent &&
				delta.kind != reconcile.AggregateNoOp &&
				delta.kind != reconcile.AggregateRecord &&
				delta.kind != reconcile.AggregateBlocked
		}
	}
}

func (decision *aggregateDecision) disableHostMutation() {
	for projectionIndex := range decision.projections {
		for deltaIndex := range decision.projections[projectionIndex].deltas {
			decision.projections[projectionIndex].deltas[deltaIndex].mutatesHost = false
		}
	}
}
