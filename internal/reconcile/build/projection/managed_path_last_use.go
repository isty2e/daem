package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// ManagedPathConstraints keeps exclusions outside the selected targets visible
// both at first entry and when the last recorded use leaves.
type ManagedPathConstraints struct {
	holds    map[topology.SubjectID]pathHold
	excluded map[topology.SubjectID][]lockrefine.ExcludedPathUse
}

func (constraints ManagedPathConstraints) excludedPeers(input reconcile.ManagedPathDecisionInput) []target.Target {
	uses := constraints.excluded[input.Subject]
	if len(uses) == 0 {
		return nil
	}
	peers := classifyExclusions(input.Subject, input.Scope, input.Destination, nil, uses)
	return mergeManagedPathConsumers(peers.covering, peers.possible)
}

type pathHold struct {
	destination output.Destination
	excluded    []target.Target
}

func (hold pathHold) block(facts reconcile.ManagedPathDecisionInput) managedPathDecision {
	return newManagedPathBlocked(facts, reconcile.ReasonDestinationConflict, fmt.Sprintf(
		"cannot vacate %q: clarify the placement or exclusions for %v before ending management", hold.destination, hold.excluded,
	))
}

type pathExclusions struct {
	recorded []target.Target
	covering []target.Target
	possible []target.Target
}

func exclusionsAt(state durable.ManagedPathState, uses []lockrefine.ExcludedPathUse) pathExclusions {
	return classifyExclusions(state.Subject(), state.Scope(), state.Destination(), state.ConsumerTargets(), uses)
}

func classifyExclusions(
	subject topology.SubjectID,
	scope target.Scope,
	destination output.Destination,
	consumers []target.Target,
	uses []lockrefine.ExcludedPathUse,
) pathExclusions {
	var result pathExclusions
	for _, use := range uses {
		if slices.Contains(consumers, use.Consumer) {
			result.recorded = append(result.recorded, use.Consumer)
		} else if use.Recipe == nil {
			result.possible = append(result.possible, use.Consumer)
		}
		if recipe := use.Recipe; recipe != nil && recipe.PlacementID() == subject.Namespace() &&
			recipe.Scope() == scope && recipe.Destination() == destination {
			result.covering = append(result.covering, use.Consumer)
		}
	}
	return result
}

// PathExclusionTargets selects a recorded departure or an exact exclusion
// at this path. Selection does not authorize a partial release.
func PathExclusionTargets(state durable.ManagedPathState, uses []lockrefine.ExcludedPathUse) []target.Target {
	return exclusionsAt(state, uses).targets(state)
}

func (exclusions pathExclusions) targets(state durable.ManagedPathState) []target.Target {
	if len(exclusions.recorded)+len(exclusions.covering)+len(exclusions.possible) == 0 {
		return nil
	}
	return mergeManagedPathConsumers(state.ConsumerTargets(), exclusions.covering)
}

// A retained recipe has to cover this address. A recorded use still counts
// here even when its recipe now points elsewhere.
func (exclusions pathExclusions) canRelease(state durable.ManagedPathState, selected reconcile.SelectedTargets) (bool, error) {
	consumers := state.ConsumerTargets()
	allExcluded := len(exclusions.recorded) == len(consumers)
	if !allExcluded && len(exclusions.covering) == 0 {
		return false, nil
	}
	for _, consumer := range consumers {
		if !selected.Contains(consumer) {
			return false, fmt.Errorf("cannot release %q: recorded consumer %s is outside the selection", state.Destination(), consumer)
		}
	}
	if !allExcluded && !slices.ContainsFunc(exclusions.covering, selected.Contains) {
		return false, fmt.Errorf("cannot release %q: also select a covering exclusion from %v", state.Destination(), exclusions.covering)
	}
	return true, nil
}

// An entity-backed projection's key identifies the resource across placements.
// Look up each recorded consumer separately: the two ends of a move need not
// have identical sets of users.
type pathUse struct {
	resource string
	consumer target.Target
}

type activePathUses struct {
	bySubject map[topology.SubjectID]reconcile.ManagedPathDecisionInput
	byUse     map[pathUse]topology.SubjectID
}

func indexActivePathUses(expectations []ManagedPathExpectation) activePathUses {
	active := activePathUses{
		bySubject: make(map[topology.SubjectID]reconcile.ManagedPathDecisionInput),
		byUse:     make(map[pathUse]topology.SubjectID),
	}
	for _, expectation := range expectations {
		facts := expectation.decisionInput()
		active.bySubject[facts.Subject] = facts
		for _, consumer := range facts.ConsumerTargets {
			active.byUse[pathUse{facts.Subject.Key(), consumer}] = facts.Subject
		}
	}
	return active
}

func (active activePathUses) movesFrom(state durable.ManagedPathState, selection reconcile.SelectedTargets) []topology.SubjectID {
	var arrivals []topology.SubjectID
	for _, consumer := range state.ConsumerTargets() {
		if !selection.Contains(consumer) {
			continue
		}
		if subject, ok := active.byUse[pathUse{state.Subject().Key(), consumer}]; ok && subject != state.Subject() {
			arrivals = append(arrivals, subject)
		}
	}
	return arrivals
}
