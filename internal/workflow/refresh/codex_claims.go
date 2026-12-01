package refresh

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
)

type locatedAcquisition interface {
	Identity() durablecarrier.ManagedCarrierIdentity
	CodexHome() pathauthority.Reference
	QualifiesAt(pathauthority.Reference) bool
}

// qualifyCodexRefresh preserves explicit refresh of external installations
// while preventing it from overriding owned work at an unqualified home.
func qualifyCodexRefresh(
	ctx context.Context,
	paths daempaths.Paths,
	state durable.Snapshot,
	selected durablecarrier.ManagedCarrierIdentity,
	home pathauthority.Reference,
) error {
	if err := home.Validate(); err != nil {
		return fmt.Errorf("refresh requires an observed Codex home: %w", err)
	}
	marketplace, ok := selected.Carrier().Source().MarketplaceSelector()
	if !ok {
		return fmt.Errorf("refresh requires a locked Codex marketplace selector")
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return err
	}
	registry, owner, err := store.LoadForSelectedAuthority(ctx, paths.StatefilePath, paths.ManifestPath)
	if err != nil {
		return err
	}

	checkSelected := func(record locatedAcquisition) error {
		identity := record.Identity()
		if identity.RelationSubject() != selected.RelationSubject() || record.QualifiesAt(home) {
			return nil
		}
		location := record.CodexHome().Locator()
		if record.CodexHome().IsZero() {
			location = "not recorded"
		}
		return fmt.Errorf("Codex refresh cannot use the selected home %q for %s (recorded home: %q)", home.Locator(), identity.RelationSubject(), location)
	}
	for _, claim := range registry.ClaimsForOwner(owner) {
		if err := checkSelected(claim); err != nil {
			return err
		}
	}
	for _, pending := range state.PendingCarrierInstalls() {
		if pending.Owner().Equal(owner) {
			if err := checkSelected(pending); err != nil {
				return err
			}
		}
	}
	for _, pending := range state.PendingCarrierRemovals() {
		claim := pending.Claim()
		if !claim.Owner().Equal(owner) {
			continue
		}
		if err := checkSelected(claim); err != nil {
			return err
		}
		if !claim.QualifiesAt(home) {
			continue
		}
		sibling, ok := claim.Identity().Carrier().Source().MarketplaceSelector()
		if ok && sibling.Marketplace() == marketplace.Marketplace() {
			return fmt.Errorf("Codex marketplace %q has an unfinished removal at %q (%s)", marketplace.Marketplace(), home.Locator(), claim.Identity().RelationSubject())
		}
	}
	return nil
}
