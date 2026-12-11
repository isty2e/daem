package carrierclaim

import (
	"encoding/json"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
)

// EncodeReleaseClaims encodes selected rows for the containing release
// journal. Its version governs these rows, not the live registry envelope.
func EncodeReleaseClaims(release carrier.OwnRelease) (json.RawMessage, error) {
	if err := release.Validate(); err != nil {
		return nil, err
	}
	claims := release.Claims()
	rows := make([]claimDTO, 0, len(claims))
	for _, claim := range claims {
		rows = append(rows, persistedClaim(claim))
	}
	return json.Marshal(rows)
}

// DecodeReleaseClaims consumes rows from the already bounded journal.
func DecodeReleaseClaims(content json.RawMessage, owner stateauthority.Authority) (carrier.OwnRelease, error) {
	var rows []claimDTO
	if err := decodeRegistryJSON(content, &rows); err != nil {
		return carrier.OwnRelease{}, err
	}
	claims, err := canonicalClaims(rows, true)
	if err != nil {
		return carrier.OwnRelease{}, err
	}
	return carrier.NewOwnRelease(owner, claims.Claims())
}
