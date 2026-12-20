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

	var uses []homeUse
	for _, claim := range registry.ClaimsForOwner(owner) {
		uses = append(uses, homeUse{record: claim})
	}
	for _, pending := range state.PendingCarrierInstalls() {
		if pending.Owner().Equal(owner) {
			uses = append(uses, homeUse{record: pending})
		}
	}
	for _, pending := range state.PendingCarrierRemovals() {
		claim := pending.Claim()
		if claim.Owner().Equal(owner) {
			sibling, _ := claim.Identity().Carrier().Source().MarketplaceSelector()
			uses = append(uses, homeUse{record: claim, removingFrom: sibling.Marketplace()})
		}
	}
	return checkHomeRefresh(selected, home, marketplace.Marketplace(), owner, state.UnfinishedCodexPlugins(owner), uses)
}

type homeUse struct {
	record       locatedAcquisition
	removingFrom string
}

// A pending removal can constrain a different plugin in the same marketplace.
// Only records at the selected home have that effect.
func checkHomeRefresh(selected durablecarrier.ManagedCarrierIdentity, home pathauthority.Reference, marketplace string, owner stateauthority.Authority, unfinished durable.UnfinishedCodexPlugins, uses []homeUse) (string, error) {
	for _, use := range uses {
		record := use.record
		identity := record.Identity()
		if record.QualifiesAt(home) {
			if use.removingFrom == marketplace {
				return "leave the plugin to be removed undeclared and run daem apply at its recorded home, or exclude it with unmanage and then use release to keep it installed", fmt.Errorf("Codex marketplace %q has an unfinished removal at %q (%s)", marketplace, home.Locator(), identity.RelationSubject())
			}
			continue
		}
		if identity.RelationSubject() != selected.RelationSubject() {
			continue
		}
		if !record.CodexHome().IsZero() {
			return "select the recorded Codex home before retrying", fmt.Errorf("Codex refresh cannot use home %q for %s (recorded home: %q)", home.Locator(), identity.RelationSubject(), record.CodexHome().Locator())
		}

		cause := fmt.Errorf("no original Codex home was recorded for %s", identity.RelationSubject())
		var manifestHint string
		if !record.Owner().ExactEqual(owner) {
			manifestHint = fmt.Sprintf("use --manifest %q for this record; ", record.Owner().ManifestPath())
		}
		if unfinished.Overlaps(identity) {
			return manifestHint + "unfinished plugin work prevents recording the original home; to give up management without removing the plugin, exclude it with unmanage and then use release", cause
		}
		return manifestHint + "preview daem attach extension <id> --original-home <path> --dry-run, then rerun without --dry-run to confirm. To give up management instead, exclude the extension with unmanage and then use release", cause
	}
	return "", nil
}
