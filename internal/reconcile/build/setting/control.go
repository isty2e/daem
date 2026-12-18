package setting

import (
	"fmt"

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

// Control compares requests with the unchanged registry and local records.
// Coverage explains a prior unit; it never authorizes a write to a new one.
type Control struct {
	owner stateauthority.Authority
	facts observe.SettingClaims
}

func NewControl(owner stateauthority.Authority, facts observe.SettingClaims) Control {
	return Control{owner: owner, facts: facts}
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

// Inspect reports reservations on the actual record once, even if a request
// describes the same configuration at a different granularity.
func (c Control) Inspect(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) Finding {
	return c.assess(subject, document, unit, true, false)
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
			if claim.State() == ownership.ClaimActive && record.Registration == observe.ActiveRegistration {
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
	if history.BindingConflict && history.Registration == observe.ActiveRegistration {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "registered setting does not match its document binding"}
	}
	if !prior.IsZero() && prior != declaration {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "configuration record belongs to another declaration"}
	}
	if history.Registration == observe.MissingRegistration {
		return Finding{Reason: reconcile.ReasonOwnershipClaimMissing, Detail: "managed setting has no active registration"}
	}
	if inventory {
		return Finding{Covered: !declaration.IsZero() && c.facts.OverlapsConfiguration(document, unit, declaration)}
	}
	held := c.facts.ConversionHeld(subject)
	if (changing || held) && history.InvalidBaseline {
		return Finding{Reason: reconcile.ReasonOwnershipStateConflict, Detail: "document membership differs from its registered claims or bindings"}
	}
	if held {
		return Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: "changing ownership mode requires a readable document"}
	}
	return Finding{}
}
