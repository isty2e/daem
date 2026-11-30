package carrier

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

// WithAttachedCodexHome replaces the exact unlocated claims in one registry
// successor. It does not authorize an attachment or persist the successor.
func (registry GlobalCarrierClaims) WithAttachedCodexHome(
	claims []ManagedCarrierClaim,
	home pathauthority.Reference,
) (GlobalCarrierClaims, error) {
	if len(claims) == 0 {
		return GlobalCarrierClaims{}, fmt.Errorf("Codex attachment requires at least one claim")
	}
	next, err := registry.RetireClaims(claims)
	if err != nil {
		return GlobalCarrierClaims{}, err
	}

	located := make([]ManagedCarrierClaim, 0, len(claims))
	for _, claim := range claims {
		if !claim.CodexHome().IsZero() {
			return GlobalCarrierClaims{}, fmt.Errorf("Codex attachment cannot replace a recorded home")
		}
		replacement, err := claim.WithCodexHome(home)
		if err != nil {
			return GlobalCarrierClaims{}, err
		}
		located = append(located, replacement)
	}
	next, _, err = next.WithClaims(located)
	return next, err
}
