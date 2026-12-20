package projection

import (
	"fmt"
	"maps"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func (p pathInput) ordinaryDecisions(inspect bool, physical control.Checks, installed reconcile.HookAssetUses, scripts reconcile.ScriptPhase, excludedScripts map[topology.SubjectID]bool) ([]reconcile.ManagedPathDecisionInput, error) {
	purpose, replace := p.purpose, p.replace
	requireFreshSupply := purpose == managedPathExecutionPurpose
	scripts.Targets, scripts.Selection = p.targets, p.selected
	selection := managedPathSelection(p.targets)
	states, err := managedPathStateIndex(p.states)
	if err != nil {
		return nil, err
	}
	expectations := make(map[topology.SubjectID]reconcile.ManagedPathDecisionInput, len(p.requested))
	for _, facts := range p.requested {
		expectations[facts.Subject] = facts
	}
	var moves pathMoveSources
	if purpose == managedPathExecutionPurpose && replace == nil {
		active := indexActivePathUses(p.requested)
		var inspectionHolds map[topology.SubjectID]pathHold
		if inspect {
			p.constraints.holds = maps.Clone(p.constraints.holds)
			if p.constraints.holds == nil {
				p.constraints.holds = make(map[topology.SubjectID]pathHold)
			}
			inspectionHolds = p.constraints.holds
		}
		moves, err = active.selectedMoves(p.states, p.targets, p.selected, inspectionHolds)
		if err != nil {
			return nil, err
		}
	}
	relocationStates, relocatedStateSubjects, err := managedPathRelocationStates(
		p.requested,
		p.proofs,
		states,
		selection,
		purpose,
		installed,
		moves,
	)
	if err != nil {
		return nil, err
	}
	desiredSubjects := make(map[topology.SubjectID]struct{}, len(expectations))
	desiredAtRecordedHookPath := make(map[topology.SubjectID][]target.Target)
	decisions := make([]reconcile.ManagedPathDecisionInput, 0, len(expectations)+len(p.unexpected)+len(states))
	for _, facts := range p.requested {
		if !p.includes(facts.Subject) {
			continue
		}
		facts.MoveSources = moves[facts.Subject]
		proof := p.proofs[facts.Subject]
		canonicalConsumers := append([]target.Target(nil), facts.ConsumerTargets...)
		state, hasState := states[facts.Subject]
		inventoryHookAsset := purpose.listsRecordedAssetSeparately(facts.Subject, installed)
		if inventoryHookAsset {
			// Combine the two sets only if they describe the same placement.
			if hasState && state.Scope() == facts.Scope && state.Destination() == facts.Destination {
				if proof.membership.Reason == "" {
					desiredAtRecordedHookPath[facts.Subject] = canonicalConsumers
				}
				continue
			}
			state, hasState = durable.ManagedPathState{}, false
		}

		selectedConsumers := selectedManagedPathConsumers(facts.ConsumerTargets, selection)
		if len(selectedConsumers) == 0 {
			continue
		}
		desiredSubjects[facts.Subject] = struct{}{}
		if !inventoryHookAsset {
			facts.ConsumerTargets = selectedConsumers
		}
		if hold, held := p.constraints.holds[facts.Subject]; held {
			decisions = append(decisions, hold.block(facts))
			continue
		}
		if p.conflicting(facts) {
			decisions = append(decisions, newManagedPathBlocked(
				facts,
				reconcile.ReasonDestinationConflict,
				"managed destination is owned by another projection subject",
			))
			continue
		}
		if !hasState {
			state, hasState = relocationStates[facts.Subject]
			if hasState && !p.selected.Includes(state.Subject()) {
				decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonOwnershipStateConflict,
					"moving this output also requires its recorded placement"))
				continue
			}
		}
		consumers := selectedConsumers
		hookAsset := realization.IsHookAssetSubject(facts.Subject)
		if hasState && !hookAsset {
			consumers = mergeManagedPathConsumers(consumers, unselectedManagedPathConsumers(state.ConsumerTargets(), selection))
		}
		if hookAsset {
			consumers = scripts.Requests(facts.Subject, selectedConsumers)
		}
		if purpose == managedPathInventoryPurpose {
			consumers = canonicalConsumers
			if hasState {
				consumers = mergeManagedPathConsumers(consumers, state.ConsumerTargets())
			}
		}
		if replace != nil {
			consumers = mergeManagedPathConsumers(consumers, canonicalConsumers)
		}
		facts.ConsumerTargets = consumers
		if proof.membership.Reason != "" {
			decisions = append(decisions, newManagedPathBlocked(facts, proof.membership.Reason, proof.membership.Detail))
			continue
		}
		if hasState {
			facts.Previous = &state
		}
		if proof.source.Reason != "" {
			decisions = append(decisions, newManagedPathBlocked(facts, proof.source.Reason, proof.source.Detail))
			continue
		}
		request := p.copyAt(facts, proof)
		request.RetireAbsentPrevious = hookAsset
		if hasState && !hookAsset && !sameManagedPathConsumers(state.ConsumerTargets(), facts.ConsumerTargets) {
			request.Membership = installation.RecordMembership
			if id, ok := topologyprojection.EntityID(facts.Subject); ok && realization.HasDirectPathUses(id) {
				request.Membership = installation.VerifyBaseline
			}
		}
		decision := request.Assess()
		if hookAsset && requireFreshSupply && decision.Kind != reconcile.ManagedPathBlocked {
			script, exit := scripts.Supply(facts.Subject, facts.Destination, facts.Previous, canonicalConsumers, consumers, decision.Kind)
			decision.Script = &script
			switch {
			case exit.Blocked != "":
				decision = newManagedPathBlocked(decision, reconcile.ReasonHookAssetInUse, exit.Blocked)
			case hasState && decision.Kind == reconcile.ManagedPathNoOp && script.ChangesEvidence(state):
				decision = installation.Decide(decision, reconcile.ManagedPathRecord, reconcile.ReasonStateStale, "settle script requests without changing the file")
			}
		}
		decisions = append(decisions, decision)
	}

	for _, facts := range p.unexpected {
		selectedConsumers := selectedManagedPathConsumers(facts.ConsumerTargets, selection)
		if len(selectedConsumers) == 0 {
			continue
		}
		desiredSubjects[facts.Subject] = struct{}{}
		if purpose != managedPathInventoryPurpose {
			facts.ConsumerTargets = selectedConsumers
		}
		decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonUnexpectedLockSubject, "locked managed path projection is not declared by the manifest"))
	}

	for subject, state := range states {
		if !p.includes(subject) {
			continue
		}
		if _, relocating := relocatedStateSubjects[subject]; relocating {
			continue
		}
		inventoryHookAsset := purpose.listsRecordedAssetSeparately(subject, installed)
		if _, desired := desiredSubjects[subject]; desired && !inventoryHookAsset {
			continue
		}

		recordedConsumers := installed.ObservationTargets(state)
		if desired := desiredAtRecordedHookPath[subject]; len(desired) != 0 {
			recordedConsumers = mergeManagedPathConsumers(recordedConsumers, desired)
		}
		selectedConsumers := selectedManagedPathConsumers(recordedConsumers, selection)
		hold, held := p.constraints.holds[subject]
		if len(selectedConsumers) == 0 && !(held && hold.detail != "") && !(state.IsHookAsset() && p.targets.WholeScope()) {
			continue
		}
		current, observed := p.evidence[managedPathEvidenceKey{subject: subject, destination: state.Destination()}]
		if inventoryHookAsset {
			if finding, _ := physical.Path(state.Scope(), state.Destination(), true); finding.Reason != "" {
				facts := reconcile.ManagedPathDecisionInput{
					Subject: subject, Scope: state.Scope(), Destination: state.Destination(),
					ConsumerTargets: recordedConsumers, ContentKind: state.ContentKind(),
					PermissionPolicy: state.PermissionPolicy(), Previous: &state,
					LiveHash: current.ContentHash(), LiveFileMode: current.FileMode(),
				}
				if current.MatchesBaseline(state.ContentHash()) {
					facts.LiveHash = state.ContentHash()
				}
				decisions = append(decisions, newManagedPathBlocked(facts, finding.Reason, finding.Detail))
			}
			continue
		}

		if replace != nil {
			return nil, fmt.Errorf("selected replacement cannot retire or move the recorded placement %q", state.Destination())
		}
		remaining := unselectedManagedPathConsumers(state.ConsumerTargets(), selection)
		var script *reconcile.ScriptDecision
		var exit reconcile.ScriptExit
		if state.IsHookAsset() {
			if excludedScripts[subject] || p.selected.Restricted() {
				continue
			}
			var active []target.Target
			if request, exists := expectations[subject]; exists {
				if request.Destination == state.Destination() {
					active = request.ConsumerTargets
				}
			}
			disposition, outcome := scripts.Cleanup(state, active)
			script, exit = &disposition, outcome
			remaining = nil
			if !exit.Retire && exit.Blocked == "" && len(script.Withdrawn) == 0 && !inspect {
				continue
			}
		}
		consumers := remaining
		if purpose == managedPathInventoryPurpose {
			consumers = state.ConsumerTargets()
		}
		facts := installation.RecordedSite(state, current, consumers)
		facts.Script = script
		if p.conflicting(facts) {
			decisions = append(decisions, newManagedPathBlocked(
				facts,
				reconcile.ReasonDestinationConflict,
				"managed destination is claimed by another projection subject",
			))
			continue
		}
		if held && hold.detail != "" {
			decisions = append(decisions, hold.block(facts))
			continue
		}
		if !observed {
			decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required for managed removal"))
			continue
		}
		var decision reconcile.ManagedPathDecisionInput
		if purpose == managedPathInventoryPurpose && len(p.constraints.excluded[subject]) != 0 {
			peers := exclusionsAt(state, p.constraints.excluded[subject])
			held = len(peers.targets(state)) != 0
			hold = pathHold{detail: "management is recorded; inspect the exclusion with daem status"}
		}
		switch {
		case exit.Blocked != "":
			decision = newManagedPathBlocked(facts, reconcile.ReasonHookAssetInUse, exit.Blocked)
		case script != nil && !exit.Retire && len(script.Withdrawn) != 0:
			script.WithdrawalOnly = true
			facts.DesiredHash = state.ContentHash()
			detail := "withdraw target coverage; leave the script unchanged"
			switch {
			case current.WrongKind() != "":
				detail = "withdraw target coverage; expected a script, found a " + current.WrongKind()
			case !current.Exists():
				detail = "withdraw target coverage; the script is missing"
			case !current.MatchesBaseline(state.ContentHash()):
				detail = "withdraw target coverage; script content differs from the recorded baseline"
			}
			decision = installation.Decide(facts, reconcile.ManagedPathRecord, reconcile.ReasonStateStale, detail)
		default:
			request := installation.Withdrawal{Facts: facts, Current: current, Disposition: installation.Remove}
			if len(remaining) == 0 && (script == nil || exit.Retire) {
				request.RetireAbsent = reconcile.ReasonRemovedFromManifest
			}
			if held {
				request.Hold = hold.finding()
			}
			switch {
			case script != nil && exit.Retire && state.RetainsInstallation():
				request.Disposition = installation.Handoff
			case script != nil && !exit.Retire:
				request.Disposition = installation.Keep
			case len(remaining) != 0:
				request.Disposition = installation.UpdateMembership
			}
			decision = request.Assess()
		}
		decisions = append(decisions, decision)
	}

	if purpose == managedPathExecutionPurpose {
		for i := range decisions {
			facts := &decisions[i]
			id, ok := topologyprojection.EntityID(facts.Subject)
			if !ok || !realization.HasDirectPathUses(id) {
				continue
			}
			var requested, recorded []target.Target
			if request, ok := expectations[facts.Subject]; ok {
				if request.Scope == facts.Scope && request.Destination == facts.Destination {
					requested = request.ConsumerTargets
				}
			}
			before, installed := states[facts.Subject]
			if !installed {
				before, installed = relocationStates[facts.Subject]
			}
			if installed {
				if before.Subject() == facts.Subject && before.Scope() == facts.Scope && before.Destination() == facts.Destination {
					recorded = before.ConsumerTargets()
				} else {
					old := exclusionsAt(before, p.constraints.excluded[before.Subject()])
					facts.Previous = &before
					facts.PreviousUses = old.participation(nil, before.ConsumerTargets(), p.targets)
				}
			}
			excluded := classifyExclusions(facts.Subject, facts.Scope, facts.Destination, recorded, p.constraints.excluded[facts.Subject])
			facts.Uses = excluded.participation(requested, recorded, p.targets)
		}
	}

	for i, decision := range decisions {
		decisions[i] = enforceManagedPathOwnership(decision, physical, states)
	}
	return decisions, nil
}
