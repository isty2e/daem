package apply

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
)

func stateOnlyCarrierClaimAdoptions(
	current durable.Snapshot,
	actions []carrieradoption.Action,
) ([]durablecarrier.ManagedCarrierClaim, []durablecarrier.ManagedCarrierClaim, error) {
	project := make([]durablecarrier.ManagedCarrierClaim, 0, len(actions))
	global := make([]durablecarrier.ManagedCarrierClaim, 0, len(actions))
	for index, action := range actions {
		if err := action.Validate(); err != nil {
			return nil, nil, fmt.Errorf("carrier adoption action[%d]: %w", index, err)
		}
		if !action.StateOnly() {
			continue
		}
		if action.InvokesHostRoute() {
			return nil, nil, fmt.Errorf(
				"carrier adoption action[%d] unexpectedly invokes a host route",
				index,
			)
		}
		claim, present := action.ProposedClaim()
		if !present {
			return nil, nil, fmt.Errorf(
				"carrier adoption action[%d] has no proposed claim",
				index,
			)
		}
		if completedByPendingInstall(current, claim) {
			continue
		}
		if conflictsWithPendingInstall(current, claim) {
			return nil, nil, fmt.Errorf(
				"carrier adoption action[%d] conflicts with pending acquisition",
				index,
			)
		}
		switch claim.Identity().ClaimStore() {
		case durablecarrier.ClaimStoreProjectStatefile:
			project = append(project, claim)
		case durablecarrier.ClaimStoreGlobalRegistry:
			global = append(global, claim)
		default:
			return nil, nil, fmt.Errorf(
				"carrier adoption action[%d] has unsupported scope %q",
				index,
				claim.Identity().Scope(),
			)
		}
	}
	return project, global, nil
}

func finalizedCarrierAdoptionClaims(
	actions []carrieradoption.Action,
	project durable.Snapshot,
	global durablecarrier.GlobalCarrierClaims,
) ([]durablecarrier.ManagedCarrierClaim, error) {
	results, expected, err := committedCarrierAdoptionClaims(actions, project, global, nil)
	if err != nil {
		return nil, err
	}
	if len(results) != expected {
		return nil, fmt.Errorf(
			"carrier adoption finalized %d claims, want exactly %d",
			len(results),
			expected,
		)
	}
	return results, nil
}

func committedCarrierAdoptionClaims(
	actions []carrieradoption.Action,
	project durable.Snapshot,
	global durablecarrier.GlobalCarrierClaims,
	commitErr error,
) ([]durablecarrier.ManagedCarrierClaim, int, error) {
	results := make([]durablecarrier.ManagedCarrierClaim, 0, len(actions))
	expected := 0
	for index, action := range actions {
		if err := action.Validate(); err != nil {
			return nil, 0, fmt.Errorf("carrier adoption action[%d]: %w", index, err)
		}
		if !action.StateOnly() {
			continue
		}
		expected++
		proposed, present := action.ProposedClaim()
		if !present {
			return nil, 0, fmt.Errorf("carrier adoption action[%d] has no proposed claim", index)
		}
		var claims []durablecarrier.ManagedCarrierClaim
		switch proposed.Identity().ClaimStore() {
		case durablecarrier.ClaimStoreProjectStatefile:
			claims = project.ManagedCarrierClaims()
		case durablecarrier.ClaimStoreGlobalRegistry:
			claims = global.Claims()
		default:
			return nil, 0, fmt.Errorf(
				"carrier adoption action[%d] has unsupported scope %q",
				index,
				proposed.Identity().Scope(),
			)
		}
		var matched durablecarrier.ManagedCarrierClaim
		matchCount := 0
		for _, claim := range claims {
			if claim.SameAcquisition(proposed) && !globalCarrierMembershipUnconfirmed(commitErr, claim) {
				matched = claim
				matchCount++
			}
		}
		if matchCount > 1 {
			return nil, 0, fmt.Errorf(
				"carrier adoption action[%d] has %d committed claims, want at most one",
				index,
				matchCount,
			)
		}
		if matchCount == 1 {
			results = append(results, matched)
		}
	}
	return results, expected, nil
}

func completedByPendingInstall(
	current durable.Snapshot,
	claim durablecarrier.ManagedCarrierClaim,
) bool {
	for _, pending := range current.PendingCarrierInstalls() {
		if pending.MatchesClaimAcquisition(claim) {
			return true
		}
	}
	return false
}

func conflictsWithPendingInstall(
	current durable.Snapshot,
	claim durablecarrier.ManagedCarrierClaim,
) bool {
	for _, pending := range current.PendingCarrierInstalls() {
		if pending.Owner().Equal(claim.Owner()) &&
			pending.Identity().RelationSubject() == claim.Identity().RelationSubject() {
			return true
		}
	}
	return false
}

func commitGlobalCarrierAdoptions(
	ctx context.Context,
	paths daempaths.Paths,
	current durablecarrier.GlobalCarrierClaims,
	adoptions []durablecarrier.ManagedCarrierClaim,
	plan globalCarrierSettlementPlan,
	options runOptions,
) (durablecarrier.GlobalCarrierClaims, int, error) {
	registryPath := paths.CarrierClaimRegistryPath
	return executeGlobalCarrierBatchSettlement(
		ctx,
		plan,
		globalCarrierSettlementAdoption,
		registryPath,
		adoptions,
		current,
		guardedGlobalCarrierBatch(ctx, paths, adoptions, options, func() (durablecarrier.GlobalCarrierClaims, int, error) {
			successor, _, err := current.WithClaims(adoptions)
			if err != nil {
				return current, 0, err
			}
			if err := ctx.Err(); err != nil {
				return current, 0, err
			}
			options.markAttempted()
			store, err := carrierclaimstore.New(registryPath)
			if err != nil {
				return current, 0, err
			}
			observed, persistErr := store.UpsertAllIfCurrent(ctx, current, adoptions, options.ownerReferences...)
			next, persistErr := globalCarrierClaimsAfterPersistence(
				current,
				successor,
				observed,
				persistErr,
			)
			if persistErr != nil {
				return next, 0, fmt.Errorf("commit global carrier adoptions: %w", persistErr)
			}
			count := len(next.Claims()) - len(current.Claims())
			if count < 0 {
				return current, 0, fmt.Errorf("global carrier adoption removed retained claims")
			}
			return next, count, nil
		}),
	)
}
