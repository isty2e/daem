package setting

import (
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/topology/resource"
)

var ErrSelectedOwnershipTransition = errors.New("--only cannot change document ownership mode; preview a full apply")

type ModeUnit struct {
	Subject  topology.SubjectID
	Document aggregate.DocumentAddress
}

// ModeHistory indexes records by declaration, not by physical file. Aliases
// affect interference, but cannot donate participants to a conversion.
type ModeHistory map[topology.SubjectID][]ModeUnit

func (h ModeHistory) Record(subject topology.SubjectID, document aggregate.DocumentAddress) {
	if declaration, err := fileDeclaration(declarationFor(subject, document)); err == nil {
		h[declaration] = append(h[declaration], ModeUnit{subject, document})
	}
}

func fileDeclaration(file topology.SubjectID) (topology.SubjectID, error) {
	id, valid := topologyprojection.EntityID(file)
	if !valid {
		return topology.SubjectID{}, fmt.Errorf("missing configuration identity")
	}
	return resource.Subject(id)
}

type ModeRequest struct {
	File          topology.SubjectID
	Document      aggregate.DocumentAddress
	Grammar       configuration.Grammar
	Whole         bool
	Keys          []topology.SubjectID
	SourceFailure Finding
}

func (request ModeRequest) Changes(subject topology.SubjectID) bool {
	return aggregate.IsAgentConfigDocumentSubject(subject) != request.Whole
}

type ModeChange struct {
	File     topology.SubjectID
	Document aggregate.DocumentAddress
	Keys     []ModeUnit
	Widening bool
	Move     *reconcile.ConversionMove
}

// ModePlan joins every prior file to its active declaration before selecting
// work. A lock with no active request cannot consume a record or require a
// source read. The caller fills evidence only for the selected conversions.
type ModePlan struct {
	Conversions []ModeEvidence
	departures  map[topology.SubjectID]fileDeparture
}

type fileDeparture struct {
	retirement reconcile.ActionReason
	block      Finding
}

func (h ModeHistory) Plan(requests []ModeRequest, targets reconcile.SelectedTargets, selected reconcile.SelectedProjections) (ModePlan, error) {
	active := make(map[topology.SubjectID]ModeRequest, len(requests))
	for _, request := range requests {
		id, err := fileDeclaration(request.File)
		if err != nil {
			return ModePlan{}, err
		}
		if _, exists := active[id]; exists {
			return ModePlan{}, fmt.Errorf("duplicate configuration request %q", id)
		}
		active[id] = request
	}
	plan := ModePlan{departures: make(map[topology.SubjectID]fileDeparture)}
	for id, records := range h {
		request, present := active[id]
		for _, record := range records {
			if !aggregate.IsAgentConfigDocumentSubject(record.Subject) {
				continue
			}
			switch {
			case !present:
				plan.departures[record.Subject] = fileDeparture{retirement: reconcile.ReasonRemovedFromManifest}
			case request.Whole && request.Document.Target() != record.Document.Target() && targets.Contains(request.Document.Target()):
				plan.departures[record.Subject] = fileDeparture{retirement: reconcile.ReasonStateStale, block: request.SourceFailure}
			}
		}
		if !present {
			continue
		}
		change, changing, err := modeChange(records, request, targets, selected)
		if err != nil {
			return ModePlan{}, err
		}
		if changing {
			plan.Conversions = append(plan.Conversions, ModeEvidence{ModeChange: change, SourceFailure: request.SourceFailure})
		}
	}
	slices.SortFunc(plan.Conversions, func(a, b ModeEvidence) int { return topology.CompareSubjectID(a.File, b.File) })
	return plan, nil
}

func modeChange(records []ModeUnit, request ModeRequest, targets reconcile.SelectedTargets, selected reconcile.SelectedProjections) (ModeChange, bool, error) {
	var previous []ModeUnit
	for _, record := range records {
		if request.Changes(record.Subject) {
			previous = append(previous, record)
		}
	}
	if len(previous) == 0 {
		return ModeChange{}, false, nil
	}

	requested := targets.Contains(request.Document.Target())
	var recorded *ModeUnit
	moved := false
	for _, unit := range previous {
		if targets.Contains(unit.Document.Target()) {
			recorded = &unit
		}
		moved = moved || unit.Document != request.Document
	}
	if !requested && recorded == nil {
		return ModeChange{}, false, nil
	}

	change := ModeChange{File: request.File, Document: request.Document, Widening: request.Whole}
	if request.Whole {
		change.Keys = previous
	} else {
		if len(previous) != 1 {
			return ModeChange{}, false, fmt.Errorf("native declaration has more than one prior whole-document baseline")
		}
		change.File, change.Document = previous[0].Subject, previous[0].Document
		for _, subject := range request.Keys {
			change.Keys = append(change.Keys, ModeUnit{subject, request.Document})
		}
	}
	if moved {
		move := reconcile.ConversionMove{Placement: request.File, Document: request.Document}
		if !requested {
			move.Document = recorded.Document
			move.Placement = declarationFor(recorded.Subject, move.Document)
		}
		move.NoUnits = recorded == nil && !request.Whole && len(request.Keys) == 0
		change.Move = &move
	}
	included, excluded := selected.Includes(change.File), selected.Excludes(change.File)
	for _, key := range change.Keys {
		included = included || selected.Includes(key.Subject)
		excluded = excluded || selected.Excludes(key.Subject)
	}
	if selected.Restricted() {
		if included {
			return ModeChange{}, false, ErrSelectedOwnershipTransition
		}
		return ModeChange{}, false, nil
	}
	if excluded {
		if included {
			return ModeChange{}, false, fmt.Errorf("cannot defer part of a configuration ownership change")
		}
		return ModeChange{}, false, nil
	}
	return change, true, nil
}

type ModeEvidence struct {
	ModeChange
	RequestedGlobal []output.RootReference
	Unavailable     bool
	SourceFailure   Finding
	Participants    observe.NativeDocumentParticipants
	Desired         reconcile.ManagedPathDecisionInput
	Current         observe.ManagedPathEvidence
}

type modeDecision struct {
	file     topology.SubjectID
	block    Finding
	adoption *reconcile.ManagedPathDecisionInput
}

// ResolveModes uses the same claim set as ordinary planning. Only a complete
// transition replaces ordinary work; blocked members keep their own findings.
func (c Control) ResolveModes(plan ModePlan, consent bool) (Control, error) {
	c.departures = plan.departures
	c.moves = nil
	changes := make(map[topology.SubjectID]*modeDecision)
	for _, input := range plan.Conversions {
		decision := &modeDecision{file: input.File}
		for _, member := range append(slices.Clone(input.Keys), ModeUnit{input.File, input.Document}) {
			subject := member.Subject
			if changes[subject] != nil {
				return Control{}, fmt.Errorf("repeated ownership transition for %q", subject)
			}
			changes[subject] = decision
		}
		if input.Move != nil {
			move := *input.Move
			move.Verification = input.SourceFailure.Reason
			if move.NoUnits {
				// No key row can carry the destination check. A failed source
				// check still leaves the selected location independently known.
				block := c.Placements.check(move.Placement, move.Document)
				rules := ClaimRules{Address: move.Document, Global: input.RequestedGlobal}
				id, _ := topologyprojection.EntityID(move.Placement)
				switch {
				case block.Reason != "":
					move.PlacementDetail = block.Detail
				case c.Physical.Facts.Unlocated(move.Document):
					move.PlacementDetail = observe.DocumentAddressUnavailable.Error()
				default:
					if denial := rules.CheckScope(id.String()); denial != nil {
						move.PlacementDetail = denial.Error()
					}
				}
			}
			c.moves = append(c.moves, move)
			decision.block = Finding{Reason: reconcile.ReasonDestinationConflict, Detail: move.Detail()}
			continue
		}
		decision.block = c.checkMode(input)
		if !input.Widening || input.Unavailable || input.SourceFailure.Reason != "" {
			continue
		}
		facts := input.Desired
		if facts.Subject != input.File || facts.Destination != input.Document.AggregateRoot() || facts.Scope != input.Document.Scope() ||
			input.Current.Subject() != input.File || input.Current.Destination() != facts.Destination {
			return Control{}, fmt.Errorf("whole adoption requires correlated source and current document")
		}
		facts.LiveHash, facts.LiveFileMode = input.Current.ContentHash(), input.Current.FileMode()
		if decision.block.Reason == "" && !input.Current.Exists() {
			decision.block = Finding{Reason: reconcile.ReasonDriftedOutput, Detail: "native whole adoption requires an existing document; it cannot create a replacement"}
		}
		if decision.block.Reason != "" {
			facts = installation.Decide(facts, reconcile.ManagedPathBlocked, decision.block.Reason, decision.block.Detail)
		} else {
			facts = (installation.Copy{Facts: facts, Current: input.Current, ManageExisting: consent}).Assess()
			switch facts.Kind {
			case reconcile.ManagedPathBlocked:
				decision.block = Finding{Reason: facts.Reason, Detail: facts.Detail}
			case reconcile.ManagedPathRecord:
			default:
				return Control{}, fmt.Errorf("whole adoption can only record existing content")
			}
		}
		decision.adoption = &facts
	}
	c.changes = changes
	return c, nil
}

func (c Control) ConversionMoves() []reconcile.ConversionMove { return slices.Clone(c.moves) }

func (c Control) checkMode(input ModeEvidence) Finding {
	doc := input.Document
	if file := c.Plan(input.File, doc, output.WholePathFootprint(), true); file.Reason != "" {
		return file
	}
	for _, key := range input.Keys {
		_, path, native := topologyprojection.AgentConfigKeyIdentity(key.Subject)
		if !native || key.Document != doc || declarationFor(key.Subject, key.Document) != input.File {
			return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "ownership change requires keys of the same declaration and document"}
		}
		unit, _ := output.NewKeyFootprint(path)
		if finding := c.Plan(key.Subject, key.Document, unit, true); finding.Reason != "" {
			if finding.Reason == reconcile.ReasonDestinationConflict || finding.Reason == reconcile.ReasonMissingLiveObservation {
				return finding
			}
			return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "ownership change requires control of every participating key"}
		}
	}
	if input.SourceFailure.Reason != "" {
		return input.SourceFailure
	}
	if input.Unavailable {
		return Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: "changing ownership mode requires a readable document"}
	}
	if input.Widening {
		return c.checkParticipants(input)
	}
	if c.Physical.Facts.Configuration(doc, output.WholePathFootprint()) != input.File || !c.Physical.Facts.History(doc, output.WholePathFootprint()).Registered() {
		return Finding{Reason: reconcile.ReasonOwnershipClaimMissing, Detail: "narrowing requires the recorded whole-file registration"}
	}
	return Finding{}
}

func (c Control) checkParticipants(input ModeEvidence) Finding {
	participants, document := input.Participants, input.Document
	if participants.Validate() != nil || !c.Physical.Owner.Equal(participants.Owner()) || !slices.Contains(participants.Aliases(), document) {
		return Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "whole adoption requires observed document membership"}
	}
	before := participants.BeforeSubjects()
	if len(before) != len(input.Keys) || len(before) == 0 {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "whole adoption must account for every recorded participant"}
	}
	remaining := make(map[topology.SubjectID]bool, len(before))
	for _, key := range before {
		remaining[key] = true
	}
	for _, key := range input.Keys {
		_, path, _ := topologyprojection.AgentConfigKeyIdentity(key.Subject)
		unit, _ := output.NewKeyFootprint(path)
		if !remaining[key.Subject] {
			return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "whole adoption cannot retire another declaration's key"}
		}
		if c.Physical.Facts.Configuration(document, unit) != input.File || !c.Physical.Facts.History(document, unit).Registered() {
			return Finding{Reason: reconcile.ReasonOwnershipClaimMissing, Detail: "whole adoption requires the recorded registration for each key"}
		}
		delete(remaining, key.Subject)
	}
	for _, binding := range participants.CurrentBindings() {
		if !binding.Owner().Equal(c.Physical.Owner) || binding.Destination() != document.AggregateRoot() {
			return Finding{Reason: reconcile.ReasonOwnershipConflict, Detail: fmt.Sprintf("whole adoption overlaps a document binding by manifest %q", binding.Owner().ManifestPath())}
		}
	}
	return Finding{}
}

// Incorporated reports subjects whose work belongs to a single narrowing
// or to the key retirements of an approved whole-file record.
func (c Control) Incorporated(subject topology.SubjectID) bool {
	change := c.changes[subject]
	return change != nil && change.block.Reason == "" && (subject != change.file || change.adoption == nil)
}

// IndependentContributions leaves both histories intact. Only participants
// already accounted for by a conversion leave ordinary document planning.
func (c Control) IndependentContributions(desired []aggregate.SubjectContribution, previous []durable.ManagedAggregateState) ([]aggregate.SubjectContribution, []durable.ManagedAggregateState) {
	if len(c.changes) == 0 {
		return desired, previous
	}
	requests := slices.DeleteFunc(slices.Clone(desired), func(item aggregate.SubjectContribution) bool { return c.Incorporated(item.SubjectID()) })
	records := slices.DeleteFunc(slices.Clone(previous), func(row durable.ManagedAggregateState) bool { return c.Incorporated(row.Subject()) })
	return requests, records
}
