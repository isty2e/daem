package apply

import (
	"context"
	"errors"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/workflow/codexhome"
)

func globalCarrierClaimsAfterPersistence(
	current durablecarrier.GlobalCarrierClaims,
	successor durablecarrier.GlobalCarrierClaims,
	observed durablecarrier.GlobalCarrierClaims,
	err error,
) (durablecarrier.GlobalCarrierClaims, error) {
	if err == nil {
		return observed, nil
	}
	kind, classified := mutationfs.FailureKindOf(err)
	if classified && (kind == mutationfs.FailureIndeterminateCommit || kind == mutationfs.FailureRetainedResidue) {
		return successor, &unconfirmedGlobalCarrierCommit{before: current, after: successor, cause: err}
	}
	return current, err
}

func requireCodexClaimHomes(ctx context.Context, paths daempaths.Paths, claims []durablecarrier.ManagedCarrierClaim) error {
	var selected pathauthority.Reference
	for _, claim := range claims {
		if claim.Identity().Planning().Home == "" {
			continue
		}
		recorded := claim.CodexHome()
		if selected.IsZero() {
			home, err := codexhome.RequireCodexHome(ctx, paths, recorded)
			if err != nil {
				return err
			}
			selected = home.Reference()
		}
		if !claim.QualifiesAt(selected) {
			return fmt.Errorf("Codex settlement does not qualify its recorded home %q at %q", recorded.Locator(), selected.Locator())
		}
	}
	return nil
}

func settleGlobalCarrierBatch(
	ctx context.Context,
	paths daempaths.Paths,
	current durablecarrier.GlobalCarrierClaims,
	claims []durablecarrier.ManagedCarrierClaim,
	options runOptions,
	persist func() (durablecarrier.GlobalCarrierClaims, int, error),
) (durablecarrier.GlobalCarrierClaims, int, error) {
	if len(claims) == 0 {
		return current, 0, nil
	}
	if ctx == nil {
		return current, 0, fmt.Errorf("global carrier settlement context is required")
	}
	if err := ctx.Err(); err != nil {
		return current, 0, err
	}
	if options.validateBeforeEffects == nil {
		return current, 0, fmt.Errorf("global carrier settlement effect validation is required")
	}
	if err := options.validateBeforeEffects(ctx, mutation.PhysicalAuthoritySet{}); err != nil {
		return current, 0, err
	}
	if err := requireCodexClaimHomes(ctx, paths, claims); err != nil {
		return current, 0, err
	}
	if err := ctx.Err(); err != nil {
		return current, 0, err
	}

	next, count, err := persist()
	if err != nil {
		return next, count, err
	}
	if err := ctx.Err(); err != nil {
		return next, count, err
	}
	if options.validateStateDir == nil || options.acceptVisibilityChanges == nil {
		return next, count, fmt.Errorf("global carrier settlement post-commit validation is required")
	}
	if err := options.validateStateDir(ctx); err != nil {
		return next, count, err
	}
	return next, count, options.acceptVisibilityChanges(ctx)
}

// Keep the recovery successor without treating this publication's membership
// changes as confirmed. Later validation failures do not carry this marker.
// Execution stops at the first failed global publication.
type unconfirmedGlobalCarrierCommit struct {
	before, after durablecarrier.GlobalCarrierClaims
	cause         error
}

func (commit *unconfirmedGlobalCarrierCommit) Error() string { return commit.cause.Error() }

func (commit *unconfirmedGlobalCarrierCommit) Unwrap() error { return commit.cause }

func globalCarrierMembershipUnconfirmed(err error, claim durablecarrier.ManagedCarrierClaim) bool {
	var commit *unconfirmedGlobalCarrierCommit
	if !errors.As(err, &commit) {
		return false
	}
	before, after := false, false
	for _, current := range commit.before.Claims() {
		before = before || current.ExactEqual(claim)
	}
	for _, current := range commit.after.Claims() {
		after = after || current.ExactEqual(claim)
	}
	return before != after
}
