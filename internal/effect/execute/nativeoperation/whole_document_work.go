package nativeoperation

import (
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

type WholeDocumentConflictKind string

const (
	DuplicateWholeDocumentWork   WholeDocumentConflictKind = "multiple whole-file operations"
	WholeMoveToSameDocument      WholeDocumentConflictKind = "whole-file move to the same destination"
	OverlappingWholeDocumentWork WholeDocumentConflictKind = "whole-file and selected operations"
	AbsentWholeRetirementAndKeys WholeDocumentConflictKind = "whole-file retirement and key operations"
	WholeDocumentRemovalAndKeys  WholeDocumentConflictKind = "whole-file removal and key operations"
)

type WholeDocumentConflict struct {
	Kind    WholeDocumentConflictKind
	address aggregate.DocumentAddress
}

func (conflict *WholeDocumentConflict) Error() string {
	return fmt.Sprintf("%s resolve to the same document at %q", conflict.Kind, conflict.address.AggregateRoot())
}

type wholeDocumentAction uint8

const (
	recordWholeDocument wholeDocumentAction = iota
	writeWholeDocument
	removeWholeDocument
	retireAbsentWholeDocument
)

func (action wholeDocumentAction) writesFile() bool {
	return action == writeWholeDocument || action == removeWholeDocument
}

type wholeDocumentGroup struct {
	subject topology.SubjectID
	index   int
	address aggregate.DocumentAddress
	action  wholeDocumentAction
}

type wholeDocumentWork struct {
	ordinary  []effectpreparation.ManagedPathEffect
	whole     []effectpreparation.ManagedPathEffect
	mutations []journalrecord.ManagedPathMutation
	documentComposition
}

type documentComposition struct {
	wholeIndex   map[int]int
	groups       []wholeDocumentGroup
	indexByAlias map[aggregate.DocumentAddress]int
}

func newDocumentComposition(aliases [][]aggregate.DocumentAddress) documentComposition {
	work := documentComposition{wholeIndex: make(map[int]int), indexByAlias: make(map[aggregate.DocumentAddress]int)}
	for index, group := range aliases {
		for _, address := range group {
			work.indexByAlias[address] = index
		}
	}
	return work
}

func (work *documentComposition) registerWhole(subject topology.SubjectID, address aggregate.DocumentAddress, action wholeDocumentAction) error {
	index, observed := work.indexByAlias[address]
	if !observed {
		return fmt.Errorf("native whole effect has no retained namespace")
	}
	if _, duplicate := work.wholeIndex[index]; duplicate {
		return &WholeDocumentConflict{Kind: DuplicateWholeDocumentWork, address: address}
	}
	work.wholeIndex[index] = len(work.groups)
	work.groups = append(work.groups, wholeDocumentGroup{subject: subject, index: index, address: address, action: action})
	return nil
}

func (work documentComposition) sameDocument(first, second aggregate.DocumentAddress) bool {
	left, ok := work.indexByAlias[first]
	right, found := work.indexByAlias[second]
	return ok && found && left == right
}

// DocumentProposalConflict attributes a refused combination to the affected
// configuration, even if none of its operations can be prepared.
type DocumentProposalConflict struct {
	Subject  topology.SubjectID
	Document aggregate.DocumentAddress
	Cause    error
}

// CheckDocumentProposal identifies incompatible operations even when ownership
// has already blocked one side and no executable preparation can be built.
// It never grants permission: dispatch checks the actual work and all peers.
func CheckDocumentProposal(result reconcile.Result, aliases [][]aggregate.DocumentAddress) (*DocumentProposalConflict, error) {
	work := newDocumentComposition(aliases)
	var removals []documentIntent
	for _, path := range result.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(path.Subject()) || path.IsNoOp() || path.Reason().IsLockReadinessError() {
			continue
		}
		previous, recorded := path.PreviousState()
		if !recorded {
			continue
		}
		old, err := managedRoute(previous.Subject(), previous.Destination(), previous.Scope(), previous.ConsumerTargets())
		if err != nil {
			return nil, err
		}
		if path.Destination() != previous.Destination() || path.Scope() != previous.Scope() {
			next, err := managedRoute(path.Subject(), path.Destination(), path.Scope(), path.ConsumerTargets())
			if err != nil {
				return nil, err
			}
			if work.sameDocument(old.alias, next.alias) {
				return &DocumentProposalConflict{Subject: path.Subject(), Document: next.alias, Cause: &WholeDocumentConflict{Kind: WholeMoveToSameDocument, address: next.alias}}, nil
			}
		}
		if _, observed := work.indexByAlias[old.alias]; !observed {
			continue
		}
		action := removeWholeDocument
		switch {
		case path.Kind() == reconcile.ManagedPathRetireAbsent || path.RetiresAbsentPrevious():
			action = retireAbsentWholeDocument
		case path.RetiresLivePath():
			member := documentMember{route: old, subject: previous.Subject(), scope: previous.Scope(), owners: previous.ConsumerTargets(), footprint: output.WholePathFootprint(), removing: true}
			removals = append(removals, documentIntent{member: member, write: true})
		default:
			continue
		}
		if err := work.registerWhole(previous.Subject(), old.alias, action); err != nil {
			var conflict *WholeDocumentConflict
			if !errors.As(err, &conflict) {
				return nil, err
			}
			return &DocumentProposalConflict{Subject: previous.Subject(), Document: old.alias, Cause: conflict}, nil
		}
	}

	var retained []documentMember
	for _, decision := range result.Aggregates() {
		address := decision.DocumentAddress()
		if _, observed := work.indexByAlias[address]; !observed {
			continue
		}
		for _, projection := range decision.Projections() {
			if projection.Reason().IsLockReadinessError() {
				continue
			}
			contract := projection.Contract()
			route := projectionRoute(contract)
			desired, requested := projection.Desired()
			prior := projection.PreviousStates()
			if requested && len(prior) == 0 {
				if conflict := work.checkSelected(address, route.native); conflict != nil {
					return conflict, nil
				}
			}
			for _, record := range prior {
				member := documentMember{route: route, subject: record.Subject(), owners: []target.Target{address.Target()}, scope: address.Scope(), footprint: contract.Address().Footprint(), contract: contract}
				if projection.Kind() == reconcile.AggregateRemove && route.native {
					member.removing = true
					removals = append(removals, documentIntent{member: member, write: true})
				} else if requested && slices.ContainsFunc(desired.Contributions(), func(item aggregate.SubjectContribution) bool { return item.SubjectID() == record.Subject() }) {
					member.retained = true
					retained = append(retained, member)
				}
			}
		}
	}

	peers := groupDocumentMembers(retained)
	for _, removal := range removals {
		for _, group := range peers {
			if !work.sameDocument(removal.member.route.alias, group.representative().route.alias) {
				continue
			}
			if peer, blocked := group.conflict(removal); blocked {
				return &DocumentProposalConflict{
					Subject: removal.member.subject, Document: removal.member.route.alias,
					Cause: &DocumentAdmissionError{writer: removal.member, peer: peer},
				}, nil
			}
		}
	}
	return nil, nil
}

func wholeDocumentWorkFor(preparation effectpreparation.NativeApplyStatePreparation, aliases [][]aggregate.DocumentAddress) (wholeDocumentWork, error) {
	work := wholeDocumentWork{documentComposition: newDocumentComposition(aliases)}

	var captureEffects []effectpreparation.ManagedPathEffect
	for _, effect := range preparation.ManagedPathEffects() {
		if !aggregate.IsAgentConfigDocumentSubject(effect.Subject()) {
			work.ordinary = append(work.ordinary, effect)
			continue
		}
		work.whole = append(work.whole, effect)
		movesFromAbsent := effect.RetiresAbsentPrevious()
		if effect.Kind() != effectpreparation.ManagedPathEffectRetireAbsent && !movesFromAbsent {
			captureEffects = append(captureEffects, effect)
			continue
		}
		previous, _ := effect.PreviousState()
		address, err := aggregate.NewDocumentAddress(previous.ConsumerTargets()[0], previous.Scope(), previous.Destination())
		if err != nil {
			return wholeDocumentWork{}, err
		}
		if err := work.registerWhole(previous.Subject(), address, retireAbsentWholeDocument); err != nil {
			return wholeDocumentWork{}, err
		}
		if movesFromAbsent {
			mutation, err := effect.AbsentRelocationCreation()
			if err != nil {
				return wholeDocumentWork{}, err
			}
			destination, err := aggregate.NewDocumentAddress(mutation.ConsumerTargets()[0], mutation.Scope(), mutation.Destination())
			if err != nil {
				return wholeDocumentWork{}, err
			}
			if work.sameDocument(address, destination) {
				return wholeDocumentWork{}, &WholeDocumentConflict{Kind: WholeMoveToSameDocument, address: destination}
			}
			work.mutations = append(work.mutations, mutation)
		}
	}
	mutations, err := effectpreparation.ManagedPathJournalMutations(captureEffects)
	if err != nil {
		return wholeDocumentWork{}, err
	}
	work.mutations = append(work.mutations, mutations...)
	for _, mutation := range work.mutations {
		consumers := mutation.ConsumerTargets()
		if len(consumers) != 1 {
			return wholeDocumentWork{}, fmt.Errorf("native whole effect requires one consumer")
		}
		address, err := aggregate.NewDocumentAddress(consumers[0], mutation.Scope(), mutation.Destination())
		if err != nil {
			return wholeDocumentWork{}, err
		}
		action := writeWholeDocument
		switch mutation.Kind() {
		case journalrecord.CaptureRecord:
			action = recordWholeDocument
		case journalrecord.CaptureRemove:
			action = removeWholeDocument
		}
		if err := work.registerWhole(mutation.Subject(), address, action); err != nil {
			return wholeDocumentWork{}, err
		}
	}

	for _, effect := range preparation.AggregateEffects() {
		_, agentConfigKeys := aggregate.AgentConfigSyntaxForCodec(effect.CodecContractID())
		if conflict := work.checkSelected(effect.DocumentAddress(), agentConfigKeys); conflict != nil {
			return wholeDocumentWork{}, conflict.Cause
		}
	}
	for _, action := range preparation.Narrowings() {
		if _, present := action.KeyPlan(); !present {
			continue
		}
		address, err := narrowingDocumentAddress(action)
		if err != nil {
			return wholeDocumentWork{}, err
		}
		if conflict := work.checkSelected(address, false); conflict != nil {
			return wholeDocumentWork{}, conflict.Cause
		}
	}
	for _, edit := range preparation.SequenceEdits() {
		if conflict := work.checkSelected(edit.DocumentAddress(), false); conflict != nil {
			return wholeDocumentWork{}, conflict.Cause
		}
	}
	return work, nil
}

func (work documentComposition) checkSelected(address aggregate.DocumentAddress, agentConfigKeys bool) *DocumentProposalConflict {
	index, observed := work.indexByAlias[address]
	position, whole := work.wholeIndex[index]
	if !observed || !whole {
		return nil
	}
	group := work.groups[position]
	kind := OverlappingWholeDocumentWork
	if agentConfigKeys {
		switch group.action {
		case retireAbsentWholeDocument:
			kind = AbsentWholeRetirementAndKeys
		case removeWholeDocument:
			kind = WholeDocumentRemovalAndKeys
		}
	}
	return &DocumentProposalConflict{
		Subject: group.subject, Document: group.address,
		Cause: &WholeDocumentConflict{Kind: kind, address: address},
	}
}

func narrowingDocumentAddress(action reconcile.NativeNarrowingAction) (aggregate.DocumentAddress, error) {
	placement, _ := action.SourceContract().AgentConfigPlacement()
	return aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
}
