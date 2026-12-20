package ownership

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
)

// Overlapping returns every actual claim overlapping address in canonical order.
// A matching first claim is not evidence that a whole request has no blockers.
func (registry Registry) Overlapping(address ManagedAddress) ([]Claim, error) {
	if !registry.initialized {
		return nil, fmt.Errorf("ownership registry is required")
	}
	if err := address.Validate(); err != nil {
		return nil, err
	}
	var result []Claim
	for _, claim := range registry.claims {
		if claim.Address().MayOverlap(address) {
			result = append(result, claim)
		}
	}
	return result, nil
}

// ProvisionalAncestorClaims retains all containing claims without promoting the
// candidate spelling to exact authority.
func (registry Registry) ProvisionalAncestorClaims(candidate pathauthority.Provisional) ([]Claim, error) {
	if !registry.initialized {
		return nil, fmt.Errorf("ownership registry is required")
	}
	if err := candidate.Validate(); err != nil {
		return nil, err
	}

	var result []Claim
	for _, claim := range registry.claims {
		if candidate.CandidateWithin(claim.Address().PathAuthority()) {
			result = append(result, claim)
		}
	}
	return result, nil
}

// RequireWriteExclusion checks a prospective write against the selected
// journal transitions. Registry convergence is evaluated, never published.
// An owner match alone does not cover a claim, even during rollback.
func (registry Registry) RequireWriteExclusion(owner stateauthority.Key, recorded ClaimConvergence, values []ManagedAddress, existence, modes []pathauthority.Exact, missing []pathauthority.Provisional) error {
	if err := owner.Validate(); err != nil {
		return fmt.Errorf("write owner: %w", err)
	}
	if _, _, err := recorded.Apply(registry); err != nil {
		return err
	}
	// Apply checked each independent row against either endpoint, and each
	// document against a complete phase. Only those exact rows are eligible.
	allowed := make(map[ManagedAddress]struct{}, len(recorded.changes))
	for _, change := range recorded.changes {
		allowed[change.address] = struct{}{}
	}
	for _, document := range recorded.documents {
		for _, claim := range document.expected {
			allowed[claim.Address()] = struct{}{}
		}
		for _, claim := range document.target {
			allowed[claim.Address()] = struct{}{}
		}
	}

	for _, address := range values {
		if err := address.Validate(); err != nil {
			return err
		}
		if err := registry.checkWrite(owner, allowed, address.Placement(), false); err != nil {
			return err
		}
	}
	for _, physical := range existence {
		whole, err := NewManagedAddress(physical, output.WholePathFootprint())
		if err != nil {
			return err
		}
		if err := registry.checkWrite(owner, allowed, whole.Placement(), false); err != nil {
			return err
		}
	}
	for _, physical := range modes {
		whole, err := NewManagedAddress(physical, output.WholePathFootprint())
		if err != nil {
			return err
		}
		if err := registry.checkWrite(owner, allowed, whole.Placement(), true); err != nil {
			return err
		}
	}
	for _, candidate := range missing {
		if err := candidate.Validate(); err != nil {
			return err
		}
		if err := registry.checkWrite(owner, allowed, Placement{missing: candidate, unit: output.WholePathFootprint()}, false); err != nil {
			return err
		}
	}
	return nil
}

func (registry Registry) checkWrite(owner stateauthority.Key, allowed map[ManagedAddress]struct{}, p Placement, modeOnly bool) error {
	hits, err := registry.CompareClaims(p)
	if err != nil {
		return err
	}
	var retained Claim
	for _, class := range []struct {
		claims  []Claim
		certain bool
	}{{hits.Confirmed, true}, {hits.Possible, false}} {
		for _, claim := range class.claims {
			address := claim.Address()
			if modeOnly && (!address.WholePath() || !address.PathAuthority().MayContain(p.exact)) {
				continue
			}
			if !class.certain && retained.State() == ClaimActive {
				other := address.PathAuthority()
				existed, captured := registry.captured.pathExisted[claim]
				evidence := pathauthority.SiblingEvidence{
					OtherExistingDepth: registry.existingDepths[other],
					ObservedTogether:   claim.Owner().Key() == owner && registry.captured.pathExisted[retained] && captured,
					OtherExisted:       existed,
				}
				if p.missing.DistinguishesSibling(retained.Address().PathAuthority(), other, evidence) {
					continue
				}
			}
			if claim.Owner().Key() != owner {
				return &ForeignClaimError{Existing: claim}
			}
			if _, ok := allowed[address]; ok && class.certain && p.MatchesLocation(address) {
				// Only the recorded active claim can anchor this comparison.
				// A reservation need never have had a directory entry.
				if !p.missing.IsZero() && claim.State() == ClaimActive {
					retained = claim
				}
				continue
			}
			actual, _ := PresentClaim(claim)
			return &StaleClaimError{Address: address, Expected: NoClaim(), Actual: actual}
		}
	}
	return nil
}

// AcquisitionConflict checks a pending acquisition without treating its intent as a reservation.
func (registry Registry) AcquisitionConflict(location PhysicalLocation, unit output.Footprint) (Claim, bool, error) {
	placement, err := NewPlacement(location, unit)
	if err != nil {
		return Claim{}, false, err
	}
	hits, err := registry.CompareClaims(placement)
	if err != nil {
		return Claim{}, false, err
	}
	if len(hits.Confirmed) > 0 {
		return hits.Confirmed[0], true, nil
	}
	if len(hits.Possible) > 0 {
		return hits.Possible[0], true, nil
	}
	return Claim{}, false, nil
}

// ForeignClaimError identifies the blocker without inventing an exact request
// address for a provisional comparison.
type ForeignClaimError struct {
	Existing Claim
}

func (err *ForeignClaimError) Error() string {
	return fmt.Sprintf("write conflicts with footprint %s at %q owned by state authority %q", addressFootprintLabel(err.Existing.Address()), err.Existing.Address().Path(), err.Existing.Owner().StatefileKey())
}
