// Package control compares physical placements and claims before reconciliation
// decides whether to install, retain or withdraw an output.
package control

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
)

type Checks struct {
	Owner stateauthority.Authority
	Facts observe.ControlFacts
}

type Finding struct {
	Reason reconcile.ActionReason
	Detail string
}

// Stronger preserves the first finding at equal priority.
func (f Finding) Stronger(other Finding) Finding {
	if priority(other.Reason) > priority(f.Reason) {
		return other
	}
	return f
}

func priority(reason reconcile.ActionReason) int {
	switch reason {
	case reconcile.ReasonOwnershipConflict:
		return 5
	case reconcile.ReasonOwnershipReserved:
		return 4
	case reconcile.ReasonOwnershipStateConflict:
		return 3
	case reconcile.ReasonOwnershipClaimMissing:
		return 2
	case reconcile.ReasonOwnershipObservationMissing:
		return 1
	}
	return 0
}

type participant struct {
	unit          observe.ControlUnit
	global        bool
	ordinary      bool
	requiresClaim bool
	declaration   topology.SubjectID
	inventory     bool
	linked        []observe.ControlUnit
}

// Path checks a whole installation. A project record has a baseline but
// cannot account for any registration, including one by this State owner.
func (c Checks) Path(scope target.Scope, destination output.Destination, recorded bool) (Finding, ownership.Claim) {
	return c.assess(participant{
		unit: observe.PathUnit(destination), ordinary: true, global: scope == target.ScopeGlobal,
		requiresClaim: recorded && scope == target.ScopeGlobal,
	})
}

func (c Checks) Setting(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID, inventory bool) Finding {
	history := c.Facts.History(document, unit)
	finding, _ := c.assess(participant{
		unit: observe.DocumentUnit(document, unit), global: document.Scope() == target.ScopeGlobal,
		requiresClaim: history.RegistrationRequired, declaration: declaration, inventory: inventory,
	})
	return finding
}

// RefusedTransfer explains a placement refusal without treating its two
// endpoints as competitors. It can refine a refusal, never authorize work.
func (c Checks) RefusedTransfer(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID, linked []observe.ControlUnit, detail string) Finding {
	history := c.Facts.History(document, unit)
	finding, _ := c.assess(participant{
		unit: observe.DocumentUnit(document, unit), global: document.Scope() == target.ScopeGlobal,
		requiresClaim: history.RegistrationRequired, declaration: declaration, linked: linked,
	})
	if finding.Reason != "" && finding.Reason != reconcile.ReasonOwnershipObservationMissing {
		return finding
	}
	return Finding{reconcile.ReasonDestinationConflict, detail}
}

// A missing document with no proposed installation can only give up a
// retained claim. Compare that claim, not a hypothetical re-creation.
// This basis is never used to authorize access to the file.
func comparisonBasis(current ownership.Placement, history observe.SettingHistory) ownership.Placement {
	if history.AbsentRecordOnly && history.Registered() && !history.BindingConflict && current.Matches(history.Registration) {
		return history.Registration.Placement()
	}
	return current
}

// A registered participant can still have a competitor outside the report.
// Only a new request needs to distinguish a missing record from unknown history.
func (c Checks) attributeClaim(p participant, address ownership.ManagedAddress) Finding {
	if c.Facts.StateMissing {
		return Finding{reconcile.ReasonOwnershipStateConflict, "active registration has no local State file"}
	}
	records, checked := c.Facts.Registrations[address.Footprint()]
	if !checked && !p.requiresClaim {
		return Finding{reconcile.ReasonOwnershipObservationMissing, "local records for the active registration were not checked"}
	}
	unresolved := false
	for _, record := range records {
		if p.requiresClaim && record.Unit == p.unit || slices.Contains(p.linked, record.Unit) {
			continue
		}
		// A route at X competes here even when its binding says Y. A
		// binding at X can explain the claim even when the route moved.
		if record.Current.Matches(address) {
			return Finding{reconcile.ReasonOwnershipConflict, "another managed output uses the requested location"}
		}
		if !record.RequiresBinding || record.Binding.IsZero() {
			unresolved = true
			continue
		}
		path := address.PathAuthority()
		if record.Binding.Equal(path) {
			return Finding{reconcile.ReasonOwnershipConflict, "another configuration is registered at the requested location"}
		}
		if !p.requiresClaim && record.Binding.MayContain(path) && path.MayContain(record.Binding) {
			unresolved = true
		}
	}
	if p.requiresClaim {
		return Finding{}
	}
	if unresolved {
		return Finding{reconcile.ReasonOwnershipObservationMissing, "cannot determine which local State record accounts for the active registration"}
	}
	return Finding{reconcile.ReasonOwnershipStateConflict, "active registration has no matching local State record"}
}

func (c Checks) assess(p participant) (Finding, ownership.Claim) {
	var finding Finding
	var registration ownership.Claim
	if detail := c.Facts.PlacementFailure(p.unit.Destination()); detail != "" {
		return Finding{reconcile.ReasonOwnershipConflict, detail}, registration
	}
	if !p.ordinary && c.Facts.Unlocated(p.unit.Document()) {
		if p.inventory {
			return Finding{}, registration
		}
		return Finding{reconcile.ReasonMissingLiveObservation, observe.DocumentAddressUnavailable.Error()}, registration
	}
	check, checked := c.Facts.CheckFor(p.unit)
	if !checked || (p.global || p.requiresClaim || len(check.Claims.Confirmed) != 0) && c.Owner.IsZero() {
		return Finding{reconcile.ReasonOwnershipObservationMissing, "ownership check at the physical destination is required"}, registration
	}
	doc, unit := p.unit.Document(), p.unit.Footprint()
	history := c.Facts.History(doc, unit)
	prior := c.Facts.Configuration(doc, unit)
	if history.BindingConflict {
		finding = Finding{reconcile.ReasonOwnershipStateConflict, "registered setting does not match its document binding"}
	}
	if !prior.IsZero() && prior != p.declaration {
		finding = Finding{reconcile.ReasonOwnershipConflict, "configuration record belongs to another declaration"}
	}
	basis := comparisonBasis(check.Placement, history)
	uncertain := false
	for _, claim := range check.Claims.Possible {
		if basis.Intersection(claim.Address().Placement()) != ownership.Disjoint {
			uncertain = true
			break
		}
	}
	for _, claim := range check.Claims.Confirmed {
		address := claim.Address()
		other := address.Footprint()
		if claim.OwnedBy(c.Owner) {
			same := !p.declaration.IsZero() && c.Facts.Configuration(doc, other) == p.declaration
			if claim.State() == ownership.ClaimReserved {
				if !p.inventory || !same || other == unit {
					finding = finding.Stronger(Finding{reconcile.ReasonOwnershipReserved, fmt.Sprintf("output is reserved by interrupted operation %q", claim.OperationID())})
				}
				continue
			}
			if slices.ContainsFunc(p.linked, func(other observe.ControlUnit) bool {
				prior := c.Facts.History(other.Document(), other.Footprint())
				return prior.Registration == address && !prior.BindingConflict
			}) {
				continue
			}
			if check.Placement.Matches(address) {
				if history.BindingConflict {
					// An exact claim at the new route cannot repair this record.
					continue
				}
				if p.requiresClaim && (p.ordinary || history.Registration == address) {
					if competitor := c.attributeClaim(p, address); competitor.Reason != "" {
						finding = finding.Stronger(competitor)
						continue
					}
					if _, exact := check.Placement.ExactAddress(); p.ordinary && !exact {
						finding = finding.Stronger(Finding{reconcile.ReasonOwnershipObservationMissing, "an ordinary registration requires exact placement"})
					}
					registration = claim
					continue
				}
				if p.global && !p.requiresClaim {
					finding = finding.Stronger(c.attributeClaim(p, address))
					continue
				}
			}
			if same {
				record := c.Facts.History(doc, other)
				if record.Registration == address && !record.BindingConflict {
					continue
				}
			}
		}
		return Finding{reconcile.ReasonOwnershipConflict, fmt.Sprintf("output overlaps a claim by manifest %q", claim.Owner().ManifestPath())}, ownership.Claim{}
	}
	for peer, relation := range c.Facts.Peers(p.unit) {
		if slices.Contains(p.linked, peer) {
			continue
		}
		// A configuration can change its units. The mode assessment
		// separately checks which contributions may be replaced.
		if !p.declaration.IsZero() && peer.Document() == doc {
			continue
		}
		// A project contribution with no registration can constrain the
		// joint edit, but it does not displace a setting's existing claim.
		record := c.Facts.History(peer.Document(), peer.Footprint())
		if !p.ordinary && peer.Document().Scope() == target.ScopeProject && !record.RegistrationRequired {
			continue
		}
		other, _ := c.Facts.CheckFor(peer)
		// Keep the failed binding on its own record. Another use of the
		// same unit still sees this record's current placement as interference.
		if history.BindingConflict && check.Placement == other.Placement {
			continue
		}
		if relation == ownership.Confirmed {
			return Finding{reconcile.ReasonOwnershipConflict, "multiple outputs resolve to overlapping managed addresses"}, ownership.Claim{}
		}
		if basis.Intersection(comparisonBasis(other.Placement, record)) != ownership.Disjoint {
			uncertain = true
		}
	}
	if uncertain {
		finding = finding.Stronger(Finding{reconcile.ReasonOwnershipObservationMissing, "physical overlap could not be resolved"})
	}
	if p.requiresClaim && registration == (ownership.Claim{}) && len(check.Claims.Possible) == 0 {
		finding = finding.Stronger(Finding{reconcile.ReasonOwnershipClaimMissing, "managed output has no active registration"})
	}
	return finding, registration
}
