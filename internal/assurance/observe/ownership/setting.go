package ownership

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

// ObserveRelease records both address bases without deciding which one can
// authorize a handoff. A binding can name a different entry from a live claim.
func (result Result) ObserveRelease(evidence *observe.SettingRelease, registry ownership.Registry, doc aggregate.DocumentAddress, unit output.Footprint) error {
	if evidence.Bindings == nil {
		evidence.Bindings = make(map[output.Destination]ownership.DocumentBindingValue)
		evidence.Claims = make(map[pathauthority.Exact][]ownership.Claim)
	}
	destination := doc.AggregateRoot()
	value, checked := evidence.Bindings[destination]
	if !checked {
		if binding, ok := registry.DocumentBinding(result.Owner.Key(), destination); ok {
			var err error
			value, err = ownership.PresentDocumentBinding(binding)
			if err != nil {
				return err
			}
		}
		evidence.Bindings[destination] = value
	}

	collect := func(exact pathauthority.Exact) error {
		if _, checked := evidence.Claims[exact]; checked {
			return nil
		}
		scope, err := ownership.NewDocumentScope([]pathauthority.Exact{exact}, nil)
		if err != nil {
			return err
		}
		claims, err := scope.OwnClaims(registry, result.Owner)
		if err != nil {
			return err
		}
		evidence.Claims[exact] = claims
		return nil
	}
	if binding, ok := value.Get(); ok {
		if err := collect(binding.PathAuthority()); err != nil {
			return err
		}
	}
	if history := result.ControlFacts.History(doc, unit); history.Registered() {
		return collect(history.Registration.PathAuthority())
	}
	return nil
}

// ObserveSetting preserves the full comparison. Global fingerprints also
// encode one representative claim; it is never the source of the comparison.
func ObserveSetting(facts *observe.ControlFacts, lookup observe.SettingLookup) (observe.OwnershipObservation, error) {
	owner := lookup.Owner
	doc, unit, location := lookup.Document, lookup.Unit, lookup.Location
	check, err := Compare(facts, observe.DocumentUnit(doc, unit), location, lookup.Registry)
	if err != nil {
		return observe.OwnershipObservation{}, err
	}
	history := observe.SettingHistory{InvalidBaseline: lookup.InvalidBaseline, RegistrationRequired: lookup.RegistrationRequired}
	if !lookup.Declaration.IsZero() {
		facts.NoteConfiguration(doc, unit, lookup.Declaration)
		history.BindingConflict = lookup.BindingConflict
	}
	claims := check.Claims.Confirmed
	if lookup.RegistrationRequired && !history.BindingConflict {
		for _, claim := range claims {
			if claim.OwnedBy(owner) && claim.State() == ownership.ClaimActive && check.Placement.Matches(claim.Address()) {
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

	return registrationObservation(doc.AggregateRoot(), check)
}

// Compare is the registry adapter for both ordinary paths and settings.
func Compare(facts *observe.ControlFacts, unit observe.ControlUnit, location ownership.PhysicalLocation, registry ownership.Registry) (observe.ClaimCheck, error) {
	placement, err := ownership.NewPlacement(location, unit.Footprint())
	if err != nil {
		return observe.ClaimCheck{}, err
	}
	claims, err := registry.CompareClaims(placement)
	if err != nil {
		return observe.ClaimCheck{}, err
	}
	check := observe.ClaimCheck{Placement: placement, Claims: claims}
	return check, facts.AddCheck(unit, check)
}

// The legacy approval and claim protocol has one slot per global output.
// Blocked intersections never become registration operations.
func registrationObservation(destination output.Destination, check observe.ClaimCheck) (observe.OwnershipObservation, error) {
	unit := check.Placement.Unit()
	value := ownership.NoClaim()
	if len(check.Claims.Confirmed) != 0 {
		value, _ = ownership.PresentClaim(check.Claims.Confirmed[0])
	}
	if address, ok := check.Placement.ExactAddress(); ok {
		return observe.NewExactOwnershipObservation(destination, unit, address, value)
	}
	missing, _ := check.Placement.Provisional()
	return observe.NewProvisionalOwnershipObservation(destination, unit, missing, value)
}
