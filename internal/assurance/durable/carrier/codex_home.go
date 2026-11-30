package carrier

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/target"
)

// CodexHomeQualifies requires positive identity at both ends. The locator may
// have a different spelling; qualification does not replace the recorded one.
func CodexHomeQualifies(recorded, observed pathauthority.Reference) bool {
	return !recorded.IsZero() && !observed.IsZero() && recorded.Identity().Equal(observed.Identity())
}

// CodexHome is the recorded home namespace of this claim. A zero reference on
// a Codex record means the original home was not recorded.
func (claim ManagedCarrierClaim) CodexHome() pathauthority.Reference { return claim.codexHome }

// WithCodexHome records a qualified location without replacing a retained one.
// It validates the fact, not permission to attach it to a claim.
func (claim ManagedCarrierClaim) WithCodexHome(home pathauthority.Reference) (ManagedCarrierClaim, error) {
	if home.IsZero() {
		return ManagedCarrierClaim{}, fmt.Errorf("attach Codex claim: home reference is required")
	}
	if !claim.codexHome.IsZero() && !claim.codexHome.Equal(home) {
		return ManagedCarrierClaim{}, fmt.Errorf("cannot replace a recorded Codex claim home")
	}

	claim.codexHome = home
	if err := claim.Validate(); err != nil {
		return ManagedCarrierClaim{}, err
	}
	return claim, nil
}

// CodexHome is the recorded home of the pending attempt, if available.
func (pending PendingCarrierInstall) CodexHome() pathauthority.Reference { return pending.codexHome }

func (pending PendingCarrierInstall) WithCodexHome(home pathauthority.Reference) (PendingCarrierInstall, error) {
	if home.IsZero() {
		return PendingCarrierInstall{}, fmt.Errorf("record pending Codex install: home reference is required")
	}
	if !pending.codexHome.IsZero() && !pending.codexHome.Equal(home) {
		return PendingCarrierInstall{}, fmt.Errorf("cannot replace a pending Codex install home")
	}

	pending.codexHome = home
	if err := pending.Validate(); err != nil {
		return PendingCarrierInstall{}, err
	}
	return pending, nil
}

func validateCodexHome(identity ManagedCarrierIdentity, home pathauthority.Reference) error {
	if home.IsZero() {
		return nil
	}
	if identity.Target() != target.TargetCodex || identity.Scope() != target.ScopeGlobal {
		return fmt.Errorf("only a Codex plugin record can carry a Codex home")
	}
	if err := home.Validate(); err != nil {
		return fmt.Errorf("Codex home: %w", err)
	}
	return nil
}
