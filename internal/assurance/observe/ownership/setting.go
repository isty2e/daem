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
	if history := result.SettingClaims.History(doc, unit); history.Registered() {
		return collect(history.Registration.PathAuthority())
	}
	return nil
}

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
