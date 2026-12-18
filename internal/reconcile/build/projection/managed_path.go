package projection

import (
	"fmt"
	"maps"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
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
	Settings               setting.Control
	WholeAdoptions         []NativeWholeAdoptionPlan
	// AbsentAgentConfigRetirements identifies prior dedicated-file subjects
	// whose declarations were removed or moved to another selected agent.
	AbsentAgentConfigRetirements map[topology.SubjectID]reconcile.ActionReason
	InstalledHookUses            reconcile.HookAssetUses
	Scripts                      reconcile.ScriptPhase
	ExcludedScripts              map[topology.SubjectID]bool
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
	Settings          setting.Control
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
		Settings:          input.Settings,
		InstalledHookUses: input.InstalledHookUses,
	}, managedPathInventoryPurpose, nil)
}

func buildManagedPathDecisions(
	input ManagedPathInput,
	purpose managedPathDecisionPurpose,
	replace *topologyprojection.FileReplacementSelection,
) ([]reconcile.ManagedPathDecision, error) {
	requireFreshSupply := purpose == managedPathExecutionPurpose
	input.Scripts.Targets = input.SelectedTargets
	input.Scripts.Selection = input.SelectedProjections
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
	checks, err := newOwnershipChecks(input.Owner, input.Ownership, input.Settings)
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
	adoptions := make(map[topology.SubjectID]reconcile.ManagedPathDecision, len(input.WholeAdoptions))
	for _, plan := range input.WholeAdoptions {
		if err := plan.Validate(); err != nil {
			return nil, err
		}
		decision := plan.Decision()
		subject := decision.Subject()
		expected, present := expectations[subject]
		if !present || expected.decisionInput().Destination != decision.Destination() || expected.decisionInput().Scope != decision.Scope() {
			return nil, fmt.Errorf("whole adoption does not match a requested file")
		}
		if _, duplicate := adoptions[subject]; duplicate {
			return nil, fmt.Errorf("duplicate whole adoption")
		}
		adoptions[subject] = decision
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
		hookAsset := realization.IsHookAssetSubject(facts.Subject)
		if hasState && !hookAsset {
			consumers = mergeManagedPathConsumers(consumers, unselectedManagedPathConsumers(state.ConsumerTargets(), selection))
		}
		if hookAsset {
			consumers = input.Scripts.Requests(facts.Subject, selectedConsumers)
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
		if purpose == managedPathInventoryPurpose && aggregate.IsAgentConfigDocumentSubject(facts.Subject) && len(selectedConsumers) == 1 && !hasState {
			document, err := aggregate.NewDocumentAddress(selectedConsumers[0], facts.Scope, facts.Destination)
			if err != nil {
				return nil, err
			}
			finding := checks.control.Inspect(facts.Subject, document, output.WholePathFootprint())
			if finding.Covered || finding.Reason != "" {
				if finding.Reason != "" {
					decisions = append(decisions, newManagedPathBlocked(facts, finding.Reason, finding.Detail))
				}
				continue
			}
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
			decisions = append(decisions, enforceManagedPathOwnership(newManagedPathBlocked(facts, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required"), hasState, checks))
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
		if adoption, converting := adoptions[facts.Subject]; converting {
			if hasState || adoption.DesiredHash() != facts.DesiredHash || adoption.LiveHash() != current.ContentHash() {
				return nil, fmt.Errorf("whole adoption disagrees with observed file or source")
			}
			decision = newManagedPathDecision(facts, adoption.Kind(), adoption.Reason(), adoption.Detail())
		} else if hasState {
			decision = reconcileManagedPathDesired(facts, current, state, evidence)
		} else {
			peers := input.Constraints.excludedPeers(facts)
			if input.SelectedProjections.Adopts(facts.Subject) {
				peers = nil
			}
			decision = reconcileUnmanagedPath(facts, current, input.ManageUnmanagedMatches, peers)
		}
		if hookAsset && requireFreshSupply && !decision.IsBlocked() {
			script, exit := input.Scripts.Supply(facts.Subject, facts.Destination, facts.Previous, canonicalConsumers, consumers, decision.Kind())
			decision.input.Script = &script
			switch {
			case exit.Blocked != "":
				decision = newManagedPathBlocked(decision.input, reconcile.ReasonHookAssetInUse, exit.Blocked)
			case hasState && decision.Kind() == reconcile.ManagedPathNoOp && script.ChangesEvidence(state):
				decision = newManagedPathRecord(decision.input, reconcile.ReasonStateStale, "settle script requests without changing the file")
			}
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
			checks,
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
		if len(selectedConsumers) == 0 && !(held && hold.detail != "") && !(state.IsHookAsset() && input.SelectedTargets.WholeScope()) {
			continue
		}
		current, observed := evidence[managedPathEvidenceKey{subject: subject, destination: state.Destination()}]
		if inventoryHookAsset {
			address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
			reason, detail := managedPathPlacementOwnershipBlock(address, subject, true, checks.owner, checks.global, checks.conflicts)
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
		remaining := unselectedManagedPathConsumers(state.ConsumerTargets(), selection)
		var script *reconcile.ScriptDecision
		var exit reconcile.ScriptExit
		if state.IsHookAsset() {
			if input.ExcludedScripts[subject] || input.SelectedProjections.Restricted() {
				continue
			}
			var active []target.Target
			if e, exists := expectations[subject]; exists {
				request := e.decisionInput()
				if request.Destination == state.Destination() {
					active = request.ConsumerTargets
				}
			}
			disposition, outcome := input.Scripts.Cleanup(state, active)
			script, exit = &disposition, outcome
			remaining = nil
			if !exit.Retire && exit.Blocked == "" && len(script.Withdrawn) == 0 && input.Context != reconcile.ContextInspect {
				continue
			}
		}
		consumers := remaining
		if purpose == managedPathInventoryPurpose {
			consumers = state.ConsumerTargets()
		}
		facts := reconcile.ManagedPathDecisionInput{
			Subject: subject, Script: script,
			ConsumerTargets: consumers, Scope: state.Scope(),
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
					decisions = append(decisions, enforceManagedPathOwnership(hold.block(facts), true, checks))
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
			decisions = append(decisions, enforceManagedPathOwnership(newManagedPathBlocked(facts, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required for managed removal"), true, checks))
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
			decision = newManagedPathRecord(facts, reconcile.ReasonStateStale, detail)
		case current.WrongKind() != "":
			decision = newManagedPathBlocked(facts, reconcile.ReasonWrongOutputKind, "unexpected "+current.WrongKind()+" at destination; contents not inspected")
		case !current.Exists() && len(remaining) == 0 && retiring && (script == nil || exit.Retire):
			facts.ConsumerTargets = nil
			facts.DesiredHash, facts.DesiredFileMode = "", 0
			facts.DesiredMembers = artifact.TreeMembers{}
			decision = newManagedPathDecision(facts, reconcile.ManagedPathRetireAbsent, retirementReason, "")
		case !current.Exists():
			decision = newManagedPathBlocked(facts, reconcile.ReasonMissingOutput, "managed output is missing")
		case held:
			decision = hold.block(facts)
		case script != nil && exit.Retire && state.RetainsInstallation():
			facts.PreviousObservation = current
			if current.InstalledHash() != "" {
				facts.LiveHash = current.InstalledHash()
			}
			decision = newManagedPathDecision(facts, reconcile.ManagedPathHandoff, reconcile.ReasonRemovedFromManifest, "leave installed script for released hooks")
		case !current.MatchesBaseline(state.ContentHash()):
			decision = newManagedPathBlocked(facts, reconcile.ReasonDriftedOutput, baselineMismatch(state))
		case script != nil && !exit.Retire:
			decision = newManagedPathNoOp(facts, reconcile.ReasonAlreadyCurrent)
		case len(remaining) != 0:
			decision = newManagedPathRecord(facts, reconcile.ReasonStateStale, "selected consumer removed from shared ownership")
		default:
			decision = newManagedPathRemove(facts, reconcile.ReasonRemovedFromManifest)
		}
		decision = enforceManagedPathOwnership(
			decision,
			true,
			checks,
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
