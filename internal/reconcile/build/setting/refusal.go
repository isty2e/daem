package setting

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// FailedRead preserves the distinction between an unavailable document and
// an existing one whose contents did not establish a match for adoption.
func (batch Batch) FailedRead(failure observe.AggregateReadFailure, detail string, manage bool) []Projection {
	reason := reconcile.ReasonInvalidDesiredState
	if failure.ReadUnavailable() {
		reason = reconcile.ReasonMissingLiveObservation
	} else if manage && failure.ObservedExisting() && !aggregateGroupsHavePreviousState(batch.Groups) {
		reason = reconcile.ReasonUnmanagedOutputExists
	}
	return batch.blocked(reason, detail, &failure)
}

func (batch Batch) Blocked(reason reconcile.ActionReason, detail string) []Projection {
	return batch.blocked(reason, detail, nil)
}

// Keep direct refusals. A lock error blocks its siblings before a read
// failure can qualify any of them for deferral.
func (batch Batch) blocked(reason reconcile.ActionReason, detail string, liveFailure *observe.AggregateReadFailure) []Projection {
	groups := batch.Groups
	projections := make([]Projection, 0, len(groups))
	hasLockBlocker := aggregateGroupsHaveLockReadinessBlocker(groups)
	for _, group := range groups {
		desired, _ := Contributions(group.Desired)
		projection := group.InitialProjection(desired, aggregate.ProjectionState{})
		if projection.Kind == reconcile.AggregateBlocked {
			projections = append(projections, projection)
			continue
		}
		if hasLockBlocker {
			siblingReason, siblingDetail := SiblingBlock(true)
			projections = append(projections, Block(projection, siblingReason, siblingDetail))
			continue
		}
		projection = Block(projection, reason, detail)
		for i := range projection.Subjects {
			projection.Subjects[i].LiveFailure = liveFailure
		}
		projections = append(projections, projection)
	}
	return projections
}

func aggregateGroupsHaveLockReadinessBlocker(groups []Group) bool {
	for _, group := range groups {
		for _, fact := range group.Blocked {
			if fact.Reason.IsLockReadinessError() {
				return true
			}
		}
	}
	return false
}

func aggregateGroupsHavePreviousState(groups []Group) bool {
	for _, group := range groups {
		if len(group.Previous) != 0 {
			return true
		}
	}
	return false
}

func CheckPreconditions(expected []aggregate.OperationPrecondition, evidence []observe.AggregatePreconditionEvidence) ([]aggregate.OperationPrecondition, reconcile.ActionReason, string, error) {
	if len(evidence) != len(expected) {
		return nil, reconcile.ReasonMissingLiveObservation,
			fmt.Sprintf(
				"aggregate operation precondition evidence count = %d, want %d",
				len(evidence),
				len(expected),
			), nil
	}
	byPrecondition := make(map[aggregate.OperationPrecondition]observe.AggregatePreconditionEvidence, len(evidence))
	for _, item := range evidence {
		precondition := item.Precondition()
		if _, duplicate := byPrecondition[precondition]; duplicate {
			return nil, "", "", fmt.Errorf("duplicate aggregate operation precondition evidence")
		}
		byPrecondition[precondition] = item
	}
	for _, precondition := range expected {
		item, present := byPrecondition[precondition]
		if !present {
			return nil, reconcile.ReasonMissingLiveObservation,
				"fresh aggregate operation precondition evidence is required", nil
		}
		if !item.Satisfied() {
			return nil, reconcile.ReasonInvalidDesiredState,
				precondition.UnsatisfiedDetail(), nil
		}
	}
	return expected, "", "", nil
}
