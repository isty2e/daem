package claimoperation

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
)

type provisionalRestorationOutputKey struct {
	destination string
	footprint   output.Footprint
}

func RestorationGuard(owner stateauthority.Key, transitions []ownershipmutation.ClaimTransition, intents []ownership.ProvisionalAcquireIntent, read func(context.Context) (ownership.Registry, error), budget rootedpath.PhysicalTraversalBudget) hostmutation.RestorationOwnershipGuard {
	byOutput := make(map[provisionalRestorationOutputKey]ownership.ProvisionalAcquireIntent, len(intents))
	for _, intent := range intents {
		byOutput[provisionalRestorationOutputKey{destination: intent.Destination().String(), footprint: intent.Footprint()}] = intent
	}
	return func(ctx context.Context, action hostmutation.RestorationAction, destination mutationnamespace.Destination, effects recovery.RestorationEffects) error {
		if err := effects.Validate(); err != nil {
			return err
		}
		if err := owner.Validate(); err != nil {
			return err
		}
		if budget == nil {
			return fmt.Errorf("recovery restoration traversal budget is required")
		}
		footprint, err := output.FootprintFromLegacy(output.ContentPath(action.ContentPath))
		if err != nil {
			return fmt.Errorf("provisional recovery action scope: %w", err)
		}
		intent, present := byOutput[provisionalRestorationOutputKey{destination: action.Destination, footprint: footprint}]
		if read == nil {
			return fmt.Errorf("ownership registry is required for recovery host restoration")
		}
		observation, err := mutation.ObserveDirectoryEntryAuthorityBounded(destination.HostPath(), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return err
		}
		registry, err := read(ctx)
		if err != nil {
			return err
		}
		if !present {
			return journalqualification.RequireRestorationEffectsWriteExclusion(owner, registry, observation, effects, action.Scope, transitions)
		}
		if exact, ok := observation.Exact(); ok {
			address, err := ownership.NewManagedAddressFromLegacy(exact, action.ContentPath)
			if err != nil {
				return err
			}
			if err := intent.AdmitAddress(address); err != nil {
				return fmt.Errorf("provisional recovery path authority changed: %w", err)
			}
			claim, conflict, err := registry.AcquisitionConflict(observation, footprint)
			if err != nil {
				return err
			}
			if conflict {
				actual, _ := ownership.PresentClaim(claim)
				return &ownership.StaleClaimError{Address: address, Expected: ownership.NoClaim(), Actual: actual}
			}
			return journalqualification.RequireRestorationEffectsWriteExclusion(owner, registry, observation, effects, action.Scope, transitions)
		}
		provisional, ok := observation.Provisional()
		if !ok || !provisional.Equal(intent.Path()) {
			return fmt.Errorf("provisional recovery path authority changed before rollback")
		}
		return fmt.Errorf("provisional recovery output is no longer exactly visible before rollback")
	}
}
