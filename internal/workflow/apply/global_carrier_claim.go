package apply

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/effect/execute"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/workflow/codexhome"
)

func isGlobalCarrierPromotionCandidate(
	current durable.Snapshot,
	action reconciliation.RelationAction,
) bool {
	if action.CarrierIdentity().ClaimStore() != durablecarrier.ClaimStoreGlobalRegistry {
		return false
	}
	_, _, matched := effectpreparation.MatchPendingCarrierInstallCompletion(
		current,
		action,
	)
	return matched
}

func commitPreparedGlobalCarrierPromotions(
	ctx context.Context,
	paths daempaths.Paths,
	current durable.Snapshot,
	registry durablecarrier.GlobalCarrierClaims,
	options runOptions,
	execution *applyContinuationExecution,
) (durable.Snapshot, durablecarrier.GlobalCarrierClaims, error) {
	for _, route := range options.currentContinuation.finalRoutePlan.routes {
		if !route.work.Promotion {
			continue
		}
		correlation, present := route.action.Correlation()
		if !present {
			return current, registry, fmt.Errorf("exact correlation is required")
		}
		promotion, err := matchGlobalCarrierPromotion(current, registry, route.action, correlation)
		if err != nil {
			return current, registry, err
		}
		if promotion != nil {
			current, registry, err = promotion.commit(ctx, paths, current, registry, options, execution, route.ref)
			if err != nil {
				return current, registry, err
			}
		}
	}
	return current, registry, nil
}

type globalCarrierPromotion struct {
	pending durablecarrier.PendingCarrierInstall
	claim   durablecarrier.ManagedCarrierClaim
}

func matchGlobalCarrierPromotion(
	current durable.Snapshot,
	registry durablecarrier.GlobalCarrierClaims,
	action reconciliation.RelationAction,
	observation observerelation.CorrelationResult,
) (*globalCarrierPromotion, error) {
	if action.CarrierIdentity().ClaimStore() != durablecarrier.ClaimStoreGlobalRegistry {
		return nil, nil
	}
	pending, matched := effectpreparation.MatchPendingCarrierInstall(current, action)
	if !matched {
		return nil, nil
	}
	claim, err := durablecarrier.ClaimAfterObservedInstall(pending, observation, registry.Claims())
	if err != nil {
		return nil, fmt.Errorf("promote observed global carrier claim: %w", err)
	}
	return &globalCarrierPromotion{pending: pending, claim: claim}, nil
}

// The registry commits first. A later failure must retain that successor and
// leave pending state intact until the statefile commit succeeds.
func (promotion *globalCarrierPromotion) commit(
	ctx context.Context,
	paths daempaths.Paths,
	current durable.Snapshot,
	registry durablecarrier.GlobalCarrierClaims,
	options runOptions,
	execution *applyContinuationExecution,
	ref string,
) (durable.Snapshot, durablecarrier.GlobalCarrierClaims, error) {
	if ctx == nil {
		return current, registry, fmt.Errorf("global carrier settlement context is required")
	}
	step := func(suffix string, kind operationplan.EffectStepKind, run func() error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if execution == nil {
			return run()
		}
		return execution.call(ref+suffix, kind, run)
	}
	validateRoot := func() error { return validateHostRouteProjectRoot(options, paths.ManifestRoot) }
	validateState := func() error { return options.statefileAuthority.Validate(ctx) }
	accept := func(what string) error {
		if options.acceptVisibilityChanges == nil {
			return fmt.Errorf("global carrier promotion %s acceptance is required", what)
		}
		return options.acceptVisibilityChanges(ctx)
	}
	if err := step("/declarations-before-registry", operationplan.EffectStepObservation, func() error {
		return options.executionGuard.requireDeclarationsCurrent(ctx, "global carrier promotion before registry persistence")
	}); err != nil {
		return current, registry, err
	}
	if err := step("/project-root-before-registry", operationplan.EffectStepObservation, validateRoot); err != nil {
		return current, registry, err
	}
	if err := step("/statefile/pre-registry/validate", operationplan.EffectStepValidateDescendant, validateState); err != nil {
		return current, registry, err
	}

	err := step("/global-registry", operationplan.EffectStepPersistence, func() error {
		claim := promotion.claim
		if claim.Identity().Planning().Home != "" {
			if _, err := codexhome.RequireCodexHome(ctx, paths, claim.CodexHome()); err != nil {
				return err
			}
		}
		successor, _, err := registry.WithClaim(claim)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		options.markAttempted()
		store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
		if err != nil {
			return err
		}
		observed, err := store.UpsertAllIfCurrent(ctx, registry, []durablecarrier.ManagedCarrierClaim{claim}, options.ownerReferences...)
		registry, err = globalCarrierClaimsAfterPersistence(registry, successor, observed, err)
		return err
	})
	if err != nil {
		return current, registry, err
	}
	if err := step("/statefile/post-registry/validate", operationplan.EffectStepValidateDescendant, validateState); err != nil {
		return current, registry, err
	}
	if err := step("/registry-visibility", operationplan.EffectStepObservation, func() error { return accept("registry") }); err != nil {
		return current, registry, err
	}

	var next durable.Snapshot
	err = step("/statefile/project-claim/publish", operationplan.EffectStepPublishDescendant, func() error {
		entry, err := options.statefileAuthority.EntryForCommit()
		if err != nil {
			return err
		}
		next, err = execute.CommitConvergedGlobalCarrierClaims(
			ctx, storagecommit.Adapter{}, entry, current, registry, promotion.pending, options.physicalStateCodec,
		)
		return err
	})
	if err != nil {
		return current, registry, err
	}
	if err := step("/statefile/post-claim/validate", operationplan.EffectStepValidateDescendant, validateState); err != nil {
		return next, registry, err
	}
	if err := step("/statefile-visibility", operationplan.EffectStepObservation, func() error { return accept("statefile") }); err != nil {
		return next, registry, err
	}
	if err := step("/project-root-after-claim", operationplan.EffectStepObservation, validateRoot); err != nil {
		return next, registry, err
	}
	err = step("/declarations-after-claim", operationplan.EffectStepObservation, func() error {
		return options.executionGuard.requireDeclarationsCurrent(ctx, "global carrier promotion after statefile persistence")
	})
	return next, registry, err
}
