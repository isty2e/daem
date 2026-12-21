package carrierclaim

import (
	"encoding/json"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
)

// EncodeReleaseClaims encodes selected claims in the management-release journal's
// fixed row format, independently of the live registry's envelope.
func EncodeReleaseClaims(release carrier.OwnRelease) (json.RawMessage, error) {
	if err := release.Validate(); err != nil {
		return nil, err
	}
	claims := release.Claims()
	rows := make([]recordedClaimV5, 0, len(claims))
	for _, claim := range claims {
		rows = append(rows, recordedClaimV5From(claim))
	}
	return json.Marshal(rows)
}

// DecodeReleaseClaims consumes rows from the already bounded journal.
func DecodeReleaseClaims(content json.RawMessage, owner stateauthority.Authority) (carrier.OwnRelease, error) {
	var rows []recordedClaimV5
	if err := decodeRegistryJSON(content, &rows); err != nil {
		return carrier.OwnRelease{}, err
	}
	claims, err := canonicalClaimsV5(rows, true)
	if err != nil {
		return carrier.OwnRelease{}, err
	}
	return carrier.NewOwnRelease(owner, claims.Claims())
}
