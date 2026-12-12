package carrier

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
)

// OwnRelease records the exact stable global claims selected for one owner.
// It does not establish that the local release has committed.
type OwnRelease struct {
	owner  stateauthority.Authority
	claims GlobalCarrierClaims
}

func NewOwnRelease(owner stateauthority.Authority, claims []ManagedCarrierClaim) (OwnRelease, error) {
	if err := owner.Validate(); err != nil {
		return OwnRelease{}, err
	}
	if len(claims) == 0 {
		return OwnRelease{}, fmt.Errorf("carrier release requires selected old claims")
	}
	canonical, err := NewGlobalCarrierClaims(claims)
	if err != nil {
		return OwnRelease{}, err
	}
	for _, claim := range canonical.claims {
		if !claim.Owner().Equal(owner) {
			return OwnRelease{}, fmt.Errorf("carrier release includes a different state owner")
		}
		if err := claim.RequireStable(); err != nil {
			return OwnRelease{}, err
		}
	}
	return OwnRelease{owner: owner, claims: canonical}, nil
}

func (release OwnRelease) Owner() stateauthority.Authority { return release.owner }

func (release OwnRelease) Claims() []ManagedCarrierClaim { return release.claims.Claims() }

func (release OwnRelease) Validate() error {
	if len(release.claims.claims) == 0 {
		return fmt.Errorf("carrier release is not initialized")
	}
	return nil
}

// RequireBefore qualifies all selected original facts before a local commit.
func (release OwnRelease) RequireBefore(registry GlobalCarrierClaims) error {
	_, err := release.match(registry, true)
	return err
}

// ApplyAfterCommit removes only the selected exact old claims. Missing rows
// count as settled, but different facts for the same owner relation block.
func (release OwnRelease) ApplyAfterCommit(registry GlobalCarrierClaims) (GlobalCarrierClaims, bool, error) {
	seen, err := release.match(registry, false)
	if err != nil {
		return GlobalCarrierClaims{}, false, err
	}
	if len(seen) == 0 {
		return registry, false, nil
	}
	claims := make([]ManagedCarrierClaim, 0, len(registry.claims)-len(seen))
	for _, claim := range registry.claims {
		if _, remove := seen[claim.FactKey()]; !remove {
			claims = append(claims, claim)
		}
	}
	return GlobalCarrierClaims{claims: claims}, true, nil
}

func (release OwnRelease) match(registry GlobalCarrierClaims, requireAll bool) (map[CarrierFactKey]struct{}, error) {
	if err := release.Validate(); err != nil {
		return nil, err
	}
	selected := make(map[CarrierFactKey]ManagedCarrierClaim, len(release.claims.claims))
	for _, claim := range release.claims.claims {
		selected[claim.FactKey()] = claim
	}
	matched := make(map[CarrierFactKey]struct{}, len(selected))
	for _, current := range registry.claims {
		key := current.FactKey()
		if original, ok := selected[key]; ok {
			if !current.ExactEqual(original) {
				return nil, fmt.Errorf("carrier release conflicts with a retained own relation")
			}
			matched[key] = struct{}{}
		}
	}
	if requireAll && len(matched) != len(selected) {
		return nil, fmt.Errorf("carrier release is missing a selected old claim")
	}
	return matched, nil
}
