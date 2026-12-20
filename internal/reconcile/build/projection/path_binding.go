package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// pathInput is the materialized view of selected and competing placements.
// Only the binding step can compare lock contracts or correlate a source.
type pathInput struct {
	requested      []reconcile.ManagedPathDecisionInput
	unexpected     []reconcile.ManagedPathDecisionInput
	proofs         map[topology.SubjectID]pathProof
	states         []durable.ManagedPathState
	evidence       map[managedPathEvidenceKey]observe.ManagedPathEvidence
	conflicts      map[managedPathAddressKey]struct{}
	constraints    ManagedPathConstraints
	targets        reconcile.SelectedTargets
	selected       reconcile.SelectedProjections
	manageExisting bool
	purpose        managedPathDecisionPurpose
	replace        *topologyprojection.FileReplacementSelection
}

type pathProof struct {
	membership control.Finding
	source     control.Finding
	verified   observe.ExactSupplyObservation
}

func (p pathInput) includes(subject topology.SubjectID) bool {
	if !p.selected.Includes(subject) {
		return false
	}
	if p.replace == nil {
		return true
	}
	id, ok := topologyprojection.EntityID(subject)
	return ok && id == p.replace.Declaration()
}

func (p pathInput) conflicting(facts reconcile.ManagedPathDecisionInput) bool {
	_, conflict := p.conflicts[managedPathAddressKey{scope: facts.Scope, destination: facts.Destination}]
	return conflict
}

func (p pathInput) copyAt(facts reconcile.ManagedPathDecisionInput, proof pathProof) installation.Copy {
	request := installation.Copy{
		Facts: facts, Current: p.evidence[managedPathEvidenceKey{subject: facts.Subject, destination: facts.Destination}],
		ManageExisting: p.manageExisting, Replace: p.replace != nil,
	}
	if state := facts.Previous; state != nil {
		request.PreviousSite = p.evidence[managedPathEvidenceKey{subject: state.Subject(), destination: state.Destination()}]
	} else if !p.selected.Adopts(facts.Subject) {
		request.Excluded = p.constraints.excludedPeers(facts)
	}
	request.AtSite(proof.verified, p.purpose == managedPathInventoryPurpose)
	return request
}

func pathPlacements(expected []ManagedPathExpectation) []reconcile.ManagedPathDecisionInput {
	paths := make([]reconcile.ManagedPathDecisionInput, len(expected))
	for i, e := range expected {
		paths[i] = e.decisionInput()
	}
	return paths
}

// Compute collisions before separating ordinary installations from settings.
// Neither owner may disregard a competing, unselected placement.
func bindPaths(input ManagedPathInput, purpose managedPathDecisionPurpose, replace *topologyprojection.FileReplacementSelection) (pathInput, pathInput, error) {
	evidence, err := managedPathEvidenceIndex(input.Evidence)
	if err != nil {
		return pathInput{}, pathInput{}, err
	}
	var observations map[topology.SubjectID]observe.ExactSupplyObservation
	if purpose == managedPathExecutionPurpose {
		observations, err = managedPathSupplyObservationIndex(input.SupplyObservations)
		if err != nil {
			return pathInput{}, pathInput{}, err
		}
	}
	requested := pathPlacements(input.Expectations)
	ordinary := pathInput{
		proofs: make(map[topology.SubjectID]pathProof), evidence: evidence, purpose: purpose, replace: replace,
		targets: input.SelectedTargets, selected: input.SelectedProjections, manageExisting: input.ManageUnmanagedMatches,
		conflicts: managedPathAddressConflicts(requested, input.States), constraints: input.Constraints,
	}
	files := ordinary
	files.proofs = make(map[topology.SubjectID]pathProof)
	partition := func(subject topology.SubjectID) *pathInput {
		if aggregate.IsAgentConfigDocumentSubject(subject) {
			return &files
		}
		return &ordinary
	}
	for i, facts := range requested {
		p := partition(facts.Subject)
		if _, duplicate := p.proofs[facts.Subject]; duplicate || facts.Subject.IsZero() {
			return pathInput{}, pathInput{}, fmt.Errorf("invalid or duplicate managed path expectation[%d] for subject %q", i, facts.Subject)
		}
		selected := p.includes(facts.Subject) && slices.ContainsFunc(facts.ConsumerTargets, p.targets.Contains)
		proof, err := bindPathSource(input.Locked, input.Expectations[i], &facts, observations, purpose, selected, input.Context == reconcile.ContextInspect)
		if err != nil {
			return pathInput{}, pathInput{}, err
		}
		p.proofs[facts.Subject] = proof
		p.requested = append(p.requested, facts)
	}
	for _, contract := range input.Locked.Subjects() {
		subject := contract.SubjectID()
		p := partition(subject)
		if _, expected := p.proofs[subject]; expected {
			continue
		}
		spec, ok := contract.Realization()
		if !ok {
			continue
		}
		projection, ok := spec.ManagedPathProjection()
		if !ok {
			continue
		}
		if p.includes(subject) {
			p.unexpected = append(p.unexpected, projectionFacts(subject, projection))
		}
	}
	for _, state := range input.States {
		p := partition(state.Subject())
		p.states = append(p.states, state)
	}
	for _, p := range []*pathInput{&ordinary, &files} {
		slices.SortFunc(p.requested, func(a, b reconcile.ManagedPathDecisionInput) int {
			return topology.CompareSubjectID(a.Subject, b.Subject)
		})
	}
	return ordinary, files, nil
}

func bindPathSource(
	locked lock.LockedSection, expectation ManagedPathExpectation, facts *reconcile.ManagedPathDecisionInput,
	observations map[topology.SubjectID]observe.ExactSupplyObservation, purpose managedPathDecisionPurpose, selected, inspect bool,
) (pathProof, error) {
	contract, present := locked.Subject(facts.Subject)
	if !present {
		return pathProof{membership: control.Finding{Reason: reconcile.ReasonMissingLock, Detail: "expected managed path projection is absent from lock"}}, nil
	}
	if !expectation.matches(contract) {
		return pathProof{membership: control.Finding{Reason: reconcile.ReasonStaleLock, Detail: "locked managed path projection does not match manifest placement"}}, nil
	}
	if !selected {
		return pathProof{}, nil
	}
	supply, ok := locked.ExactSupplySubject(contract.EntityID())
	if !ok {
		return pathProof{}, fmt.Errorf("managed path subject %q has no correlated exact Supply", facts.Subject)
	}
	exact, ok := supply.ExactSupply()
	if !ok {
		return pathProof{}, fmt.Errorf("managed path subject %q exact Supply identity is missing", facts.Subject)
	}
	facts.DesiredHash = exact.ContentHash()
	if facts.ContentKind == realization.PathProjectionFile {
		if err := supplyFileFacts(facts, supply); err != nil {
			return pathProof{}, err
		}
	}
	if purpose == managedPathInventoryPurpose {
		return pathProof{}, nil
	}
	observed, ok := observations[supply.SubjectID()]
	switch {
	case !ok:
		if aggregate.IsAgentConfigDocumentSubject(facts.Subject) || inspect && realization.HasDirectPathUses(contract.EntityID()) {
			return pathProof{source: control.Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: "cannot verify the locked source"}}, nil
		}
		return pathProof{source: control.Finding{Reason: reconcile.ReasonMissingLock, Detail: "fresh exact-Supply lock observation is required"}}, nil
	case observed.Stale():
		return pathProof{source: control.Finding{Reason: reconcile.ReasonStaleLock, Detail: "exact-Supply lock observation is stale"}}, nil
	default:
		return pathProof{verified: observed}, nil
	}
}

// fileRequests joins endpoints without conferring authority. An unexpected
// locked placement still accounts for its record; it cannot imply a removal.
func (p pathInput) fileRequests() ([]setting.File, error) {
	inventory := p.purpose == managedPathInventoryPurpose
	selection := managedPathSelection(p.targets)
	states, err := managedPathStateIndex(p.states)
	if err != nil {
		return nil, err
	}
	relocated, accounted, err := managedPathRelocationStates(p.requested, p.proofs, states, selection, p.purpose, nil, nil)
	if err != nil {
		return nil, err
	}
	var files []setting.File
	for _, facts := range p.requested {
		if !p.includes(facts.Subject) || !slices.ContainsFunc(facts.ConsumerTargets, p.targets.Contains) {
			continue
		}
		accounted[facts.Subject] = struct{}{}
		state, ok := states[facts.Subject]
		if !ok {
			state, ok = relocated[facts.Subject]
		}
		if ok {
			facts.Previous = &state
		}
		proof := p.proofs[facts.Subject]
		file := setting.File{
			Origin: setting.DeclaredFile, Inventory: inventory, Installation: p.copyAt(facts, proof),
			Membership: proof.membership, Source: proof.source,
			Collision: p.conflicting(facts), PreviousUnselected: ok && !p.selected.Includes(state.Subject()),
		}
		if hold, held := p.constraints.holds[facts.Subject]; held {
			file.Exclusion = hold.finding()
		}
		files = append(files, file)
	}
	for _, facts := range p.unexpected {
		if !slices.ContainsFunc(facts.ConsumerTargets, p.targets.Contains) {
			continue
		}
		accounted[facts.Subject] = struct{}{}
		files = append(files, setting.File{Origin: setting.LockedFileOnly, Inventory: inventory, Installation: installation.Copy{Facts: facts}})
	}
	for _, state := range p.states {
		subject := state.Subject()
		if _, ok := accounted[subject]; ok || !p.includes(subject) {
			continue
		}
		hold, held := p.constraints.holds[subject]
		if !slices.ContainsFunc(state.ConsumerTargets(), p.targets.Contains) && !(held && hold.detail != "") {
			continue
		}
		current := p.evidence[managedPathEvidenceKey{subject: subject, destination: state.Destination()}]
		var consumers []target.Target
		if inventory {
			consumers = state.ConsumerTargets()
		}
		facts := installation.RecordedSite(state, current, consumers)
		file := setting.File{
			Origin: setting.RecordedFileOnly, Inventory: inventory, Collision: p.conflicting(facts),
			Installation: installation.Copy{Facts: facts, Current: current, Replace: p.replace != nil},
		}
		if held && hold.detail != "" {
			file.Exclusion = hold.finding()
		} else if held {
			file.ProtectInstalled = hold.finding()
		} else if inventory && len(exclusionsAt(state, p.constraints.excluded[subject]).targets(state)) != 0 {
			file.ProtectInstalled = control.Finding{Reason: reconcile.ReasonDestinationConflict, Detail: "management is recorded; inspect the exclusion with daem status"}
		}
		files = append(files, file)
	}
	return files, nil
}
