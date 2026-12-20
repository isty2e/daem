package setting

import (
	"slices"

	"github.com/isty2e/daem/internal/reconcile"
)

// Settle checks all participants, including blocked units with readable
// placement evidence. No candidate grants a host edit if a sibling blocks it.
func (c Control) Settle(projections []Projection, hooks HookProposals, selected reconcile.SelectedProjections, before, after bool) (reconcile.AggregateDecisionKind, reconcile.ActionReason, string) {
	blocked := false
	incomplete := false
	for i, p := range projections {
		for j := range p.Subjects {
			p.Subjects[j].MutatesHost = false
		}
		hooks.bind(&p, selected)
		projections[i] = c.CheckProjection(p)
		incomplete = incomplete || projections[i].Kind == ""
		blocked = blocked || projections[i].Kind == reconcile.AggregateBlocked
	}
	if !blocked && incomplete {
		for i, p := range projections {
			if p.Kind == "" {
				projections[i] = Block(p, reconcile.ReasonInvalidDesiredState, "missing contribution assessment")
			}
		}
		blocked = true
	}
	if blocked {
		reason, detail := firstAggregateProjectionFailure(projections)
		_, _, lock := LockFailure(projections)
		for i, p := range projections {
			if p.Kind == "" {
				why, message := SiblingBlock(lock)
				projections[i] = Block(p, why, message)
			}
		}
		return reconcile.AggregateBlocked, reason, detail
	}
	kind, reason := DocumentChange(before, after, projections)
	for i := range projections {
		projection := &projections[i]
		change := editsHost(projection.Kind)
		for j := range projection.Subjects {
			delta := &projection.Subjects[j]
			delta.MutatesHost = change && !delta.RetiresAbsent &&
				delta.Kind != reconcile.AggregateNoOp && delta.Kind != reconcile.AggregateRecord && delta.Kind != reconcile.AggregateBlocked
		}
	}
	return kind, reason, ""
}

func (checks Control) CheckProjection(projection Projection) Projection {
	address := projection.Contract.Address()
	for _, subject := range projectionSubjects(projection) {
		finding := checks.Plan(subject, address.Document(), address.Footprint(), projection.Kind != reconcile.AggregateNoOp)
		if !finding.Overrides(projection.Reason) {
			continue
		}
		return Block(projection, finding.Reason, finding.Detail)
	}
	return projection
}

func firstAggregateProjectionFailure(
	projections []Projection,
) (reconcile.ActionReason, string) {
	if reason, detail, found := LockFailure(projections); found {
		return reason, detail
	}
	for _, projection := range projections {
		if projection.Kind == reconcile.AggregateBlocked && (projection.Reason.IsOwnershipBlock() || projection.Reason == reconcile.ReasonDestinationConflict) {
			return projection.Reason, projection.Detail
		}
	}
	for _, projection := range projections {
		if projection.Kind == reconcile.AggregateBlocked && projection.Reason != reconcile.ReasonAggregateSiblingBlocked {
			return projection.Reason, projection.Detail
		}
	}
	return reconcile.ReasonInvalidDesiredState, "aggregate document is blocked"
}

func SiblingBlock(lockReadiness bool) (reconcile.ActionReason, string) {
	if lockReadiness {
		return reconcile.ReasonAggregateLockBlocked, "aggregate projection is blocked by another contribution's lock readiness"
	}
	return reconcile.ReasonAggregateSiblingBlocked, "another entry in the same document is blocked"
}

func LockFailure(
	projections []Projection,
) (reconcile.ActionReason, string, bool) {
	for _, projection := range projections {
		for _, delta := range projection.Subjects {
			if delta.Kind == reconcile.AggregateBlocked &&
				delta.Reason != reconcile.ReasonAggregateLockBlocked &&
				delta.Reason.IsLockReadinessError() {
				return delta.Reason, delta.Detail, true
			}
		}
	}
	for _, projection := range projections {
		if projection.Kind == reconcile.AggregateBlocked && projection.Reason.IsLockReadinessError() {
			return projection.Reason, projection.Detail, true
		}
		for _, delta := range projection.Subjects {
			if delta.Kind == reconcile.AggregateBlocked && delta.Reason.IsLockReadinessError() {
				return delta.Reason, delta.Detail, true
			}
		}
	}
	return "", "", false
}

func editsHost(kind reconcile.AggregateDecisionKind) bool {
	return kind == reconcile.AggregateCreate || kind == reconcile.AggregateReplace || kind == reconcile.AggregateRemove
}

func DocumentChange(
	before, after bool,
	projections []Projection,
) (reconcile.AggregateDecisionKind, reconcile.ActionReason) {
	if !slices.ContainsFunc(projections, func(p Projection) bool { return editsHost(p.Kind) }) {
		for _, projection := range projections {
			if projection.MutatesState() {
				return reconcile.AggregateRecord, projection.Reason
			}
		}
		return reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
	}
	switch {
	case !before && after:
		return reconcile.AggregateCreate, reconcile.ReasonMissingOutput
	case before && !after:
		return reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
	}
	return reconcile.AggregateReplace, reconcile.ReasonContentChanged
}
