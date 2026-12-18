package ownership

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/target"
)

// ObserveSetting preserves the full comparison. Global fingerprints also
// encode one representative claim; it is never the source of the comparison.
func ObserveSetting(facts *observe.SettingClaims, lookup observe.SettingLookup) (observe.OwnershipObservation, error) {
	owner := lookup.Owner
	doc, unit, location := lookup.Document, lookup.Unit, lookup.Location
	if err := facts.Check(doc, unit, location, lookup.Registry); err != nil {
		return observe.OwnershipObservation{}, err
	}
	history := observe.SettingHistory{InvalidBaseline: lookup.InvalidBaseline}
	if !lookup.Declaration.IsZero() {
		facts.NoteConfiguration(doc, unit, lookup.Declaration)
		history.BindingConflict = lookup.BindingConflict
	}
	claims, _ := facts.Competing(doc, unit)
	if lookup.RegistrationRequired {
		history.RegistrationRequired = true
		for _, claim := range claims {
			if claim.OwnedBy(owner) && claim.State() == ownership.ClaimActive && claim.Address().Footprint() == unit && location.MatchesRetainedExact(claim.Address().PathAuthority()) {
				if history.Registered() {
					return observe.OwnershipObservation{}, fmt.Errorf("multiple active claims match the recorded setting at %q", doc.AggregateRoot())
				}
				history.Registration = claim.Address()
			}
		}
	}
	facts.Record(doc, unit, history)
	if doc.Scope() != target.ScopeGlobal {
		return observe.OwnershipObservation{}, nil
	}

	value := ownership.NoClaim()
	for i, claim := range claims {
		if i == 0 || !claim.OwnedBy(owner) {
			value, _ = ownership.PresentClaim(claim)
			if !claim.OwnedBy(owner) {
				break
			}
		}
	}
	if exact, ok := location.Exact(); ok {
		address, err := ownership.NewManagedAddress(exact, unit)
		if err != nil {
			return observe.OwnershipObservation{}, err
		}
		return observe.NewExactOwnershipObservation(doc.AggregateRoot(), unit, address, value)
	}
	missing, _ := location.Provisional()
	return observe.NewProvisionalOwnershipObservation(doc.AggregateRoot(), unit, missing, value)
}
