package setting

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// HookProposal describes the script inputs a single handler can accept.
// A prepared or new asset can need acceptance even if its command is unchanged.
type HookProposal struct {
	Inputs           durable.HookInputs
	VerifiedAddition bool
	PendingAsset     bool
}

type HookProposals map[topology.SubjectID]HookProposal

// Bind script changes before checking control: accepting a script can turn
// a no-op into a State write. A sibling edit does not refresh a retained handler.
func (proposals HookProposals) bind(p *Projection, selected reconcile.SelectedProjections) {
	if _, hook := aggregate.HookPlacementForCodec(p.Contract.CodecContractID()); !hook || p.Kind == reconcile.AggregateBlocked || p.Kind == "" {
		return
	}
	history := make(map[topology.SubjectID]durable.HookInputs, len(p.Previous))
	for _, row := range p.Previous {
		history[row.Subject()] = row.HookInputs()
	}
	for j := range p.Subjects {
		delta := &p.Subjects[j]
		previous, recorded := history[delta.Subject]
		if recorded {
			delta.HookInputs = &previous
		}
		proposed, found := proposals[delta.Subject]
		if !found || !selected.Includes(delta.Subject) || delta.Kind == reconcile.AggregateRemove {
			continue
		}
		if delta.Kind == reconcile.AggregateNoOp {
			if selected.Restricted() || !proposed.VerifiedAddition && !proposed.PendingAsset {
				continue
			}
			if !previous.Equal(proposed.Inputs) {
				delta.Kind, delta.Reason = reconcile.AggregateRecord, reconcile.ReasonStateStale
				if p.Kind == reconcile.AggregateNoOp {
					p.Kind, p.Reason = reconcile.AggregateRecord, reconcile.ReasonStateStale
				}
			}
		}
		delta.HookInputs = &proposed.Inputs
	}
}
