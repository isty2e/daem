package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathConstraints keeps exclusions outside the selected targets visible
// both at first entry and when the last recorded use leaves.
type ManagedPathConstraints struct {
	holds    map[topology.SubjectID]pathHold
	excluded map[topology.SubjectID][]lockrefine.ExcludedPathUse
}

// Inventory classifies occupancy against current State, without authorizing
// a release or treating an excluded path as an ordinary removal.
func InventoryPathConstraints(excluded map[topology.SubjectID][]lockrefine.ExcludedPathUse) ManagedPathConstraints {
	return ManagedPathConstraints{excluded: excluded}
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
	reason      reconcile.ActionReason
	detail      string
	destination output.Destination
	excluded    []target.Target
}

func (hold pathHold) block(facts reconcile.ManagedPathDecisionInput) reconcile.ManagedPathDecisionInput {
	finding := hold.finding()
	return newManagedPathBlocked(facts, finding.Reason, finding.Detail)
}

func (hold pathHold) finding() control.Finding {
	if hold.reason != "" {
		return control.Finding{Reason: hold.reason, Detail: hold.detail}
	}
	if hold.detail != "" {
		return control.Finding{Reason: reconcile.ReasonDestinationConflict, Detail: hold.detail}
	}
	return control.Finding{Reason: reconcile.ReasonDestinationConflict, Detail: fmt.Sprintf(
		"cannot vacate %q: excluded %v; exclude every recorded user here or provide an excluded recipe covering this destination to release it", hold.destination, hold.excluded,
	)}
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

func (exclusions pathExclusions) participation(requested, recorded []target.Target, selection reconcile.SelectedTargets) []reconcile.PathUse {
	peers := mergeManagedPathConsumers(exclusions.covering, exclusions.possible)
	users := mergeManagedPathConsumers(requested, recorded)
	var result []reconcile.PathUse
	for _, consumer := range mergeManagedPathConsumers(users, peers) {
		use := reconcile.PathUse{
			Target: consumer, Selected: selection.Contains(consumer),
			Requested: slices.Contains(requested, consumer), Recorded: slices.Contains(recorded, consumer),
		}
		switch {
		case slices.Contains(exclusions.covering, consumer):
			use.Exclusion = reconcile.ExcludedHere
		case slices.Contains(exclusions.recorded, consumer):
			use.Exclusion = reconcile.ExcludedRecorded
		case slices.Contains(exclusions.possible, consumer):
			use.Exclusion = reconcile.ExcludedPossible
		}
		result = append(result, use)
	}
	return result
}

// LocalReleaseExclusions counts only recorded uses and exact covering recipes.
// A possible overlap can prevent deletion but cannot select a handoff.
func LocalReleaseExclusions(state durable.ManagedPathState, uses []lockrefine.ExcludedPathUse) (targets []target.Target, allRecordedExcluded bool) {
	exclusions := exclusionsAt(state, uses)
	return mergeManagedPathConsumers(exclusions.recorded, exclusions.covering), exclusions.allRecordedExcluded(state)
}

func (exclusions pathExclusions) allRecordedExcluded(state durable.ManagedPathState) bool {
	return len(exclusions.recorded) == len(state.ConsumerTargets())
}

// PathExclusionTargets includes recorded users affected by a possible hold.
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
	allExcluded := exclusions.allRecordedExcluded(state)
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

func indexActivePathUses(expectations []reconcile.ManagedPathDecisionInput) activePathUses {
	active := activePathUses{
		bySubject: make(map[topology.SubjectID]reconcile.ManagedPathDecisionInput),
		byUse:     make(map[pathUse]topology.SubjectID),
	}
	for _, facts := range expectations {
		if id, ok := topologyprojection.EntityID(facts.Subject); !ok || !realization.HasDirectPathUses(id) {
			continue
		}
		active.bySubject[facts.Subject] = facts
		for _, consumer := range facts.ConsumerTargets {
			active.byUse[pathUse{facts.Subject.Key(), consumer}] = facts.Subject
		}
	}
	return active
}

// PathSelectionError describes an incomplete transition using only declared
// or recorded destinations and target names.
type PathSelectionError struct{ detail string }

func (err PathSelectionError) Error() string { return err.detail }

// Check every recorded association, including a second one left at the
// old placement after an earlier partial move.
func (active activePathUses) movesFrom(
	state durable.ManagedPathState, targets reconcile.SelectedTargets, projections reconcile.SelectedProjections,
) ([]topology.SubjectID, error) {
	subject := state.Subject()
	selected := projections.Includes(subject)
	var arrivals []topology.SubjectID
	for _, consumer := range state.ConsumerTargets() {
		if !targets.Contains(consumer) {
			continue
		}
		arrival, ok := active.byUse[pathUse{subject.Key(), consumer}]
		if !ok || arrival == subject || slices.Contains(arrivals, arrival) {
			continue
		}
		if projections.Includes(arrival) != selected {
			return nil, PathSelectionError{fmt.Sprintf(
				"moving %s from %q to %q requires both placements", consumer, state.Destination(), active.bySubject[arrival].Destination,
			)}
		}
		if selected {
			arrivals = append(arrivals, arrival)
		}
	}
	return arrivals, nil
}

func requirePathSuccessor(state durable.ManagedPathState, request reconcile.ManagedPathDecisionInput, targets reconcile.SelectedTargets) error {
	consumers := state.ConsumerTargets()
	if !slices.ContainsFunc(consumers, targets.Contains) {
		return nil
	}
	for _, next := range request.ConsumerTargets {
		if targets.Contains(next) || slices.Contains(consumers, next) {
			return nil
		}
	}
	return PathSelectionError{fmt.Sprintf(
		"leaving %q requires selecting a successor from %v in the same apply", state.Destination(), request.ConsumerTargets,
	)}
}

type pathMoveSources map[topology.SubjectID][]topology.SubjectID

func (active activePathUses) selectedMoves(
	states []durable.ManagedPathState, targets reconcile.SelectedTargets, projections reconcile.SelectedProjections,
	inspectionHolds map[topology.SubjectID]pathHold,
) (pathMoveSources, error) {
	sources := make(pathMoveSources)
	for _, state := range states {
		subject := state.Subject()
		arrivals, err := active.movesFrom(state, targets, projections)
		if err != nil {
			return nil, err
		}
		for _, arrival := range arrivals {
			sources[arrival] = append(sources[arrival], subject)
		}

		request, continuing := active.bySubject[subject]
		if !continuing || !projections.Includes(subject) {
			continue
		}
		unselected := slices.DeleteFunc(state.ConsumerTargets(), targets.Contains)
		sameOutput := request.Scope == state.Scope() && request.Destination == state.Destination()
		if sameOutput && len(unselected) == 0 {
			if err := requirePathSuccessor(state, request, targets); err != nil {
				if inspectionHolds == nil {
					return nil, err
				}
				inspectionHolds[subject] = pathHold{detail: err.Error()}
			}
		}

		// One placement cannot keep the old name for just some consumers.
		if !sameOutput && len(unselected) != 0 && slices.ContainsFunc(request.ConsumerTargets, targets.Contains) {
			err := PathSelectionError{fmt.Sprintf(
				"moving %q to %q also requires selecting the recorded users %v", state.Destination(), request.Destination, unselected,
			)}
			if inspectionHolds == nil {
				return nil, err
			}
			inspectionHolds[subject] = pathHold{detail: err.Error()}
		}
	}
	return sources, nil
}
