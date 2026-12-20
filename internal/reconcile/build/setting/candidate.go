package setting

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// Candidate retains all participants, including the ones omitted from a
// diagnostic render. Only a complete assessment can return an executable plan.
type Candidate struct {
	projections     []Projection
	request         *aggregate.Composition
	diagnostic      bool
	manage, replace bool
}

func NewCandidate(before aggregate.Snapshot, projections []Projection, intents []aggregate.ProjectionIntent, manage, replace bool) (Candidate, error) {
	c := Candidate{projections: projections, manage: manage, replace: replace}
	active := make(map[aggregate.ProjectionAddress]struct{})
	for _, p := range projections {
		if p.Kind == reconcile.AggregateBlocked {
			c.diagnostic = true
			continue
		}
		address := p.Contract.Address()
		if _, duplicate := active[address]; duplicate {
			return Candidate{}, fmt.Errorf("duplicate active projection")
		}
		active[address] = struct{}{}
	}
	for _, intent := range intents {
		address := intent.Before().Contract().Address()
		if _, ok := active[address]; !ok {
			return Candidate{}, fmt.Errorf("unexpected document edit")
		}
		delete(active, address)
	}
	if len(active) != 0 {
		return Candidate{}, fmt.Errorf("missing document edit")
	}
	if c.diagnostic {
		if _, _, lock := LockFailure(projections); lock || len(intents) == 0 {
			return c, nil
		}
		subset, err := aggregateIntentSnapshot(before.DocumentExisted(), intents)
		if err != nil {
			return Candidate{}, err
		}
		before = subset
	}
	plan, err := aggregate.NewPlan(before, intents)
	if err != nil {
		return Candidate{}, err
	}
	c.request = plan.Composition()
	return c, nil
}

func (c Candidate) Request() *aggregate.Composition { return c.request }

func (c Candidate) Projections() []Projection { return c.projections }

// WithoutCollisions diagnoses surviving entries on the original image. The
// colliding insertions stay blocked members of the assessment.
func (c Candidate) WithoutCollisions(conflicts map[output.KeyPath]bool) (Candidate, error) {
	plan := c.request.Plan()
	projections := slices.Clone(c.projections)
	for i, p := range projections {
		if p.Kind != reconcile.AggregateBlocked && conflicts[p.Contract.Address().KeyPath()] {
			projections[i] = Block(p, reconcile.ReasonUnmanagedOutputExists,
				"another Pi server in this file would use the same tool namespace; remove it or choose a different name")
		}
	}
	intents := plan.Intents()
	var remaining []aggregate.ProjectionIntent
	for _, intent := range intents {
		if !conflicts[intent.Before().Contract().Address().KeyPath()] {
			remaining = append(remaining, intent)
		}
	}
	if len(remaining) == len(intents) {
		return Candidate{}, fmt.Errorf("name collision did not identify an edit")
	}
	return NewCandidate(plan.Before(), projections, remaining, c.manage, c.replace)
}

func (c Candidate) Failed(detail string) []Projection {
	if c.diagnostic {
		return c.projections
	}
	refused := make([]Projection, len(c.projections))
	for i, p := range c.projections {
		refused[i] = Block(p, reconcile.ReasonInvalidDesiredState, detail)
	}
	return refused
}

// Composed binds normalized results before measuring the occupancy of new
// contributions. The encoder's bytes never enter this assessment.
type Composed struct {
	candidate   Candidate
	projections []Projection
}

func (c Candidate) Bind(result aggregate.CompositionResult) (Composed, error) {
	expected, ok := c.request.Expected(result)
	if !ok {
		return Composed{}, fmt.Errorf("render does not belong to the current document assessment")
	}
	byAddress := make(map[aggregate.ProjectionAddress]aggregate.ProjectionState)
	for _, state := range expected.States() {
		byAddress[state.Contract().Address()] = state
	}
	projections := slices.Clone(c.projections)
	for i, p := range projections {
		if p.Kind != reconcile.AggregateBlocked {
			projections[i].Expected = byAddress[p.Contract.Address()]
		}
	}
	return Composed{candidate: c, projections: projections}, nil
}

type OccupancyRequest struct {
	Before   aggregate.ProjectionState
	Entering aggregate.ContributionSet
}

func (c Composed) Occupancy() []OccupancyRequest {
	var requests []OccupancyRequest
	for _, p := range c.projections {
		if p.Kind == reconcile.AggregateBlocked {
			continue
		}
		if entering := p.Entering(c.candidate.replace); entering != nil {
			requests = append(requests, OccupancyRequest{Before: p.Before, Entering: *entering})
		}
	}
	return requests
}

// Assess keeps specific conflicts from a diagnostic subset, never its
// successful actions. Settlement checks the remaining participant rights.
func (c Composed) Assess(occupancy map[aggregate.ProjectionAddress]aggregate.ContributionOccupancySet) ([]Projection, bool) {
	projections := slices.Clone(c.candidate.projections)
	for i, p := range c.projections {
		if p.Kind == reconcile.AggregateBlocked {
			continue
		}
		p = p.Assess(c.candidate.manage, c.candidate.replace, occupancy[p.Contract.Address()])
		if !c.candidate.diagnostic || p.Kind == reconcile.AggregateBlocked {
			projections[i] = p
		}
	}
	return projections, c.candidate.request != nil && !c.candidate.diagnostic
}

func aggregateIntentSnapshot(exists bool, intents []aggregate.ProjectionIntent) (aggregate.Snapshot, error) {
	states := make([]aggregate.ProjectionState, 0, len(intents))
	contracts := make([]aggregate.ProjectionContract, 0, len(intents))
	for _, intent := range intents {
		state := intent.Before()
		states = append(states, state)
		contracts = append(contracts, state.Contract())
	}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		return aggregate.Snapshot{}, err
	}
	return aggregate.NewSnapshot(exists, selection, states)
}
