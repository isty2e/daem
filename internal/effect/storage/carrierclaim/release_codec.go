package carrierclaim

import (
	"encoding/json"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
)

// EncodeReleaseClaimsV28 encodes selected claims in the v28 journal's
// fixed row format, independently of the live registry's envelope.
func EncodeReleaseClaimsV28(release carrier.OwnRelease) (json.RawMessage, error) {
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

// DecodeReleaseClaimsV28 consumes rows from the already bounded journal.
func DecodeReleaseClaimsV28(content json.RawMessage, owner stateauthority.Authority) (carrier.OwnRelease, error) {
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
