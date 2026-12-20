package setting

import (
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/topology"
)

// Projection binds a managed contribution set to the observations needed to
// decide each subject. A shared handler container can have both owned and
// unowned members.
type Projection struct {
	reconcile.AggregateProjectionDecisionInput
	HandlersQualified bool
	Unowned           *aggregate.ContributionSet
	AbsentSubjects    map[topology.SubjectID]struct{}
	RemovalNotice     string
}

// Entering selects the contributions whose current occupancy needs to be
// measured. Previously managed members must not supply evidence for new ones.
func (p Projection) Entering(replace bool) *aggregate.ContributionSet {
	if replace || !p.Before.Present() || p.drifted() {
		return nil
	}
	if p.Unowned != nil {
		return p.Unowned
	}
	if len(p.Previous) != 0 {
		return nil
	}
	return p.Desired
}

func (p Projection) drifted() bool {
	return p.HasManagedBaseline && !p.HandlersQualified && p.Before.DeclaredProjection() != p.ManagedBaseline && !p.Before.SameManagedProjection(p.Expected)
}

// Assess compares canonical values and ownership after a candidate edit.
// Occupancy is measured by the adapter for exactly the entering subjects.
func (projection Projection) Assess(manageUnmanagedMatches, replace bool, occupancy aggregate.ContributionOccupancySet) Projection {
	previous := make(map[topology.SubjectID]aggregate.ManagedContribution, len(projection.Previous))
	for _, state := range projection.Previous {
		previous[state.Subject()] = state.Contribution()
	}
	desired := make(map[topology.SubjectID]aggregate.ManagedContribution)
	if projection.Desired != nil {
		for _, item := range projection.Desired.Contributions() {
			desired[item.SubjectID()] = item.Contribution()
		}
	}
	sameProjection := projection.Before.SameManagedProjection(projection.Expected)
	if !replace && projection.drifted() {
		return Block(
			projection,
			reconcile.ReasonDriftedOutput,
			"managed aggregate projection differs from statefile baseline",
		)
	}
	var entering aggregate.ContributionOccupancySet
	if !replace && len(previous) == 0 && projection.Before.Present() && projection.Desired == nil {
		return Block(
			projection,
			reconcile.ReasonInvalidDesiredState,
			"unmanaged aggregate projection has no desired contribution",
		)
	}
	if candidates := projection.Entering(replace); candidates != nil {
		if !manageUnmanagedMatches || !sameProjection {
			return blockUnmanagedAggregateProjection(projection, occupancy)
		}
		entering = occupancy
		for _, item := range candidates.Contributions() {
			state, covered := occupancy.State(item.SubjectID())
			if covered && state == aggregate.ContributionAmbiguous {
				return blockUnmanagedAggregateProjection(projection, occupancy)
			}
			if !covered || state != aggregate.ContributionPresent {
				return Block(
					projection,
					reconcile.ReasonInvalidDesiredState,
					"exact unmanaged aggregate adoption lacks unambiguous subject occupancy",
				)
			}
		}
	}

	subjects := projectionSubjects(projection)
	deltas := make([]reconcile.AggregateSubjectDecisionInput, 0, len(subjects))
	for _, subject := range subjects {
		before, hadBefore := previous[subject]
		after, hasAfter := desired[subject]
		delta := reconcile.AggregateSubjectDecisionInput{Subject: subject, Contract: projection.Contract}
		if hadBefore {
			delta.Previous = &before
		}
		_, enteringPresent := entering.State(subject)
		switch {
		case replace && hasAfter && !sameProjection:
			delta.Kind, delta.Reason = reconcile.AggregateReplace, reconcile.ReasonContentChanged
			if !projection.Before.Present() {
				delta.Kind, delta.Reason = reconcile.AggregateCreate, reconcile.ReasonMissingOutput
			}
		case hasAfter && sameProjection && enteringPresent:
			delta.Kind, delta.Reason = reconcile.AggregateRecord, reconcile.ReasonManagedExisting
		case !hadBefore && hasAfter:
			delta.Kind, delta.Reason = reconcile.AggregateCreate, reconcile.ReasonMissingOutput
		case hadBefore && !hasAfter:
			delta.Kind, delta.Reason = reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
			_, delta.RetiresAbsent = projection.AbsentSubjects[subject]
			delta.Detail = projection.RemovalNotice
		case hadBefore && hasAfter && before.Equal(after):
			delta.Kind, delta.Reason = reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
		case hadBefore && hasAfter && !before.Equal(after):
			if sameProjection {
				delta.Kind, delta.Reason = reconcile.AggregateRecord, reconcile.ReasonStateStale
			} else {
				delta.Kind, delta.Reason = reconcile.AggregateReplace, reconcile.ReasonContentChanged
			}
		default:
			delta.Kind, delta.Reason, delta.Detail = reconcile.AggregateBlocked, reconcile.ReasonInvalidDesiredState, "aggregate subject has neither previous nor desired contribution"
		}
		deltas = append(deltas, delta)
	}
	projection.Subjects = deltas
	projection.Kind, projection.Reason = classifyProjectionTransition(projection, sameProjection)
	if projection.Unowned != nil && projection.Kind == reconcile.AggregateRecord {
		projection.Reason = reconcile.ReasonManagedExisting
	}
	return projection
}

const unmanagedDetail = "aggregate projection exists without managed authority"

func blockUnmanagedAggregateProjection(
	projection Projection,
	occupancy aggregate.ContributionOccupancySet,
) Projection {
	projection.Kind = reconcile.AggregateBlocked
	projection.Reason = reconcile.ReasonUnmanagedOutputExists
	projection.Detail = unmanagedDetail
	projection.Subjects = make([]reconcile.AggregateSubjectDecisionInput, 0, len(projectionSubjects(projection)))
	for _, subject := range projectionSubjects(projection) {
		previous := aggregatePreviousContribution(projection, subject)
		delta := reconcile.AggregateSubjectDecisionInput{
			Subject: subject, Contract: projection.Contract,
			Previous: previous,
			Kind:     reconcile.AggregateBlocked,
			Reason:   reconcile.ReasonUnmanagedOutputExists,
			Detail:   unmanagedDetail,
		}
		state, covered := occupancy.State(subject)
		if covered {
			delta.Occupancy = state
		} else if projection.Unowned != nil {
			delta.Detail = "another hook in this settings file requires adoption"
		}
		projection.Subjects = append(projection.Subjects, delta)
	}
	return projection
}

func classifyProjectionTransition(
	projection Projection,
	sameProjection bool,
) (reconcile.AggregateDecisionKind, reconcile.ActionReason) {
	switch {
	case !projection.Before.Present() && projection.Expected.Present():
		return reconcile.AggregateCreate, reconcile.ReasonMissingOutput
	case projection.Before.Present() && !projection.Expected.Present():
		return reconcile.AggregateRemove, reconcile.ReasonRemovedFromManifest
	case !sameProjection:
		return reconcile.AggregateReplace, reconcile.ReasonContentChanged
	}
	if ownershipChanged(projection) {
		return reconcile.AggregateRecord, reconcile.ReasonStateStale
	}
	for _, delta := range projection.Subjects {
		if aggregateSubjectDeltaMutatesState(delta) {
			return reconcile.AggregateRecord, delta.Reason
		}
	}
	return reconcile.AggregateNoOp, reconcile.ReasonAlreadyCurrent
}

func ownershipChanged(projection Projection) bool {
	previous, err := PreviousContributions(projection.Previous)
	if err != nil {
		return true
	}
	switch {
	case previous == nil:
		return false
	case projection.Desired == nil:
		return true
	default:
		return !previous.Equal(*projection.Desired)
	}
}

func Block(
	projection Projection,
	reason reconcile.ActionReason,
	detail string,
) Projection {
	subjects := projectionSubjects(projection)
	projection.Kind, projection.Reason, projection.Detail = reconcile.AggregateBlocked, reason, detail
	projection.Subjects = make([]reconcile.AggregateSubjectDecisionInput, 0, len(subjects))
	for _, subject := range subjects {
		previous := aggregatePreviousContribution(projection, subject)
		projection.Subjects = append(projection.Subjects, reconcile.AggregateSubjectDecisionInput{
			Subject: subject, Contract: projection.Contract,
			Previous: previous,
			Kind:     reconcile.AggregateBlocked, Reason: reason, Detail: detail,
		})
	}
	return projection
}

func (projection Projection) refuseSubjects(subjects []topology.SubjectID, failures map[topology.SubjectID]control.Finding) Projection {
	siblingReason, siblingDetail := aggregateGroupSiblingBlock(failures, subjects)
	projection.Kind = reconcile.AggregateBlocked
	projection.Subjects = make([]reconcile.AggregateSubjectDecisionInput, 0, len(subjects))
	for _, subject := range subjects {
		fact, exact := failures[subject]
		previous := aggregatePreviousContribution(projection, subject)
		reason, detail := siblingReason, siblingDetail
		if exact {
			reason, detail = fact.Reason, fact.Detail
		}
		if projection.Reason == "" || exact {
			projection.Reason, projection.Detail = reason, detail
		}
		projection.Subjects = append(projection.Subjects, reconcile.AggregateSubjectDecisionInput{
			Subject: subject, Contract: projection.Contract,
			Previous: previous,
			Kind:     reconcile.AggregateBlocked, Reason: reason, Detail: detail,
		})
	}
	return projection
}

func aggregateGroupSiblingBlock(
	failures map[topology.SubjectID]control.Finding,
	subjects []topology.SubjectID,
) (reconcile.ActionReason, string) {
	var first control.Finding
	found := false
	for _, subject := range subjects {
		fact, blocked := failures[subject]
		if !blocked {
			continue
		}
		if !found {
			first, found = fact, true
		}
		if fact.Reason.IsLockReadinessError() {
			return reconcile.ReasonAggregateLockBlocked,
				"aggregate projection is blocked by another contribution's lock readiness"
		}
	}
	if found {
		return first.Reason, "aggregate projection is blocked by another contribution: " + first.Detail
	}
	return reconcile.ReasonInvalidDesiredState, "aggregate projection is blocked"
}

func aggregatePreviousContribution(
	projection Projection,
	subject topology.SubjectID,
) *aggregate.ManagedContribution {
	for _, state := range projection.Previous {
		if state.Subject() == subject {
			value := state.Contribution()
			return &value
		}
	}
	return nil
}

func projectionSubjects(projection Projection) []topology.SubjectID {
	seen := make(map[topology.SubjectID]struct{}, len(projection.Previous))
	for _, state := range projection.Previous {
		seen[state.Subject()] = struct{}{}
	}
	if projection.Desired != nil {
		for _, item := range projection.Desired.Contributions() {
			seen[item.SubjectID()] = struct{}{}
		}
	}
	for _, delta := range projection.Subjects {
		seen[delta.Subject] = struct{}{}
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

func aggregateSubjectDeltaMutatesState(delta reconcile.AggregateSubjectDecisionInput) bool {
	return delta.Kind == reconcile.AggregateCreate || delta.Kind == reconcile.AggregateReplace ||
		delta.Kind == reconcile.AggregateRemove || delta.Kind == reconcile.AggregateRecord
}

func (p Projection) MutatesState() bool {
	return slices.ContainsFunc(p.Subjects, aggregateSubjectDeltaMutatesState)
}

func Contributions(
	items []aggregate.SubjectContribution,
) (*aggregate.ContributionSet, error) {
	if len(items) == 0 {
		return nil, nil
	}
	set, err := aggregate.NewContributionSet(items)
	if err != nil {
		return nil, err
	}
	return &set, nil
}

func PreviousContributions(
	states []durable.ManagedAggregateState,
) (*aggregate.ContributionSet, error) {
	if len(states) == 0 {
		return nil, nil
	}
	items := make([]aggregate.SubjectContribution, 0, len(states))
	for _, state := range states {
		item, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return Contributions(items)
}
