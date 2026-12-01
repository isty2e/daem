package refresh

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
)

type locatedAcquisition interface {
	Owner() stateauthority.Authority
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
) (string, error) {
	const inspectAuthority = "inspect the selected workspace and Codex home before retrying"
	if err := home.Validate(); err != nil {
		return inspectAuthority, fmt.Errorf("refresh requires an observed Codex home: %w", err)
	}
	marketplace, ok := selected.Carrier().Source().MarketplaceSelector()
	if !ok {
		return inspectAuthority, fmt.Errorf("refresh requires a locked Codex marketplace selector")
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return inspectAuthority, err
	}
	registry, owner, err := store.LoadForSelectedAuthority(ctx, paths.StatefilePath, paths.ManifestPath)
	if err != nil {
		return inspectAuthority, err
	}

	checkSelected := func(record locatedAcquisition) (string, error) {
		identity := record.Identity()
		if identity.RelationSubject() != selected.RelationSubject() || record.QualifiesAt(home) {
			return "", nil
		}
		if !record.CodexHome().IsZero() {
			return "select the recorded Codex home before retrying", fmt.Errorf("Codex refresh cannot use home %q for %s (recorded home: %q)", home.Locator(), identity.RelationSubject(), record.CodexHome().Locator())
		}

		cause := fmt.Errorf("no original Codex home was recorded for %s", identity.RelationSubject())
		if !record.Owner().ExactEqual(owner) {
			return "select the manifest that owns the plugin management record", cause
		}
		if state.UnfinishedCodexPlugins(owner).Overlaps(identity) {
			return "unfinished plugin work prevents recording the original home; use daem unmanage extension only to give up management without removing the plugin", cause
		}
		return "no original home was recorded; preview daem attach extension <id> --original-home <path> --dry-run, then rerun without --dry-run to confirm. To give up management instead, use daem unmanage extension", cause
	}
	for _, claim := range registry.ClaimsForOwner(owner) {
		if hint, err := checkSelected(claim); err != nil {
			return hint, err
		}
	}
	for _, pending := range state.PendingCarrierInstalls() {
		if pending.Owner().Equal(owner) {
			if hint, err := checkSelected(pending); err != nil {
				return hint, err
			}
		}
	}
	for _, pending := range state.PendingCarrierRemovals() {
		claim := pending.Claim()
		if !claim.Owner().Equal(owner) {
			continue
		}
		if hint, err := checkSelected(claim); err != nil {
			return hint, err
		}
		if !claim.QualifiesAt(home) {
			continue
		}
		sibling, ok := claim.Identity().Carrier().Source().MarketplaceSelector()
		if ok && sibling.Marketplace() == marketplace.Marketplace() {
			return "finish the pending marketplace plugin removal with daem apply at its recorded home before retrying", fmt.Errorf("Codex marketplace %q has an unfinished removal at %q (%s)", marketplace.Marketplace(), home.Locator(), claim.Identity().RelationSubject())
		}
	}
	return "", nil
}
