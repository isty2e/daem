package setting

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// A ModeChange links the file and every participating key, including a
// widening that lacks consent and a narrowing to no keys.
type ModeChange struct {
	File        topology.SubjectID
	Keys        []topology.SubjectID
	Unavailable bool
}

func (change ModeChange) Includes(selected reconcile.SelectedProjections) bool {
	return selected.Includes(change.File) || slices.ContainsFunc(change.Keys, selected.Includes)
}

// Control compares requests with the unchanged registry and local records.
// Coverage explains a prior unit; it never authorizes a write to a new one.
type Control struct {
	owner   stateauthority.Authority
	changes map[topology.SubjectID]ModeChange
	facts   observe.SettingClaims
}

func NewControl(owner stateauthority.Authority, facts observe.SettingClaims) Control {
	return Control{owner: owner, facts: facts}
}

func (c Control) WithChanges(changes []ModeChange) Control {
	c.changes = make(map[topology.SubjectID]ModeChange)
	for _, change := range changes {
		c.changes[change.File] = change
		for _, key := range change.Keys {
			c.changes[key] = change
		}
	}
	return c
}

func (c Control) Change(subject topology.SubjectID) (ModeChange, bool) {
	change, ok := c.changes[subject]
	return change, ok
}

type Finding struct {
	Reason  reconcile.ActionReason
	Detail  string
	Covered bool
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

// Widen requires the recorded keys to account for the entire document.
// Matching contents cannot release another participant or an alias binding.
func (c Control) Widen(file topology.SubjectID, document aggregate.DocumentAddress, participants observe.NativeDocumentParticipants) Finding {
	if finding := c.Plan(file, document, output.WholePathFootprint(), true); finding.Reason != "" {
		return finding
	}
	change, ok := c.Change(file)
	before := participants.BeforeSubjects()
	if !ok || change.File != file || len(change.Keys) == 0 || len(before) != len(change.Keys) {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "whole adoption must account for every recorded participant"}
	}
	remaining := make(map[topology.SubjectID]bool, len(before))
	for _, key := range before {
		remaining[key] = true
	}
	for _, key := range change.Keys {
		_, path, native := topologyprojection.AgentConfigKeyIdentity(key)
		if !native || !remaining[key] || declarationFor(key, document) != file {
			return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "whole adoption cannot retire another declaration or retarget a key"}
		}
		delete(remaining, key)
		unit, _ := output.NewKeyFootprint(path)
		if c.facts.Configuration(document, unit) != file || !c.facts.History(document, unit).Registered() {
			return Finding{Reason: reconcile.ReasonOwnershipClaimMissing, Detail: "whole adoption requires the recorded registration for each key"}
		}
	}
	for _, binding := range participants.CurrentBindings() {
		if !binding.Owner().Equal(c.owner) || binding.Destination() != document.AggregateRoot() {
			return Finding{Reason: reconcile.ReasonOwnershipConflict, Detail: fmt.Sprintf("whole adoption overlaps a document binding by manifest %q", binding.Owner().ManifestPath())}
		}
	}
	return Finding{}
}

// Inspect reports reservations on the actual record once, even if a request
// describes the same configuration at a different granularity.
func (c Control) Inspect(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) Finding {
	return c.assess(subject, document, unit, true, false)
}

// CanCompare requires the record's own registration on shared global paths.
// Another key's registration cannot authorize disclosure.
func (c Control) CanCompare(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) bool {
	if document.Scope() == target.ScopeGlobal && !c.facts.History(document, unit).Registered() {
		return false
	}
	return c.Plan(subject, document, unit, false).Reason == ""
}

func (c Control) Plan(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint, changing bool) Finding {
	return c.assess(subject, document, unit, false, changing)
}

func (c Control) assess(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint, inventory, changing bool) Finding {
	claims, checked := c.facts.Competing(document, unit)
	if !checked || (document.Scope() == target.ScopeGlobal || len(claims) != 0) && c.owner.IsZero() {
		return Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "setting requires an ownership check at its physical destination"}
	}
	declaration := declarationFor(subject, document)
	if detail := c.facts.PlacementFailure(document, unit, !declaration.IsZero()); detail != "" {
		return Finding{Reason: reconcile.ReasonOwnershipConflict, Detail: detail}
	}
	history := c.facts.History(document, unit)
	prior := c.facts.Configuration(document, unit)
	var reservation *ownership.Claim
	for _, claim := range claims {
		other := claim.Address().Footprint()
		if claim.OwnedBy(c.owner) {
			record := c.facts.History(document, other)
			same := !declaration.IsZero() && c.facts.Configuration(document, other) == declaration
			if claim.State() == ownership.ClaimReserved {
				if inventory && same && other != unit {
					continue
				}
				if reservation == nil {
					reservation = &claim
				}
				continue
			}
			if inventory && c.facts.StateMissing && other == unit && document.Scope() == target.ScopeGlobal && claim.State() == ownership.ClaimActive {
				return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "active registration has no local State file"}
			}
			if claim.State() == ownership.ClaimActive && other == unit && !history.RegistrationRequired &&
				document.Scope() == target.ScopeGlobal && c.facts.MatchesGlobal(document.AggregateRoot(), claim.Address()) {
				return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "active registration has no matching local State record"}
			}
			if claim.State() == ownership.ClaimActive && record.Registration == claim.Address() {
				if other == unit && (same || declaration.IsZero() && prior.IsZero()) {
					continue
				}
				if same && !record.BindingConflict {
					continue
				}
			}
		}
		return Finding{Reason: reconcile.ReasonOwnershipConflict, Detail: fmt.Sprintf("setting overlaps a claim by manifest %q", claim.Owner().ManifestPath())}
	}
	if reservation != nil {
		return Finding{Reason: reconcile.ReasonOwnershipReserved, Detail: fmt.Sprintf("setting is reserved by interrupted operation %q", reservation.OperationID())}
	}
	if history.BindingConflict && history.Registered() {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "registered setting does not match its document binding"}
	}
	if !prior.IsZero() && prior != declaration {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "configuration record belongs to another declaration"}
	}
	if history.RegistrationRequired && !history.Registered() {
		return Finding{Reason: reconcile.ReasonOwnershipClaimMissing, Detail: "managed setting has no active registration"}
	}
	if inventory {
		return Finding{Covered: !declaration.IsZero() && c.facts.OverlapsConfiguration(document, unit, declaration)}
	}
	change, converting := c.Change(subject)
	if (changing || converting) && history.InvalidBaseline {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "document membership differs from its registered claims or bindings"}
	}
	if change.Unavailable {
		return Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: "changing ownership mode requires a readable document"}
	}
	return Finding{}
}
