package projection

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func enforceManagedPathOwnership(decision managedPathDecision, settings setting.Control, states map[topology.SubjectID]durable.ManagedPathState) managedPathDecision {
	input := decision.input
	if aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		finding := settingFileBlock(settings, input, decision.Kind() != reconcile.ManagedPathNoOp)
		if finding.Overrides(decision.Reason()) {
			return newManagedPathBlocked(input, finding.Reason, finding.Detail)
		}
		return decision
	}
	if decision.Reason().IsLockReadinessError() {
		return decision
	}

	// A move can consume more than one old installation (for example
	// when two consumers join at a shared destination).
	previous := input.Previous
	recordedHere := previous != nil && previous.Scope() == input.Scope && previous.Destination() == input.Destination
	// Selection can block a request before reconciliation attaches a
	// predecessor. The record still accounts for its own registration.
	if previous == nil {
		state, found := states[input.Subject]
		recordedHere = found && state.Scope() == input.Scope && state.Destination() == input.Destination
	}
	finding, _ := settings.Physical.Path(input.Scope, input.Destination, recordedHere)
	include := func(state durable.ManagedPathState) {
		old, _ := settings.Physical.Path(state.Scope(), state.Destination(), true)
		finding = finding.Stronger(old)
	}
	if previous != nil && !recordedHere {
		include(*previous)
	}
	for _, subject := range input.MoveSources {
		if previous != nil && previous.Subject() == subject {
			continue
		}
		if state, ok := states[subject]; ok {
			include(state)
		} else {
			finding = finding.Stronger(control.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "moving an installation requires its recorded placement"})
		}
	}
	if finding.Reason == "" || finding.Reason == reconcile.ReasonOwnershipObservationMissing && (decision.Reason() == reconcile.ReasonMissingLiveObservation || decision.Reason() == reconcile.ReasonDestinationConflict) {
		return decision
	}
	return newManagedPathBlocked(input, finding.Reason, finding.Detail)
}

func settingFileBlock(settings setting.Control, input reconcile.ManagedPathDecisionInput, transition bool) setting.Finding {
	if !aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		return setting.Finding{}
	}
	check := func(subject topology.SubjectID, scope target.Scope, destination output.Destination, consumers []target.Target) setting.Finding {
		if len(consumers) != 1 {
			return setting.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "project configuration file requires one target"}
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], scope, destination)
		if err != nil {
			return setting.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: err.Error()}
		}
		return settings.Plan(subject, document, output.WholePathFootprint(), transition)
	}

	if previous := input.Previous; previous != nil {
		finding := check(previous.Subject(), previous.Scope(), previous.Destination(), previous.ConsumerTargets())
		if finding.Reason != "" || previous.Scope() == input.Scope && previous.Destination() == input.Destination &&
			(len(input.ConsumerTargets) == 0 || sameManagedPathConsumers(previous.ConsumerTargets(), input.ConsumerTargets)) {
			return finding
		}
	}
	return check(input.Subject, input.Scope, input.Destination, input.ConsumerTargets)
}
