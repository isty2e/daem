package projection

import (
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathInput contains locked desired facts, fresh evidence, and durable
// managed authority. It performs no observation or mutation.
type ManagedPathInput struct {
	Context                reconcile.OperationContext
	Locked                 lock.LockedSection
	Expectations           []ManagedPathExpectation
	Constraints            ManagedPathConstraints
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	SupplyObservations     []observe.ExactSupplyObservation
	States                 []durable.ManagedPathState
	Evidence               []observe.ManagedPathEvidence
	ManageUnmanagedMatches bool
	Owner                  stateauthority.Authority
	Ownership              []observe.OwnershipObservation
	// AbsentAgentConfigRetirements identifies prior dedicated-file subjects
	// whose declarations were removed or moved to another selected agent.
	AbsentAgentConfigRetirements map[topology.SubjectID]reconcile.ActionReason
	InstalledHookUses            reconcile.HookAssetUses
	RetainedHookUses             reconcile.HookAssetUses
}

// ManagedPathInventoryInput contains only the static lock, durable state, live
// occupancy, and ownership facts needed to classify output inventory. It does
// not claim source freshness and cannot opt into unmanaged adoption.
type ManagedPathInventoryInput struct {
	Locked            lock.LockedSection
	Expectations      []ManagedPathExpectation
	Constraints       ManagedPathConstraints
	SelectedTargets   reconcile.SelectedTargets
	States            []durable.ManagedPathState
	Evidence          []observe.ManagedPathEvidence
	Owner             stateauthority.Authority
	Ownership         []observe.OwnershipObservation
	InstalledHookUses reconcile.HookAssetUses
}

type managedPathDecisionPurpose uint8

const (
	managedPathExecutionPurpose managedPathDecisionPurpose = iota
	managedPathInventoryPurpose
)

func (purpose managedPathDecisionPurpose) listsRecordedAssetSeparately(subject topology.SubjectID, uses reconcile.HookAssetUses) bool {
	_, recorded := uses[subject]
	return purpose == managedPathInventoryPurpose && recorded
}

// BuildManagedPathDecisions reconciles every selected entity-backed path
// projection and every selected managed path state row.
func BuildManagedPathDecisions(input ManagedPathInput) ([]reconcile.ManagedPathDecision, error) {
	return buildManagedPathDecisions(input, managedPathExecutionPurpose, nil)
}

// BuildSelectedFileReplacementDecisions admits only copies belonging to the
// named declaration. Unselected destinations still participate in collision
// checks, but cannot contribute an effect to the returned plan.
func BuildSelectedFileReplacementDecisions(input ManagedPathInput, selection topologyprojection.FileReplacementSelection) ([]reconcile.ManagedPathDecision, error) {
	if err := selection.Validate(); err != nil {
		return nil, err
	}
	if input.ManageUnmanagedMatches {
		return nil, fmt.Errorf("file replacement cannot adopt unmanaged destinations")
	}
	return buildManagedPathDecisions(input, managedPathExecutionPurpose, &selection)
}

// BuildManagedPathInventoryDecisions classifies selected path occupancy and
// ownership from the persisted lock without asserting that its source is fresh.
// The result is suitable for read-only inventory projection, not execution.
func BuildManagedPathInventoryDecisions(
	input ManagedPathInventoryInput,
) ([]reconcile.ManagedPathDecision, error) {
	return buildManagedPathDecisions(ManagedPathInput{
		Locked:            input.Locked,
		Expectations:      input.Expectations,
		Constraints:       input.Constraints,
		SelectedTargets:   input.SelectedTargets,
		States:            input.States,
		Evidence:          input.Evidence,
		Owner:             input.Owner,
		Ownership:         input.Ownership,
		InstalledHookUses: input.InstalledHookUses,
	}, managedPathInventoryPurpose, nil)
}

func buildManagedPathDecisions(
	input ManagedPathInput,
	purpose managedPathDecisionPurpose,
	replace *topologyprojection.FileReplacementSelection,
) ([]reconcile.ManagedPathDecision, error) {
	requireFreshSupply := purpose == managedPathExecutionPurpose
	selection := managedPathSelection(input.SelectedTargets)
	states, err := managedPathStateIndex(input.States)
	if err != nil {
		return nil, err
	}
	evidence, err := managedPathEvidenceIndex(input.Evidence)
	if err != nil {
		return nil, err
	}
	lockEvidence := map[topology.SubjectID]observe.ExactSupplyObservation(nil)
	if requireFreshSupply {
		lockEvidence, err = managedPathSupplyObservationIndex(input.SupplyObservations)
		if err != nil {
			return nil, err
		}
	}
	ownershipEvidence, ownershipConflicts, err := ownershipObservations(input.Ownership)
	if err != nil {
		return nil, err
	}

	canonicalExpectations := append([]ManagedPathExpectation(nil), input.Expectations...)
	sort.Slice(canonicalExpectations, func(left int, right int) bool {
		return topology.CompareSubjectID(canonicalExpectations[left].subject(), canonicalExpectations[right].subject()) < 0
	})
	expectations, err := managedPathExpectationIndex(canonicalExpectations)
	if err != nil {
		return nil, err
	}
	var moves pathMoveSources
	if purpose == managedPathExecutionPurpose && replace == nil {
		active := indexActivePathUses(canonicalExpectations)
		var inspectionHolds map[topology.SubjectID]pathHold
		if input.Context == reconcile.ContextInspect {
			input.Constraints.holds = maps.Clone(input.Constraints.holds)
			if input.Constraints.holds == nil {
				input.Constraints.holds = make(map[topology.SubjectID]pathHold)
			}
			inspectionHolds = input.Constraints.holds
		}
		moves, err = active.selectedMoves(input.States, input.SelectedTargets, input.SelectedProjections, inspectionHolds)
		if err != nil {
			return nil, err
		}
	}
	relocationStates, relocatedStateSubjects, err := managedPathRelocationStates(
		canonicalExpectations,
		expectations,
		states,
		selection,
		purpose,
		input.InstalledHookUses,
		moves,
	)
	if err != nil {
		return nil, err
	}
	addressConflicts := managedPathAddressConflicts(canonicalExpectations, input.States)

	desiredSubjects := make(map[topology.SubjectID]struct{}, len(expectations))
	desiredAtRecordedHookPath := make(map[topology.SubjectID][]target.Target)
	decisions := make([]managedPathDecision, 0, len(expectations)+input.Locked.Len()+len(states))
	for _, expectation := range canonicalExpectations {
		if replace != nil && expectation.contract.EntityID() != replace.Declaration() {
			continue
		}
		facts := expectation.decisionInput()
		facts.MoveSources = moves[facts.Subject]
		if !input.SelectedProjections.Includes(facts.Subject) {
			continue
		}
		canonicalConsumers := append([]target.Target(nil), facts.ConsumerTargets...)
		state, hasState := states[facts.Subject]
		inventoryHookAsset := purpose.listsRecordedAssetSeparately(facts.Subject, input.InstalledHookUses)
		if inventoryHookAsset {
			// Combine the two sets only if they describe the same placement.
			if hasState && state.Scope() == facts.Scope && state.Destination() == facts.Destination {
				if contract, locked := input.Locked.Subject(facts.Subject); locked && expectation.matches(contract) {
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
		if hold, held := input.Constraints.holds[facts.Subject]; held {
			decisions = append(decisions, hold.block(facts))
			continue
		}
		if _, conflict := addressConflicts[managedPathAddressKey{scope: facts.Scope, destination: facts.Destination}]; conflict {
			decisions = append(decisions, newManagedPathBlocked(
				facts,
				reconcile.ReasonDestinationConflict,
				"managed destination is owned by another projection subject",
			))
			continue
		}
		if !hasState {
			state, hasState = relocationStates[facts.Subject]
			if hasState && !input.SelectedProjections.Includes(state.Subject()) {
				decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonOwnershipStateConflict,
					"moving this output also requires its recorded placement"))
				continue
			}
		}
		consumers := selectedConsumers
		retained, hookAsset := input.RetainedHookUses.Consumers(state.Subject())
		moving := hasState && (state.Scope() != facts.Scope || state.Destination() != facts.Destination)
		if hasState && !hookAsset {
			consumers = mergeManagedPathConsumers(consumers, unselectedManagedPathConsumers(state.ConsumerTargets(), selection))
		} else if hookAsset && !moving {
			consumers = retained
			if len(consumers) == 0 {
				// Keep the record for a still-declared path without admitting
				// any consumer solely from the desired projection.
				consumers = state.ConsumerTargets()
			}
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
		contract, locked := input.Locked.Subject(facts.Subject)
		if !locked {
			decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonMissingLock, "expected managed path projection is absent from lock"))
			continue
		}
		if !expectation.matches(contract) {
			decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonStaleLock, "locked managed path projection does not match manifest placement"))
			continue
		}
		supply, ok := input.Locked.ExactSupplySubject(contract.EntityID())
		if !ok {
			return nil, fmt.Errorf("managed path subject %q has no correlated exact Supply", contract.SubjectID())
		}
		exact, ok := supply.ExactSupply()
		if !ok {
			return nil, fmt.Errorf("managed path subject %q exact Supply identity is missing", contract.SubjectID())
		}
		facts.DesiredHash = exact.ContentHash()
		if facts.ContentKind == realization.PathProjectionFile {
			fileUse, hasFileUse := supply.ExactFileUse()
			if !hasFileUse || fileUse.Scope() != facts.Scope {
				return nil, fmt.Errorf("managed file subject %q exact file use is missing or has the wrong scope", contract.SubjectID())
			}
			materialized, hasMaterialized := supply.MaterializedFileIdentity()
			if !hasMaterialized {
				return nil, fmt.Errorf("managed file subject %q materialized identity is missing", contract.SubjectID())
			}
			facts.DesiredHash = materialized.ContentHash()
			facts.DesiredFileMode = managedFileDesiredMode(
				facts.PermissionPolicy,
				facts.DesiredFileMode,
				fileUse.Executable(),
			)
		}
		if hasState {
			copy := state
			facts.Previous = &copy
		}
		lockedHash := facts.DesiredHash
		if requireFreshSupply {
			lockObservation, hold := input.checkPathSupply(supply, lockEvidence)
			if hold.reason != "" {
				decisions = append(decisions, hold.block(facts))
				continue
			}
			if hash := lockObservation.InstalledHash(); hash != "" {
				facts.DesiredHash = hash
			}
			facts.DesiredMembers = lockObservation.TreeMembers()
		}
		current, observed := evidence[managedPathEvidenceKey{subject: facts.Subject, destination: facts.Destination}]
		if !observed {
			decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required"))
			continue
		}
		if !requireFreshSupply && hasState && state.ContentHash().IsInstalled() {
			// Inventory describes occupancy against recorded ownership, without reopening Supply.
			facts.DesiredHash = state.ContentHash()
		}
		facts.LiveHash = current.ContentHash()
		if facts.DesiredHash.IsInstalled() {
			facts.LiveHash = current.InstalledHash()
		} else if current.Matches(facts.DesiredHash) {
			facts.LiveHash = facts.DesiredHash
		}
		if requireFreshSupply {
			current = current.WithVerifiedSource(lockedHash, facts.DesiredHash)
		}
		if facts.ContentKind == realization.PathProjectionFile {
			facts.LiveFileMode = current.FileMode()
		}
		var decision managedPathDecision
		if hasState {
			decision = reconcileManagedPathDesired(facts, current, state, evidence)
		} else {
			peers := input.Constraints.excludedPeers(facts)
			if input.SelectedProjections.Adopts(facts.Subject) {
				peers = nil
			}
			decision = reconcileUnmanagedPath(facts, current, input.ManageUnmanagedMatches, peers)
		}
		if decision.Kind() == reconcile.ManagedPathReplace && moving && len(retained) != 0 {
			targets := make([]string, 0, len(retained))
			for _, consumer := range retained {
				targets = append(targets, string(consumer))
			}
			decision = newManagedPathBlocked(facts, reconcile.ReasonHookAssetInUse,
				"installed hooks on "+strings.Join(targets, ", ")+" still use the previous file")
		}
		if replace != nil {
			switch {
			case !hasState || state.Subject() != facts.Subject || state.Scope() != facts.Scope || state.Destination() != facts.Destination:
				decision = newManagedPathBlocked(facts, reconcile.ReasonOwnershipStateConflict, "replacement requires an owned file at the same recorded placement")
			case facts.ContentKind != realization.PathProjectionFile || state.ContentKind() != facts.ContentKind || facts.PlacementMode != realization.PathProjectionCopy:
				decision = newManagedPathBlocked(facts, reconcile.ReasonWrongOutputKind, "selected placement does not admit whole-file replacement")
			case decision.IsBlocked() && decision.Reason() == reconcile.ReasonDriftedOutput && current.Exists() && current.WrongKind() == "" && facts.LiveHash != "":
				decision = newManagedPathReplace(facts, reconcile.ReasonContentChanged, "replace the observed contents of this managed file")
			}
		}
		decision = enforceManagedPathOwnership(
			decision,
			hasState,
			input.Owner,
			ownershipEvidence,
			ownershipConflicts,
		)
		decisions = append(decisions, decision)
	}

	for _, contract := range input.Locked.Subjects() {
		if !input.SelectedProjections.Includes(contract.SubjectID()) {
			continue
		}
		if replace != nil && contract.EntityID() != replace.Declaration() {
			continue
		}
		realization, realized := contract.Realization()
		if !realized {
			continue
		}
		projection, managedPath := realization.ManagedPathProjection()
		if !managedPath {
			continue
		}
		if _, expected := expectations[contract.SubjectID()]; expected {
			continue
		}
		selectedConsumers := selectedManagedPathConsumers(projection.ConsumerTargets(), selection)
		if len(selectedConsumers) == 0 {
			continue
		}
		desiredSubjects[contract.SubjectID()] = struct{}{}
		consumers := selectedConsumers
		if purpose == managedPathInventoryPurpose {
			consumers = projection.ConsumerTargets()
		}
		facts := reconcile.ManagedPathDecisionInput{
			Subject: contract.SubjectID(), ConsumerTargets: consumers,
			Scope: projection.Scope(), Destination: projection.Destination(),
			ContentKind: projection.ContentKind(), PlacementMode: projection.PlacementMode(),
			PermissionPolicy: projection.PermissionPolicy(), DesiredFileMode: managedPathProjectionExactMode(projection),
		}
		decisions = append(decisions, newManagedPathBlocked(facts, reconcile.ReasonUnexpectedLockSubject, "locked managed path projection is not declared by the manifest"))
	}

	for subject, state := range states {
		if !input.SelectedProjections.Includes(subject) {
			continue
		}
		if replace != nil {
			id, ok := topologyprojection.EntityID(subject)
			if !ok || id != replace.Declaration() {
				continue
			}
		}
		if _, relocating := relocatedStateSubjects[subject]; relocating {
			continue
		}
		inventoryHookAsset := purpose.listsRecordedAssetSeparately(subject, input.InstalledHookUses)
		if _, desired := desiredSubjects[subject]; desired && !inventoryHookAsset {
			continue
		}

		recordedConsumers := input.InstalledHookUses.ObservationTargets(state)
		if desired := desiredAtRecordedHookPath[subject]; len(desired) != 0 {
			recordedConsumers = mergeManagedPathConsumers(recordedConsumers, desired)
		}
		selectedConsumers := selectedManagedPathConsumers(recordedConsumers, selection)
		hold, held := input.Constraints.holds[subject]
		if len(selectedConsumers) == 0 && !(held && hold.detail != "") {
			continue
		}
		current, observed := evidence[managedPathEvidenceKey{subject: subject, destination: state.Destination()}]
		if inventoryHookAsset {
			address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
			reason, detail := managedPathPlacementOwnershipBlock(address, subject, true, input.Owner, ownershipEvidence, ownershipConflicts)
			if reason != "" {
				facts := reconcile.ManagedPathDecisionInput{
					Subject: subject, Scope: state.Scope(), Destination: state.Destination(),
					ConsumerTargets: recordedConsumers, ContentKind: state.ContentKind(),
					PermissionPolicy: state.PermissionPolicy(), Previous: &state,
					LiveHash: current.ContentHash(), LiveFileMode: current.FileMode(),
				}
				if current.MatchesBaseline(state.ContentHash()) {
					facts.LiveHash = state.ContentHash()
				}
				decisions = append(decisions, newManagedPathBlocked(facts, reason, detail))
			}
			continue
		}

		if replace != nil {
			return nil, fmt.Errorf("selected replacement cannot retire or move the recorded placement %q", state.Destination())
		}
		remaining, hookAsset := input.RetainedHookUses.Consumers(subject)
		if !hookAsset {
			remaining = unselectedManagedPathConsumers(state.ConsumerTargets(), selection)
		}

		sameConsumers := sameManagedPathConsumers(remaining, state.ConsumerTargets())
		if hookAsset && len(remaining) != 0 && (sameConsumers || !current.MatchesBaseline(state.ContentHash())) {
			installed, _ := input.InstalledHookUses.Consumers(subject)
			inspectSelectedUse := input.Context == reconcile.ContextInspect &&
				len(selectedManagedPathConsumers(installed, selection)) != 0
			if !inspectSelectedUse {
				continue
			}
		}
		consumers := remaining
		if purpose == managedPathInventoryPurpose {
			consumers = state.ConsumerTargets()
		}
		facts := reconcile.ManagedPathDecisionInput{
			Subject:          subject,
			ConsumerTargets:  consumers,
			Scope:            state.Scope(),
			Destination:      state.Destination(),
			DesiredHash:      state.ContentHash(),
			DesiredMembers:   state.TreeMembers(),
			ContentKind:      state.ContentKind(),
			PermissionPolicy: state.PermissionPolicy(),
			DesiredFileMode:  state.FileMode(),
			Previous:         &state,
		}

		// A failed ownership change cannot authorize retirement of the old file.
		if input.Context == reconcile.ContextInspect && aggregate.IsAgentConfigDocumentSubject(subject) {
			id, _ := topologyprojection.EntityID(subject)
			source, present := input.Locked.ExactSupplySubject(id)
			if placement, native := source.AgentConfigPlacement(); present && native && input.SelectedTargets.Contains(placement.Target()) {
				if _, hold := input.checkPathSupply(source, lockEvidence); hold.reason != "" {
					decisions = append(decisions, hold.block(facts))
					continue
				}
			}
		}

		address := managedPathAddressKey{scope: facts.Scope, destination: facts.Destination}
		if _, conflict := addressConflicts[address]; conflict {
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
		facts.LiveHash = current.ContentHash()
		if current.MatchesBaseline(state.ContentHash()) {
			facts.LiveHash = state.ContentHash()
			facts.PreviousObservation = current
			if realization.IsInstalledContentSubject(subject) && current.InstalledHash() != "" {
				facts.LiveHash = current.InstalledHash()
				if !state.ContentHash().IsInstalled() {
					facts.DesiredHash = current.InstalledBaseline(state.ContentHash())
					facts.DesiredMembers = current.VerifiedMembers(state.ContentHash())
				}
			}
		}
		if facts.ContentKind == realization.PathProjectionFile {
			facts.LiveFileMode = current.FileMode()
		}
		retirementReason, retiring := input.AbsentAgentConfigRetirements[subject]
		if !aggregate.IsAgentConfigDocumentSubject(subject) {
			retirementReason, retiring = reconcile.ReasonRemovedFromManifest, true
		}
		var decision managedPathDecision
		if purpose == managedPathInventoryPurpose && len(input.Constraints.excluded[subject]) != 0 {
			peers := exclusionsAt(state, input.Constraints.excluded[subject])
			held = len(peers.targets(state)) != 0
			hold = pathHold{detail: "management is recorded; inspect the exclusion with daem status"}
		}
		switch {
		case current.WrongKind() != "":
			decision = newManagedPathBlocked(facts, reconcile.ReasonWrongOutputKind, "unexpected "+current.WrongKind()+" at destination; contents not inspected")
		case !current.Exists() && len(remaining) == 0 && retiring:
			facts.ConsumerTargets = nil
			facts.DesiredHash, facts.DesiredFileMode = "", 0
			facts.DesiredMembers = artifact.TreeMembers{}
			decision = newManagedPathDecision(facts, reconcile.ManagedPathRetireAbsent, retirementReason, "")
		case !current.Exists():
			decision = newManagedPathBlocked(facts, reconcile.ReasonMissingOutput, "managed output is missing")
		case held:
			decision = hold.block(facts)
		case !current.MatchesBaseline(state.ContentHash()):
			decision = newManagedPathBlocked(facts, reconcile.ReasonDriftedOutput, baselineMismatch(state))
		case len(remaining) != 0 && hookAsset && sameConsumers:
			decision = newManagedPathNoOp(facts, reconcile.ReasonAlreadyCurrent)
		case len(remaining) != 0:
			decision = newManagedPathRecord(facts, reconcile.ReasonStateStale, "selected consumer removed from shared ownership")
		case state.RetainsInstallation():
			facts.ConsumerTargets = nil
			decision = newManagedPathDecision(facts, reconcile.ManagedPathHandoff, reconcile.ReasonRemovedFromManifest, "leave installed script for released hooks")
		default:
			decision = newManagedPathRemove(facts, reconcile.ReasonRemovedFromManifest)
		}
		decision = enforceManagedPathOwnership(
			decision,
			true,
			input.Owner,
			ownershipEvidence,
			ownershipConflicts,
		)
		decisions = append(decisions, decision)
	}

	if purpose == managedPathExecutionPurpose {
		for i := range decisions {
			facts := &decisions[i].input
			id, ok := topologyprojection.EntityID(facts.Subject)
			if !ok || !realization.HasDirectPathUses(id) {
				continue
			}
			var requested, recorded []target.Target
			if expectation, ok := expectations[facts.Subject]; ok {
				request := expectation.decisionInput()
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
					old := exclusionsAt(before, input.Constraints.excluded[before.Subject()])
					facts.Previous = &before
					facts.PreviousUses = old.participation(nil, before.ConsumerTargets(), input.SelectedTargets)
				}
			}
			excluded := classifyExclusions(facts.Subject, facts.Scope, facts.Destination, recorded, input.Constraints.excluded[facts.Subject])
			facts.Uses = excluded.participation(requested, recorded, input.SelectedTargets)
		}
	}

	sort.Slice(decisions, func(left int, right int) bool {
		return compareManagedPathDecisions(decisions[left], decisions[right]) < 0
	})
	if replace != nil && len(decisions) == 0 {
		return nil, fmt.Errorf("no declared file placement for %s on the selected targets", replace.Declaration())
	}
	return canonicalManagedPathDecisions(decisions)
}

func baselineMismatch(state durable.ManagedPathState) string {
	if state.ContentKind() == realization.PathProjectionDirectory && !state.ContentHash().IsInstalled() {
		return fmt.Sprintf("cannot verify the previous skill tree against legacy baseline %s; run daem migrate metadata --baseline-tree <original-directory> --dry-run", state.ContentHash())
	}
	if state.ContentKind() == realization.PathProjectionDirectory && !state.TreeMembers().Known() {
		return "cannot verify the previous skill contents from the recorded digest; run daem migrate metadata --baseline-tree <original-directory> --dry-run"
	}
	return "managed output content differs from statefile baseline"
}
