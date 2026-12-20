package setting

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// Constraint is one fresh external condition that blocks a
// subject without changing its locked projection or granting mutation authority
// to the condition's observer.
type Constraint struct {
	subject topology.SubjectID
	reason  reconcile.ActionReason
	detail  string
}

// NewConstraint constructs one normalized planning constraint.
func NewConstraint(
	subject topology.SubjectID,
	reason reconcile.ActionReason,
	detail string,
) (Constraint, error) {
	if err := subject.Validate(); err != nil {
		return Constraint{}, fmt.Errorf("aggregate constraint subject: %w", err)
	}
	if reason == "" {
		return Constraint{}, fmt.Errorf("aggregate constraint reason is required")
	}
	if detail == "" {
		return Constraint{}, fmt.Errorf("aggregate constraint detail is required")
	}
	return Constraint{subject: subject, reason: reason, detail: detail}, nil
}

func (constraint Constraint) Subject() topology.SubjectID {
	return constraint.subject
}

func (constraint Constraint) Reason() reconcile.ActionReason {
	return constraint.reason
}

func (constraint Constraint) Detail() string {
	return constraint.detail
}

// Group includes all participants at one address, including retained handlers.
type Group struct {
	Contract   aggregate.ProjectionContract
	Desired    []aggregate.SubjectContribution
	Previous   []durable.ManagedAggregateState
	Relocating map[topology.SubjectID]struct{}
	Blocked    map[topology.SubjectID]Withheld
}

// Withheld identifies a contribution whose lock or preparation prevents use.
type Withheld struct {
	Item   aggregate.SubjectContribution
	Reason reconcile.ActionReason
	Detail string
}

func applyConstraints(
	blocked []Withheld,
	constraints []Constraint,
	expected map[topology.SubjectID]aggregate.SubjectContribution,
	states map[topology.SubjectID]durable.ManagedAggregateState,
) ([]Withheld, error) {
	alreadyBlocked := make(map[topology.SubjectID]struct{}, len(blocked))
	for _, fact := range blocked {
		alreadyBlocked[fact.Item.SubjectID()] = struct{}{}
	}
	seenConstraints := make(map[topology.SubjectID]struct{}, len(constraints))
	for index, constraint := range constraints {
		if err := constraint.Subject().Validate(); err != nil {
			return nil, fmt.Errorf("aggregate constraint[%d]: %w", index, err)
		}
		if constraint.Reason() == "" || constraint.Detail() == "" {
			return nil, fmt.Errorf("aggregate constraint[%d] is incomplete", index)
		}
		subject := constraint.Subject()
		if _, duplicate := seenConstraints[subject]; duplicate {
			return nil, fmt.Errorf("duplicate aggregate constraint for subject %q", subject)
		}
		seenConstraints[subject] = struct{}{}
		item, present := expected[subject]
		if !present {
			prior, selected := states[subject]
			if !selected {
				return nil, fmt.Errorf(
					"aggregate constraint subject %q has no selected expectation or prior state",
					subject,
				)
			}
			var err error
			item, err = aggregate.NewSubjectContribution(subject, prior.Contribution())
			if err != nil {
				return nil, err
			}
		}
		if _, blockedByLock := alreadyBlocked[subject]; blockedByLock {
			continue
		}
		blocked = append(blocked, Withheld{
			Item: item, Reason: constraint.Reason(), Detail: constraint.Detail(),
		})
		alreadyBlocked[subject] = struct{}{}
	}
	return blocked, nil
}

func desiredAggregateSubjects(
	values []aggregate.SubjectContribution,
	expected map[topology.SubjectID]aggregate.SubjectContribution,
	selection reconcile.SelectedTargets,
	projections reconcile.SelectedProjections,
) (map[topology.SubjectID]aggregate.SubjectContribution, error) {
	desired := make(map[topology.SubjectID]aggregate.SubjectContribution, len(values))
	for index, item := range values {
		contribution := item.Contribution()
		if !selection.Contains(contribution.Target()) || !projections.Includes(item.SubjectID()) {
			continue
		}
		expectedItem, declared := expected[item.SubjectID()]
		if !declared {
			return nil, fmt.Errorf("desired aggregate[%d] subject %q has no manifest lock expectation", index, item.SubjectID())
		}
		if !expectedItem.Contribution().Contract().Equal(contribution.Contract()) {
			return nil, fmt.Errorf("desired aggregate[%d] subject %q changes its static lock contract", index, item.SubjectID())
		}
		if _, duplicate := desired[item.SubjectID()]; duplicate {
			return nil, fmt.Errorf("duplicate desired aggregate subject %q", item.SubjectID())
		}
		desired[item.SubjectID()] = item
	}
	for subject := range expected {
		if _, present := desired[subject]; !present {
			return nil, fmt.Errorf("expected aggregate subject %q has no ephemeral desired contribution", subject)
		}
	}
	return desired, nil
}

func selectedAggregateStates(
	values []durable.ManagedAggregateState,
	selection reconcile.SelectedTargets,
	projections reconcile.SelectedProjections,
) (map[topology.SubjectID]durable.ManagedAggregateState, error) {
	states := make(map[topology.SubjectID]durable.ManagedAggregateState, len(values))
	for index, state := range values {
		if !selection.Contains(state.Contribution().Target()) || !projections.Includes(state.Subject()) {
			continue
		}
		if _, duplicate := states[state.Subject()]; duplicate {
			return nil, fmt.Errorf("duplicate managed aggregate state[%d] subject %q", index, state.Subject())
		}
		states[state.Subject()] = state
	}
	return states, nil
}
