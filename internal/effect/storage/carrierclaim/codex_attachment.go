package carrierclaim

import (
	"context"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

// AttachCodexHomeIfCurrent atomically replaces only the selected claims.
func (store Store) AttachCodexHomeIfCurrent(
	ctx context.Context,
	expected durablecarrier.GlobalCarrierClaims,
	claims []durablecarrier.ManagedCarrierClaim,
	home pathauthority.Reference,
) error {
	next, err := expected.WithAttachedCodexHome(claims, home)
	if err != nil {
		return err
	}
	_, err = store.commitSuccessorIfCurrent(ctx, expected, next)
	return err
}
