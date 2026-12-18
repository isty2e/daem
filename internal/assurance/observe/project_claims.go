package observe

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

type projectFootprint struct {
	document  aggregate.DocumentAddress
	footprint output.Footprint
}

// ProjectClaims retains competing claims, not grants. An observed empty set
// differs from a placement whose physical address could not be determined.
type ProjectClaims struct {
	checked map[projectFootprint][]ownership.Claim
}

type projectLocation interface {
	Exact() (pathauthority.Exact, bool)
	Provisional() (pathauthority.Provisional, bool)
}

// Check discounts only local project history qualified for this physical document.
func (p *ProjectClaims) Check(document aggregate.DocumentAddress, footprint output.Footprint, location projectLocation, registry ownership.Registry, local []ownership.Claim) error {
	if document.Scope() != target.ScopeProject {
		return fmt.Errorf("project interference requires a project placement")
	}

	var claims []ownership.Claim
	var err error
	if exact, ok := location.Exact(); ok {
		address, err := ownership.NewManagedAddress(exact, footprint)
		if err != nil {
			return err
		}
		claims, err = registry.Overlapping(address)
		if err != nil {
			return err
		}
	} else if missing, ok := location.Provisional(); ok {
		claims, err = registry.ProvisionalAncestorClaims(missing)
		if err != nil {
			return err
		}
		claims = slices.DeleteFunc(claims, func(claim ownership.Claim) bool {
			return missing.MatchesMissingExact(claim.Address().PathAuthority()) && !claim.Address().Footprint().Overlaps(footprint)
		})
	} else {
		return fmt.Errorf("project interference requires a physical observation")
	}

	if p.checked == nil {
		p.checked = make(map[projectFootprint][]ownership.Claim)
	}
	p.checked[projectFootprint{document, footprint}] = slices.DeleteFunc(claims, func(claim ownership.Claim) bool {
		return slices.ContainsFunc(local, claim.Equal)
	})
	return nil
}

func (p ProjectClaims) Competing(document aggregate.DocumentAddress, footprint output.Footprint) ([]ownership.Claim, bool) {
	claims, checked := p.checked[projectFootprint{document, footprint}]
	return slices.Clone(claims), checked
}
