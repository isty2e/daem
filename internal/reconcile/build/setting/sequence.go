package setting

import (
	"fmt"

	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/reconcile"
)

type OrderProposal struct {
	Admission profile.ExtensionOrderAdmission
	Document  aggregate.DocumentAddress
	Edit      relationobserve.SelectedSequenceEdit
}

type SequenceRole uint8

const (
	IndependentCheck SequenceRole = iota
	IndependentWrite
	SharedCheck
	SharedWrite
)

type sequenceKey struct {
	class    hostrelation.OrderClassID
	sequence hostrelation.PhysicalSequenceID
}

// AssessSequences returns one role per proposed physical sequence. A shared
// check keeps an exact order in the document even when it has no write.
func (c DocumentCohort) AssessSequences(proposals []OrderProposal, decisions []reconcile.RelationOrderDecision) ([]SequenceRole, error) {
	pending := make(map[sequenceKey]bool)
	for _, decision := range decisions {
		if decision.RequiresMutation() {
			pending[sequenceKey{decision.ClassID(), decision.SequenceID()}] = true
		}
	}
	roles := make([]SequenceRole, len(proposals))
	seen := make(map[sequenceKey]bool)
	for i, proposal := range proposals {
		capability := proposal.Admission.Capability()
		edit := proposal.Edit
		key := sequenceKey{edit.Original().ClassID(), edit.Original().SequenceID()}
		projection, admitted := capability.NativeSequence(key.sequence)
		if seen[key] || !admitted || key.class != capability.ClassID() || edit.Projection() != projection ||
			proposal.Document.Target() != proposal.Admission.Target() || proposal.Document.Scope() != capability.Scope() ||
			proposal.Document.AggregateRoot() != projection.Destination() {
			return nil, fmt.Errorf("duplicate or unbound order sequence %q", key.sequence)
		}
		seen[key] = true
		_, ordered := edit.Constraint()
		change := pending[key]
		delete(pending, key)
		if !ordered && (!proposal.Admission.RetiresWithoutOrder() || change) {
			return nil, fmt.Errorf("order sequence %q lacks its constraint", key.sequence)
		}
		switch {
		case ordered && proposal.Admission.ComposesOrder() && c.HasMember(proposal.Document):
			roles[i] = SharedCheck
			if change && edit.Changed() {
				roles[i] = SharedWrite
			}
		case change || edit.Changed():
			roles[i] = IndependentWrite
		default:
			roles[i] = IndependentCheck
		}
	}
	if len(pending) != 0 {
		return nil, fmt.Errorf("extension order mutation has no assessed sequence")
	}
	return roles, nil
}
