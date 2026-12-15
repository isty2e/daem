package projection

import (
	"fmt"
	"sort"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func classifyAggregateProjection(
	codec aggregate.Codec,
	projection aggregateProjectionDecision,
	manageUnmanagedMatches bool,
	replacement *topologyprojection.AgentConfigKeySelection,
) (aggregateProjectionDecision, error) {
	previous := make(map[topology.SubjectID]aggregate.ManagedContribution, len(projection.previous))
	for _, state := range projection.previous {
		previous[state.Subject()] = state.Contribution()
	}
	desired := make(map[topology.SubjectID]aggregate.ManagedContribution)
	if projection.desired != nil {
		for _, item := range projection.desired.Contributions() {
			desired[item.SubjectID()] = item.Contribution()
		}
	}
	sameProjection := projection.before.SameManagedProjection(projection.expected)
	if replacement == nil && projection.hasManagedBaseline && !projection.handlersQualified &&
		projection.before.DeclaredProjection() != projection.managedBaseline &&
		!sameProjection {
		return blockAggregateProjection(
			projection,
			reconcile.ReasonDriftedOutput,
			"managed aggregate projection differs from statefile baseline",
		), nil
	}
	var entering aggregate.ContributionOccupancySet
	if replacement == nil && (len(previous) == 0 || projection.unowned != nil) && projection.before.Present() {
		if projection.desired == nil {
			return blockAggregateProjection(
				projection,
				reconcile.ReasonInvalidDesiredState,
				"unmanaged aggregate projection has no desired contribution",
			), nil
		}
		candidates := projection.unowned
		if candidates == nil {
			candidates = projection.desired
		}
		occupancy, err := codec.ClassifyContributionOccupancy(projection.before, *candidates)
		if err != nil {
			return aggregateProjectionDecision{}, fmt.Errorf(
				"observe aggregate subject occupancy: %w",
				err,
			)
		}
		if !manageUnmanagedMatches || !sameProjection {
			return blockUnmanagedAggregateProjection(projection, occupancy), nil
		}
		entering = occupancy
		for _, item := range candidates.Contributions() {
			state, covered := occupancy.State(item.SubjectID())
			if covered && state == aggregate.ContributionAmbiguous {
				return blockUnmanagedAggregateProjection(projection, occupancy), nil
			}
			if !covered || state != aggregate.ContributionPresent {
				return blockAggregateProjection(
					projection,
					reconcile.ReasonInvalidDesiredState,
					"exact unmanaged aggregate adoption lacks unambiguous subject occupancy",
				), nil
			}
		}
	}

	subjects := aggregateProjectionSubjects(projection)
	deltas := make([]aggregateSubjectDelta, 0, len(subjects))
	for _, subject := range subjects {
		before, hadBefore := previous[subject]
		after, hasAfter := desired[subject]
		delta := aggregateSubjectDelta{
			subject: subject, contract: projection.contract,
			previous: before, hasPrevious: hadBefore,
		}
		_, enteringPresent := entering.State(subject)
		switch {
		case replacement != nil && hasAfter && !sameProjection:
			delta.kind, delta.reason = reconcile.AggregateReplace, reconcile.ReasonContentChanged
			if !projection.before.Present() {
				delta.kind, delta.reason = reconcile.AggregateCreate, reconcile.ReasonMissingOutput
			}
		case hasAfter && sameProjection && enteringPresent:
			delta.kind, delta.reason = reconcile.AggregateRecord, reconcile.ReasonManagedExisting
		case !hadBefore && hasAfter:
			delta.kind, delta.reason = reconcile.AggregateCreate, reconcile.ReasonMissingOutput
		case hadBefore && !hasAfter:
			delta.kind, delta.reason = reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
			_, delta.retiresAbsent = projection.absentSubjects[subject]
		case hadBefore && hasAfter && before.Equal(after):
			delta.kind, delta.reason = reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
		case hadBefore && hasAfter && !before.Equal(after):
			if sameProjection {
				delta.kind, delta.reason = reconcile.AggregateRecord, reconcile.ReasonStateStale
				if aggregate.IsPiMCPSharedTransition(before.Contract(), after.Contract()) {
					delta.detail = "record shared Pi MCP management without changing the config file"
				}
			} else {
				delta.kind, delta.reason = reconcile.AggregateReplace, reconcile.ReasonContentChanged
			}
		default:
			delta.kind, delta.reason, delta.detail = reconcile.AggregateBlocked, reconcile.ReasonInvalidDesiredState, "aggregate subject has neither previous nor desired contribution"
		}
		deltas = append(deltas, delta)
	}
	projection.deltas = deltas
	projection.kind, projection.reason = classifyProjectionTransition(projection, sameProjection)
	if projection.unowned != nil && projection.kind == reconcile.AggregateRecord {
		projection.reason = reconcile.ReasonManagedExisting
	}
	return projection, nil
}

func blockUnmanagedAggregateProjection(
	projection aggregateProjectionDecision,
	occupancy aggregate.ContributionOccupancySet,
) aggregateProjectionDecision {
	projection.kind = reconcile.AggregateBlocked
	projection.reason = reconcile.ReasonUnmanagedOutputExists
	projection.detail = "aggregate projection exists without managed authority"
	projection.deltas = make([]aggregateSubjectDelta, 0, len(aggregateProjectionSubjects(projection)))
	for _, subject := range aggregateProjectionSubjects(projection) {
		previous, hasPrevious := aggregatePreviousContribution(projection, subject)
		delta := aggregateSubjectDelta{
			subject: subject, contract: projection.contract,
			previous: previous, hasPrevious: hasPrevious,
			kind:   reconcile.AggregateBlocked,
			reason: reconcile.ReasonUnmanagedOutputExists,
			detail: "aggregate projection exists without managed authority",
		}
		state, covered := occupancy.State(subject)
		if covered {
			delta.occupancy = state
		} else if projection.unowned != nil {
			delta.detail = "another hook in this settings file requires adoption"
		}
		projection.deltas = append(projection.deltas, delta)
	}
	return projection
}

func classifyProjectionTransition(
	projection aggregateProjectionDecision,
	sameProjection bool,
) (reconcile.AggregateDecisionKind, reconcile.ActionReason) {
	switch {
	case !projection.before.Present() && projection.expected.Present():
		return reconcile.AggregateCreate, reconcile.ReasonMissingOutput
	case projection.before.Present() && !projection.expected.Present():
		return reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
	case !sameProjection:
		return reconcile.AggregateReplace, reconcile.ReasonContentChanged
	}
	if aggregateProjectionOwnershipChanged(projection) {
		return reconcile.AggregateRecord, reconcile.ReasonStateStale
	}
	for _, delta := range projection.deltas {
		if aggregateSubjectDeltaMutatesState(delta) {
			return reconcile.AggregateRecord, delta.reason
		}
	}
	return reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
}

func aggregateProjectionOwnershipChanged(projection aggregateProjectionDecision) bool {
	previous, err := aggregateStateContributionSet(projection.previous)
	if err != nil {
		return true
	}
	switch {
	case previous == nil:
		return false
	case projection.desired == nil:
		return true
	default:
		return !previous.Equal(*projection.desired)
	}
}

func blockAggregateProjection(
	projection aggregateProjectionDecision,
	reason reconcile.ActionReason,
	detail string,
) aggregateProjectionDecision {
	subjects := aggregateProjectionSubjects(projection)
	projection.kind, projection.reason, projection.detail = reconcile.AggregateBlocked, reason, detail
	projection.deltas = make([]aggregateSubjectDelta, 0, len(subjects))
	for _, subject := range subjects {
		previous, hasPrevious := aggregatePreviousContribution(projection, subject)
		projection.deltas = append(projection.deltas, aggregateSubjectDelta{
			subject: subject, contract: projection.contract,
			previous: previous, hasPrevious: hasPrevious,
			kind: reconcile.AggregateBlocked, reason: reason, detail: detail,
		})
	}
	return projection
}

func blockAggregateProjectionFromFacts(
	projection aggregateProjectionDecision,
	group aggregateGroupInput,
) aggregateProjectionDecision {
	subjects := aggregateGroupSubjects(group)
	siblingReason, siblingDetail := aggregateGroupSiblingBlock(group, subjects)
	projection.kind = reconcile.AggregateBlocked
	projection.deltas = make([]aggregateSubjectDelta, 0, len(subjects))
	for _, subject := range subjects {
		fact, exact := group.blocked[subject]
		previous, hasPrevious := aggregatePreviousContribution(projection, subject)
		reason, detail := siblingReason, siblingDetail
		if exact {
			reason, detail = fact.reason, fact.detail
		}
		if projection.reason == "" || exact {
			projection.reason, projection.detail = reason, detail
		}
		projection.deltas = append(projection.deltas, aggregateSubjectDelta{
			subject: subject, contract: projection.contract,
			previous: previous, hasPrevious: hasPrevious,
			kind: reconcile.AggregateBlocked, reason: reason, detail: detail,
		})
	}
	return projection
}

func aggregateGroupSiblingBlock(
	group aggregateGroupInput,
	subjects []topology.SubjectID,
) (reconcile.ActionReason, string) {
	var first aggregateBlockedSubject
	found := false
	for _, subject := range subjects {
		fact, blocked := group.blocked[subject]
		if !blocked {
			continue
		}
		if !found {
			first, found = fact, true
		}
		if fact.reason.IsLockReadinessError() {
			return reconcile.ReasonAggregateLockBlocked,
				"aggregate projection is blocked by another contribution's lock readiness"
		}
	}
	if found {
		return first.reason, "aggregate projection is blocked by another contribution: " + first.detail
	}
	return reconcile.ReasonInvalidDesiredState, "aggregate projection is blocked"
}

func aggregatePreviousContribution(
	projection aggregateProjectionDecision,
	subject topology.SubjectID,
) (aggregate.ManagedContribution, bool) {
	for _, state := range projection.previous {
		if state.Subject() == subject {
			return state.Contribution(), true
		}
	}
	return aggregate.ManagedContribution{}, false
}

func aggregateProjectionSubjects(projection aggregateProjectionDecision) []topology.SubjectID {
	seen := make(map[topology.SubjectID]struct{}, len(projection.previous))
	for _, state := range projection.previous {
		seen[state.Subject()] = struct{}{}
	}
	if projection.desired != nil {
		for _, item := range projection.desired.Contributions() {
			seen[item.SubjectID()] = struct{}{}
		}
	}
	for _, delta := range projection.deltas {
		seen[delta.subject] = struct{}{}
	}
	subjects := make([]topology.SubjectID, 0, len(seen))
	for subject := range seen {
		subjects = append(subjects, subject)
	}
	sort.Slice(subjects, func(left int, right int) bool {
		return topology.CompareSubjectID(subjects[left], subjects[right]) < 0
	})
	return subjects
}

func aggregateSubjectDeltaMutatesState(delta aggregateSubjectDelta) bool {
	return delta.kind == reconcile.AggregateCreate || delta.kind == reconcile.AggregateReplace ||
		delta.kind == reconcile.AggregateRemove || delta.kind == reconcile.AggregateRecord
}
