package setting

import (
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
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
	File     topology.SubjectID
	Document aggregate.DocumentAddress
	Grammar  configuration.Grammar
	Whole    bool
	Keys     []topology.SubjectID
}

func (request ModeRequest) Changes(subject topology.SubjectID) bool {
	return aggregate.IsAgentConfigDocumentSubject(subject) != request.Whole
}

type ModeChange struct {
	File     topology.SubjectID
	Document aggregate.DocumentAddress
	Keys     []ModeUnit
	Widening bool
}

// Change identifies both sides before testing readiness. A verified request
// for zero keys is still a request to relinquish the whole file.
func (h ModeHistory) Change(request ModeRequest, selected reconcile.SelectedProjections) (ModeChange, bool, error) {
	declaration, err := fileDeclaration(request.File)
	if err != nil {
		return ModeChange{}, false, err
	}
	var previous []ModeUnit
	for _, record := range h[declaration] {
		if request.Changes(record.Subject) {
			previous = append(previous, record)
		}
	}
	if len(previous) == 0 {
		return ModeChange{}, false, nil
	}

	doc, file := request.Document, request.File
	change := ModeChange{File: file, Document: doc, Widening: request.Whole}
	if request.Whole {
		change.Keys = previous
	} else {
		for _, subject := range request.Keys {
			change.Keys = append(change.Keys, ModeUnit{subject, doc})
		}
	}
	included, excluded := selected.Includes(file), selected.Excludes(file)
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
	if !request.Whole {
		if len(previous) != 1 {
			return ModeChange{}, false, fmt.Errorf("native declaration has more than one prior whole-document baseline")
		}
		if previous[0] != (ModeUnit{file, doc}) {
			return ModeChange{}, false, fmt.Errorf("narrowing requires the recorded configuration placement")
		}
	}
	return change, true, nil
}

type ModeEvidence struct {
	ModeChange
	Unavailable   bool
	SourceFailure Finding
	Participants  observe.NativeDocumentParticipants
	Desired       reconcile.ManagedPathDecisionInput
	Current       observe.ManagedPathEvidence
}

type modeDecision struct {
	file     topology.SubjectID
	block    Finding
	adoption *reconcile.ManagedPathDecision
}

// ResolveModes uses the same claim set as ordinary planning. Only a complete
// transition replaces ordinary work; blocked members keep their own findings.
func (c Control) ResolveModes(inputs []ModeEvidence, consent bool) (Control, error) {
	if len(inputs) == 0 {
		return c, nil
	}
	changes := make(map[topology.SubjectID]*modeDecision)
	for _, input := range inputs {
		decision := &modeDecision{file: input.File}
		for _, member := range append(slices.Clone(input.Keys), ModeUnit{input.File, input.Document}) {
			subject := member.Subject
			if changes[subject] != nil {
				return Control{}, fmt.Errorf("repeated ownership transition for %q", subject)
			}
			changes[subject] = decision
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
		if decision.block.Reason == "" {
			switch {
			case !input.Current.Exists():
				decision.block = Finding{Reason: reconcile.ReasonDriftedOutput, Detail: "native whole adoption requires an existing document; it cannot create a replacement"}
			case !consent || !input.Current.Matches(facts.DesiredHash):
				decision.block = Finding{Reason: reconcile.ReasonUnmanagedOutputExists, Detail: "destination exists but is not recorded as managed"}
			}
		}
		facts.Kind, facts.Reason = reconcile.ManagedPathRecord, reconcile.ReasonManagedExisting
		if decision.block.Reason != "" {
			facts.Kind, facts.Reason, facts.Detail = reconcile.ManagedPathBlocked, decision.block.Reason, decision.block.Detail
		}
		file, err := reconcile.NewManagedPathDecision(facts)
		if err != nil {
			return Control{}, err
		}
		decision.adoption = &file
	}
	c.changes = changes
	return c, nil
}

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

func (c Control) Adoption(file topology.SubjectID) (reconcile.ManagedPathDecision, bool) {
	change := c.changes[file]
	if change == nil || change.file != file || change.adoption == nil {
		return reconcile.ManagedPathDecision{}, false
	}
	return *change.adoption, true
}
