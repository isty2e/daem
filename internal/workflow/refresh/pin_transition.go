package refresh

import (
	"context"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
)

func requireNoPendingPinRefresh(ctx context.Context, paths daempaths.Paths, project []durablecarrier.ManagedCarrierClaim, selected durablecarrier.ManagedCarrierIdentity) error {
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return err
	}
	registry, _, err := store.LoadForSelectedAuthority(ctx, paths.StatefilePath, paths.ManifestPath)
	if err != nil {
		return err
	}
	return checkPinRefresh(selected, append(project, registry.Claims()...))
}

// A refresh can touch both scopes, unlike a scoped pin change.
func checkPinRefresh(selected durablecarrier.ManagedCarrierIdentity, claims []durablecarrier.ManagedCarrierClaim) error {
	for _, claim := range claims {
		if claim.RequireStable() != nil && durablecarrier.SharesPiGitRepository(claim.Identity(), selected) {
			return fmt.Errorf("Pi refresh overlaps a pending pin transition; restore its original manifest target and authorize a new apply")
		}
	}
	return nil
}
