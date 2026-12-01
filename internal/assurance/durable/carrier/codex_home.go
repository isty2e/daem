package carrier

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/target"
)

// CodexHome returns the original plugin namespace, if it was recorded.
func (a carrierAcquisition) CodexHome() pathauthority.Reference { return a.codexHome }

// QualifiesAt separates a plugin's recorded management location from current inventory.
func (a carrierAcquisition) QualifiesAt(observed pathauthority.Reference) bool {
	if a.identity.Target() != target.TargetCodex {
		return observed.IsZero()
	}
	return !a.codexHome.IsZero() && !observed.IsZero() && a.codexHome.Identity().Equal(observed.Identity())
}

func (a *carrierAcquisition) acquireAt(observed pathauthority.Reference) error {
	if a.identity.Target() != target.TargetCodex {
		return validateCodexHome(a.identity, observed)
	}
	return a.recordCodexHome(observed)
}

func (a *carrierAcquisition) recordCodexHome(home pathauthority.Reference) error {
	if home.IsZero() {
		return fmt.Errorf("record Codex home: home reference is required")
	}
	if !a.codexHome.IsZero() && !a.codexHome.Equal(home) {
		return fmt.Errorf("cannot replace a recorded Codex home")
	}
	a.codexHome = home
	return nil
}

// WithCodexHome validates the recorded fact, not permission to attach it.
func (claim ManagedCarrierClaim) WithCodexHome(home pathauthority.Reference) (ManagedCarrierClaim, error) {
	if err := claim.recordCodexHome(home); err != nil {
		return ManagedCarrierClaim{}, err
	}
	if err := claim.Validate(); err != nil {
		return ManagedCarrierClaim{}, err
	}
	return claim, nil
}

func (pending PendingCarrierInstall) WithCodexHome(home pathauthority.Reference) (PendingCarrierInstall, error) {
	if err := pending.recordCodexHome(home); err != nil {
		return PendingCarrierInstall{}, err
	}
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
