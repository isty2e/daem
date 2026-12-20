package execute

import (
	"context"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/execute/claimoperation"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
)

func recoveryIntentClaimGuard(owner stateauthority.Key, plan recovery.Plan, authority *mutationAuthority) hostmutation.RestorationOwnershipGuard {
	var budget rootedpath.PhysicalTraversalBudget
	if authority != nil {
		budget = authority.generalTraversalPhase
	}
	transitions := plan.ClaimTransitions()
	var read func(context.Context) (ownership.Registry, error)
	if reader := authority.rootedOwnershipRegistryOption(); reader != nil {
		removals := journal.ClaimRemovalCandidates(transitions)
		read = func(ctx context.Context) (ownership.Registry, error) {
			registry, err := reader.LoadForClaimRemovals(ctx, removals, physicalwork.MaximumPhysicalPathDepth, budget)
			if err != nil {
				return ownership.Registry{}, err
			}
			return registry.WithCapturedEntries(plan.CapturedEntries()), nil
		}
	}
	return claimoperation.RestorationGuard(owner, transitions, plan.ProvisionalAcquireIntents(), read, budget)
}
