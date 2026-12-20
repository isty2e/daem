package setting

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Control compares requests with the unchanged registry and local records.
// Coverage explains a prior unit; it never authorizes a write to a new one.
type Control struct {
	Physical   control.Checks
	Placements Placements
	changes    map[topology.SubjectID]*modeDecision
	departures map[topology.SubjectID]fileDeparture
	moves      []reconcile.ConversionMove
}

func NewControl(owner stateauthority.Authority, facts observe.ControlFacts) Control {
	return Control{Physical: control.Checks{Owner: owner, Facts: facts}}
}

type Finding struct {
	Reason  reconcile.ActionReason
	Detail  string
	Covered bool
}

// Overrides preserves an actual lock failure on this unit. A sibling's
// lock failure or an unreadable image cannot hide an established conflict.
// Missing ownership evidence adds nothing if the check itself was prevented.
func (f Finding) Overrides(reason reconcile.ActionReason) bool {
	if f.Reason == "" || reason.IsLockReadinessError() && reason != reconcile.ReasonAggregateLockBlocked {
		return false
	}
	if f.Reason == reconcile.ReasonOwnershipObservationMissing {
		return reason != reconcile.ReasonAggregateLockBlocked && reason != reconcile.ReasonDestinationConflict && reason != reconcile.ReasonMissingLiveObservation
	}
	return true
}

func declarationFor(subject topology.SubjectID, document aggregate.DocumentAddress) topology.SubjectID {
	if id, _, key := topologyprojection.AgentConfigKeyIdentity(subject); key {
		declaration, _ := aggregate.AgentConfigDocumentSubject(id, document.Target(), document.Scope())
		return declaration
	}
	if aggregate.IsAgentConfigDocumentSubject(subject) {
		return subject
	}
	return topology.SubjectID{}
}

// Inspect reports reservations on the actual record once, even if a request
// describes the same configuration at a different granularity.
func (c Control) Inspect(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) Finding {
	return c.assess(subject, document, unit, true, false)
}

// CanCompare requires the record's own registration on shared global paths.
// Another key's registration cannot authorize disclosure.
func (c Control) CanCompare(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) bool {
	if document.Scope() == target.ScopeGlobal && !c.Physical.Facts.History(document, unit).Registered() {
		return false
	}
	return c.Plan(subject, document, unit, false).Reason == ""
}

func (c Control) Plan(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint, changing bool) Finding {
	return c.assess(subject, document, unit, false, changing)
}

func (c Control) assess(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint, inventory, changing bool) Finding {
	if c.Physical.Facts.Unlocated(document) {
		if inventory {
			return Finding{}
		}
		return Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: observe.DocumentAddressUnavailable.Error()}
	}
	declaration := declarationFor(subject, document)
	block := c.Placements.check(subject, document)
	if !inventory && len(block.linked) != 0 {
		refusal := c.Physical.RefusedTransfer(document, unit, declaration, block.linked, block.Detail)
		return Finding{Reason: refusal.Reason, Detail: refusal.Detail}
	}
	finding := c.Physical.Setting(document, unit, declaration, inventory)
	if !inventory && (finding.Reason == "" || finding.Reason == reconcile.ReasonOwnershipObservationMissing) {
		if block.Reason != "" {
			return block.Finding
		}
	}
	if finding.Reason != "" {
		return Finding{Reason: finding.Reason, Detail: finding.Detail}
	}
	history := c.Physical.Facts.History(document, unit)
	if inventory {
		return Finding{Covered: !declaration.IsZero() && c.Physical.Facts.OverlapsConfiguration(document, unit, declaration)}
	}
	change := c.changes[subject]
	if (changing || change != nil) && history.InvalidBaseline {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "document membership differs from its registered claims or bindings"}
	}
	if change != nil {
		// Only the whole file overlaps every key. A refusal on another
		// key prevents this transition without claiming the current key.
		if subject != change.file {
			switch change.block.Reason {
			case reconcile.ReasonOwnershipConflict, reconcile.ReasonOwnershipReserved, reconcile.ReasonOwnershipClaimMissing:
				return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "ownership change requires control of the entire document"}
			}
		}
		return change.block
	}
	return Finding{}
}
