package ownership

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
)

// Intersection distinguishes a known competitor from a location that still
// needs resolution. Neither outcome grants authority.
type Intersection uint8

const (
	Disjoint Intersection = iota
	Possible
	Confirmed
)

func (a ManagedAddress) Intersection(b ManagedAddress) Intersection {
	if !a.MayOverlap(b) {
		return Disjoint
	}
	if a.Overlaps(b) && (a.path.ConfirmsContainment(b.path) || b.path.ConfirmsContainment(a.path)) {
		return Confirmed
	}
	return Possible
}

// IntersectMissing preserves claims below a missing tree. A historical
// match identifies the unit for this check, not the future file's address.
func (a ManagedAddress) IntersectMissing(missing pathauthority.Provisional, unit output.Footprint) Intersection {
	switch {
	case missing.MatchesMissingExact(a.path):
		if a.footprint.Overlaps(unit) {
			return Confirmed
		}
		return Disjoint
	case missing.ConfirmedWithin(a.path):
		return Confirmed
	case missing.CouldOverlap(a.path) || missing.CandidateWithin(a.path):
		return Possible
	default:
		return Disjoint
	}
}

// Placement is a footprint at either an exact or a still provisional entry.
type Placement struct {
	exact   pathauthority.Exact
	unit    output.Footprint
	missing pathauthority.Provisional
}

func (a ManagedAddress) Placement() Placement {
	return Placement{exact: a.path, unit: a.footprint}
}

type PhysicalLocation interface {
	Exact() (pathauthority.Exact, bool)
	Provisional() (pathauthority.Provisional, bool)
}

func NewPlacement(location PhysicalLocation, unit output.Footprint) (Placement, error) {
	if location == nil {
		return Placement{}, fmt.Errorf("ownership comparison requires a physical observation")
	}
	if err := unit.Validate(); err != nil {
		return Placement{}, err
	}
	exact, present := location.Exact()
	missing, provisional := location.Provisional()
	if present == provisional {
		return Placement{}, fmt.Errorf("ownership comparison requires exactly one physical observation")
	}
	if present {
		if err := exact.Validate(); err != nil {
			return Placement{}, err
		}
		return Placement{exact: exact, unit: unit}, nil
	}
	if err := missing.Validate(); err != nil {
		return Placement{}, err
	}
	return Placement{missing: missing, unit: unit}, nil
}

func (p Placement) Unit() output.Footprint { return p.unit }

func (p Placement) ExactAddress() (ManagedAddress, bool) {
	if p.exact.IsZero() {
		return ManagedAddress{}, false
	}
	return ManagedAddress{path: p.exact, footprint: p.unit}, true
}

func (p Placement) Provisional() (pathauthority.Provisional, bool) {
	return p.missing, !p.missing.IsZero()
}

func (p Placement) Matches(address ManagedAddress) bool {
	return p.Unit() == address.Footprint() && p.MatchesLocation(address)
}

// MatchesLocation groups units of one entry without equating their footprints.
func (p Placement) MatchesLocation(address ManagedAddress) bool {
	if !p.missing.IsZero() {
		return p.missing.MatchesMissingExact(address.PathAuthority())
	}
	return !p.exact.IsZero() && p.exact == address.path
}

func (p Placement) Intersection(other Placement) Intersection {
	left, leftExact := p.ExactAddress()
	right, rightExact := other.ExactAddress()
	switch {
	case leftExact && rightExact:
		return left.Intersection(right)
	case leftExact:
		return left.IntersectMissing(other.missing, other.Unit())
	case rightExact:
		return right.IntersectMissing(p.missing, p.Unit())
	case p.missing.Equal(other.missing):
		if p.Unit().Overlaps(other.Unit()) {
			return Confirmed
		}
	case p.missing.CouldOverlapProvisional(other.missing):
		return Possible
	}
	return Disjoint
}

type Intersections struct {
	Confirmed []Claim
	Possible  []Claim
}

// CompareClaims retains all relevant claims in registry order, even when a
// reservation precedes a competing claim.
func (registry Registry) CompareClaims(placement Placement) (Intersections, error) {
	if !registry.initialized || placement == (Placement{}) {
		return Intersections{}, fmt.Errorf("ownership comparison requires a registry and placement")
	}
	var result Intersections
	for _, claim := range registry.claims {
		switch placement.Intersection(claim.Address().Placement()) {
		case Confirmed:
			result.Confirmed = append(result.Confirmed, claim)
		case Possible:
			result.Possible = append(result.Possible, claim)
		}
	}
	return result, nil
}
