package projection

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/topology"
)

func enforceManagedPathOwnership(decision reconcile.ManagedPathDecisionInput, physical control.Checks, states map[topology.SubjectID]durable.ManagedPathState) reconcile.ManagedPathDecisionInput {
	if decision.Reason.IsLockReadinessError() {
		return decision
	}

	// A move can consume more than one old installation (for example
	// when two consumers join at a shared destination).
	previous := decision.Previous
	recordedHere := previous != nil && previous.Scope() == decision.Scope && previous.Destination() == decision.Destination
	// Selection can block a request before reconciliation attaches a
	// predecessor. The record still accounts for its own registration.
	if previous == nil {
		state, found := states[decision.Subject]
		recordedHere = found && state.Scope() == decision.Scope && state.Destination() == decision.Destination
	}
	finding, _ := physical.Path(decision.Scope, decision.Destination, recordedHere)
	include := func(state durable.ManagedPathState) {
		old, _ := physical.Path(state.Scope(), state.Destination(), true)
		finding = finding.Stronger(old)
	}
	if previous != nil && !recordedHere {
		include(*previous)
	}
	for _, subject := range decision.MoveSources {
		if previous != nil && previous.Subject() == subject {
			continue
		}
		if state, ok := states[subject]; ok {
			include(state)
		} else {
			finding = finding.Stronger(control.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "moving an installation requires its recorded placement"})
		}
	}
	if finding.Reason == "" || finding.Reason == reconcile.ReasonOwnershipObservationMissing && (decision.Reason == reconcile.ReasonMissingLiveObservation || decision.Reason == reconcile.ReasonDestinationConflict) {
		return decision
	}
	return newManagedPathBlocked(decision, finding.Reason, finding.Detail)
}
