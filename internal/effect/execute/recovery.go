package execute

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/claimoperation"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"

	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// RecoveryOptions configures workflow-owned validation before and after each
// visibility-changing recovery effect.
type RecoveryOptions struct {
	TreeBaseline                recovery.TreeBaseline
	ValidateBeforeEffects       func(context.Context, mutation.PhysicalAuthoritySet) error
	ValidateVisibilityAuthority func(context.Context) error
	AcceptVisibilityChanges     func(context.Context) error
	ActiveJournalAuthority      journalinventory.ActiveJournalAuthority
	Resolver                    mutationnamespace.Resolver
	Codecs                      aggregate.CodecCatalog
	OwnershipRegistryBinder     ownershipmutation.RootedRegistryBinder
	StateCodec                  durable.SnapshotCodec
	StateReader                 durable.SnapshotReader
	Filesystem                  mutationfs.Store
	reloadPlan                  func(context.Context, journal.PlanLoadOptions) (recovery.Plan, error)
	beforeHostAction            func(int) error
	beforeRetirement            func() error
	afterAuthorityClose         func() error
}

// ExecuteRecoveryPlanWithOptions applies a journal-derived recovery plan after
// invoking the workflow's final authority validation.
func ExecuteRecoveryPlanWithOptions(
	ctx context.Context,
	plan recovery.Plan,
	paths Paths,
	options RecoveryOptions,
) (resultErr error) {
	if ctx == nil {
		return fmt.Errorf("recovery context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if plan.Classification() == recovery.ClassificationBlocked {
		return fmt.Errorf("recovery is blocked")
	}
	options.TreeBaseline = options.TreeBaseline.With(plan.TreeBaseline())
	if options.Resolver == nil {
		return fmt.Errorf("recovery destination resolver is required")
	}
	if options.StateCodec == nil {
		return fmt.Errorf("recovery state codec is required")
	}
	if options.reloadPlan == nil && options.StateReader == nil {
		return fmt.Errorf("recovery state reader is required")
	}
	if options.Filesystem == nil {
		return fmt.Errorf("recovery filesystem is required")
	}
	if err := options.ActiveJournalAuthority.Validate(); err != nil {
		return err
	}
	if options.reloadPlan == nil {
		options.reloadPlan = func(
			ctx context.Context,
			loadOptions journal.PlanLoadOptions,
		) (recovery.Plan, error) {
			return journal.LoadActivePlanWithOptions(
				ctx,
				paths.JournalPaths(),
				loadOptions,
			)
		}
	}
	switch plan.Classification() {
	case recovery.ClassificationCleanBefore, recovery.ClassificationCleanAfter, recovery.ClassificationNeedsRollback, recovery.ClassificationNeedsFinalize:
	default:
		return fmt.Errorf("active recovery classification %q is unsupported", plan.Classification())
	}
	authority, err := newRecoveryMutationAuthority(
		paths,
		plan,
		options.Resolver,
		options.Filesystem,
		options.OwnershipRegistryBinder,
	)
	if err != nil {
		return err
	}
	defer func() {
		closeErr := authority.close()
		if options.afterAuthorityClose != nil {
			closeErr = errors.Join(closeErr, options.afterAuthorityClose())
		}
		resultErr = errors.Join(resultErr, closeErr)
	}()

	if err := authority.bindRecoveryJournal(paths.ManifestRoot, plan.OperationDir()); err != nil {
		return err
	}
	if err := authority.bindRecoveryStatefileSemanticEntry(paths.StatefilePath); err != nil {
		return err
	}
	fingerprint, err := plan.JournalAuthorityFingerprint()
	if err != nil {
		return err
	}
	if err := authority.setJournalExecutionBasis(fingerprint, options.ActiveJournalAuthority); err != nil {
		return err
	}
	if err := authority.validateJournalExecutionBasis(ctx, plan, "before recovery execution"); err != nil {
		return err
	}
	if err := authority.removals.BindPlan(plan); err != nil {
		return fmt.Errorf("bind recovery removal authority: %w", err)
	}
	if err := executeRecoveryPlanEffects(ctx, plan, paths, options, authority); err != nil {
		return err
	}

	if err := authority.validateProjectSelection(paths.ManifestRoot); err != nil {
		return fmt.Errorf("%w; recovery effects committed; recovery journal retained", err)
	}
	gate := recoveryVisibilityGate(options)
	if err := gate.ValidateBefore(ctx); err != nil {
		return fmt.Errorf("%w; recovery effects committed; recovery journal retained", err)
	}
	retirementPlan, err := reloadRecoveryPlanAfterEffects(ctx, plan, options, authority)
	if err != nil {
		return fmt.Errorf("%w; recovery effects committed; recovery journal retained", err)
	}
	if options.beforeRetirement != nil {
		if err := options.beforeRetirement(); err != nil {
			return fmt.Errorf("before recovery journal retirement: %w", err)
		}
	}
	if err := authority.retireActiveJournal(ctx, retirementPlan); err != nil {
		return fmt.Errorf("retire recovery journal: %w", err)
	}
	if err := gate.AcceptAfter(ctx); err != nil {
		return fmt.Errorf("%w; recovery effects committed; recovery journal retired", err)
	}
	if err := authority.validateProjectSelection(paths.ManifestRoot); err != nil {
		return fmt.Errorf("%w; recovery effects committed; recovery journal retired", err)
	}
	return nil
}

func executeRecoveryPlanEffects(ctx context.Context, plan recovery.Plan, paths Paths, options RecoveryOptions, authority *mutationAuthority) error {
	if authority == nil {
		return fmt.Errorf("recovery mutation authority is unavailable")
	}
	if authority.ownershipRegistryBinder == nil {
		authority.ownershipRegistryBinder = options.OwnershipRegistryBinder
	}
	requiresRegistry := plan.RequiresOwnershipSettlement()
	if (requiresRegistry || plan.RequiresHostWriteExclusion()) && authority.ownershipRegistry == nil && authority.ownershipRegistryBinder == nil {
		return fmt.Errorf("recovery ownership registry binder is required")
	}
	if err := requireRecoveryGlobalBindings(authority, plan.GuardedActions()); err != nil {
		return err
	}
	if !authority.control.StatefileBound() {
		if err := authority.bindRecoveryStatefileSemanticEntry(paths.StatefilePath); err != nil {
			return err
		}
	}
	if requiresRegistry {
		if err := authority.bindOwnershipRegistry(paths.OwnershipRegistryPath); err != nil {
			return err
		}
	} else if plan.RequiresHostWriteExclusion() {
		if err := authority.bindOwnershipRegistryRead(paths.OwnershipRegistryPath); err != nil {
			return err
		}
	}
	physicalAuthority, err := authority.physicalAuthority()
	if err != nil {
		return err
	}
	plan, err = recoveryPlanBeforeEffects(ctx, plan, options, physicalAuthority, authority)
	if err != nil {
		return err
	}
	if err := authority.removals.BindPlan(plan); err != nil {
		return fmt.Errorf("bind reloaded recovery removal authority: %w", err)
	}
	if err := authority.prepareActiveJournalRetirement(ctx, paths, plan, options.StateCodec); err != nil {
		return fmt.Errorf("prepare bounded journal retirement: %w", err)
	}

	gate := recoveryVisibilityGate(options)
	switch plan.Classification() {
	case recovery.ClassificationNeedsRollback:
		return executeRecoveryRollbackEffects(ctx, plan, paths, authority, options.beforeHostAction, options.Codecs, gate)
	case recovery.ClassificationCleanBefore, recovery.ClassificationCleanAfter, recovery.ClassificationNeedsFinalize:
	default:
		return fmt.Errorf("unsupported recovery classification %q", plan.Classification())
	}
	if err := authority.control.Reserve(recoverySemanticValidationCount(plan, 0), authority.physicalWorkBudget); err != nil {
		return fmt.Errorf("reserve recovery semantic validation: %w", err)
	}
	if err := authority.physicalWorkBudget.ConcludeScratchCleanupNotApplicable(); err != nil {
		return fmt.Errorf("conclude absent recovery rollback stage: %w", err)
	}
	if err := authority.removals.PrepareCleanup(plan.RemovalIntents()); err != nil {
		return fmt.Errorf("prepare bounded removal cleanup: %w", err)
	}
	err = authority.beginGeneralRecoveryExecution()
	if plan.Classification() != recovery.ClassificationNeedsFinalize {
		return err
	}
	if err != nil {
		return fmt.Errorf("prepare bounded recovery execution: %w", err)
	}

	var registryStore ownershipmutation.RegistryStore
	if requiresRegistry {
		registryStore, err = authority.rootedOwnershipRegistry()
		if err != nil {
			return err
		}
	}
	if err := claimoperation.FinalizeWithAcceptance(ctx, registryStore, plan.ClaimTransitions(), recoveryClaimEffectGate(authority, gate), authority.control.AdmitRegistrySuccessor); err != nil {
		return fmt.Errorf("finalize recovery ownership claims: %w", err)
	}
	return nil
}

func recoverySemanticValidationCount(plan recovery.Plan, hostActionCount int) int {
	count := hostActionCount * 2 // forward attempt plus immediate compensation
	if len(plan.ClaimTransitions()) != 0 {
		count += 2 // pre-convergence validation plus typed successor acceptance
	}
	count += 2                              // stable post-effect reclassification sandwich
	count += len(plan.RemovalIntents()) * 2 // residue promotion plus cleanup
	count++                                 // active-journal retirement commit point
	return count
}

func recoveryClaimEffectGate(
	authority *mutationAuthority,
	gate applyprogram.VisibilityGate,
) applyprogram.VisibilityGate {
	return applyprogram.NewVisibilityGate(
		func(ctx context.Context) error {
			if err := gate.ValidateBefore(ctx); err != nil {
				return err
			}
			return authority.control.Validate(ctx)
		},
		gate.AcceptAfter,
	)
}

func recoveryPlanLoadOptions(
	options RecoveryOptions,
	authority *mutationAuthority,
) journal.PlanLoadOptions {
	return journal.PlanLoadOptions{
		TreeBaseline:      options.TreeBaseline,
		Filesystem:        options.Filesystem,
		RootedCapability:  authority.destinations.JournalCapability,
		Resolver:          authority.destinations.JournalResolver(options.Resolver),
		OwnershipRegistry: authority.rootedOwnershipRegistryOption(),
		Codecs:            options.Codecs,
		StateCodec:        options.StateCodec,
		StateReader:       options.StateReader,
	}
}

func reloadRecoveryPlanAfterEffects(
	ctx context.Context,
	expected recovery.Plan,
	options RecoveryOptions,
	authority *mutationAuthority,
) (recovery.Plan, error) {
	before, err := authority.control.ObserveExecution(ctx)
	if err != nil {
		return recovery.Plan{}, err
	}
	current, err := options.reloadPlan(ctx, recoveryPlanLoadOptions(options, authority))
	if err != nil {
		return recovery.Plan{}, fmt.Errorf("reload recovery plan after effects: %w", err)
	}
	after, err := authority.control.ObserveExecution(ctx)
	if err != nil {
		return recovery.Plan{}, err
	}
	if err := authority.control.ValidatePair(
		before,
		after,
		"before post-effect reclassification",
	); err != nil {
		return recovery.Plan{}, err
	}
	if err := authority.control.ValidateRegistrySuccessor(ctx); err != nil {
		return recovery.Plan{}, err
	}
	if err := authority.validateJournalExecutionBasis(
		ctx,
		current,
		"after recovery effects",
	); err != nil {
		return recovery.Plan{}, err
	}
	if err := requireSameActiveJournal(expected, current, "after effects"); err != nil {
		return recovery.Plan{}, err
	}
	if current.HasErrors() {
		return recovery.Plan{}, fmt.Errorf("recovery is blocked by current evidence")
	}
	switch current.Classification() {
	case recovery.ClassificationCleanBefore, recovery.ClassificationCleanAfter:
		return current, nil
	default:
		return recovery.Plan{}, fmt.Errorf(
			"recovery effects left journal classified as %q",
			current.Classification(),
		)
	}
}

func recoveryPlanBeforeEffects(
	ctx context.Context,
	plan recovery.Plan,
	options RecoveryOptions,
	physicalAuthority mutation.PhysicalAuthoritySet,
	authority *mutationAuthority,
) (recovery.Plan, error) {
	loadOptions := recoveryPlanLoadOptions(options, authority)
	if options.ValidateBeforeEffects != nil {
		if err := options.ValidateBeforeEffects(ctx, physicalAuthority); err != nil {
			return recovery.Plan{}, err
		}
	}
	before, err := authority.control.Observe(
		ctx,
		authority.generalTraversalPhase,
	)
	if err != nil {
		return recovery.Plan{}, err
	}
	current, err := options.reloadPlan(ctx, loadOptions)
	if err != nil {
		return recovery.Plan{}, fmt.Errorf("reload recovery plan before effects: %w", err)
	}
	after, err := authority.control.Observe(
		ctx,
		authority.generalTraversalPhase,
	)
	if err != nil {
		return recovery.Plan{}, err
	}
	if err := authority.control.Establish(before, after); err != nil {
		return recovery.Plan{}, err
	}
	if err := authority.validateJournalExecutionBasis(
		ctx,
		current,
		"before recovery effects",
	); err != nil {
		return recovery.Plan{}, err
	}
	if err := requireSameActiveJournal(plan, current, "before effects"); err != nil {
		return recovery.Plan{}, err
	}
	if current.HasErrors() {
		return recovery.Plan{}, fmt.Errorf("recovery is blocked by current evidence")
	}
	if !plan.SameExecutionAuthority(current) {
		return recovery.Plan{}, fmt.Errorf("recovery execution authority changed before effects")
	}
	return current, nil
}

func requireSameActiveJournal(
	expected recovery.Plan,
	current recovery.Plan,
	phase string,
) error {
	if current.OperationID() != expected.OperationID() ||
		current.OperationDir() != expected.OperationDir() {
		return fmt.Errorf("active recovery operation changed %s", phase)
	}
	expectedJournal, err := expected.JournalAuthorityFingerprint()
	if err != nil {
		return fmt.Errorf("fingerprint expected recovery journal: %w", err)
	}
	currentJournal, err := current.JournalAuthorityFingerprint()
	if err != nil {
		return fmt.Errorf("fingerprint current recovery journal: %w", err)
	}
	if currentJournal != expectedJournal {
		return fmt.Errorf("durable recovery journal changed %s", phase)
	}
	return nil
}

func executeRecoveryRollbackEffects(
	ctx context.Context,
	plan recovery.Plan,
	paths Paths,
	authority *mutationAuthority,
	beforeHostAction func(int) error,
	codecs aggregate.CodecCatalog,
	gate applyprogram.VisibilityGate,
) error {
	hostActions, err := hostmutation.RestorationActionsFor(plan.Actions(), plan.StatefileBefore())
	if err != nil {
		return err
	}
	var writeOwner stateauthority.Key
	if len(hostActions) != 0 {
		writeOwner, err = journalqualification.ObserveRestorationOwner(paths.StatefilePath, authority.generalTraversalPhase)
		if err != nil {
			return err
		}
	}
	if err := authority.control.Reserve(recoverySemanticValidationCount(plan, len(hostActions)), authority.physicalWorkBudget); err != nil {
		return fmt.Errorf("reserve recovery semantic validation: %w", err)
	}
	if authority.capturedRoot == nil {
		if err := authority.captureProjectRoot(paths, nil); err != nil {
			return err
		}
	}
	provenance, err := authority.destinations.ProjectProvenance()
	if err != nil {
		return fmt.Errorf("derive recovery manifest root provenance: %w", err)
	}
	canonicalProvenance, err := recovery.NewRootProvenance(provenance.PhysicalRoot(), provenance.ObjectFingerprint(), provenance.MountFingerprint())
	if err != nil {
		return fmt.Errorf("canonicalize recovery manifest root provenance: %w", err)
	}
	if err := plan.MatchManifestRootProvenance(canonicalProvenance); err != nil {
		return fmt.Errorf("match recovery manifest root authority: %w", err)
	}

	if err := authority.hostBackups().Prepare(ctx, plan.OperationDir(), hostmutation.RestorationBackupRequests(hostActions), authority.journalBasis.ActiveAuthority()); err != nil {
		return fmt.Errorf("prepare bounded recovery backups: %w", err)
	}
	if err := hostmutation.PrepareRecoveryForwardRemovals(ctx, authority.removals, hostActions, codecs); err != nil {
		return fmt.Errorf("prepare bounded recovery removals: %w", err)
	}
	rollback, err := authority.hostMutation().StageRestoration(ctx, authority.physicalWorkBudget, authority.control, authority.hostBackups(), hostActions, codecs)
	if err != nil {
		return err
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := authority.removals.PrepareCleanup(plan.RemovalIntents()); err != nil {
		return errors.Join(fmt.Errorf("prepare bounded removal cleanup: %w", err), rollback.Cleanup(cleanupCtx))
	}
	if err := authority.beginGeneralRecoveryExecution(); err != nil {
		return errors.Join(fmt.Errorf("prepare bounded recovery execution: %w", err), rollback.Cleanup(cleanupCtx))
	}
	var registryStore ownershipmutation.RegistryStore
	if plan.RequiresOwnershipSettlement() {
		registryStore, err = authority.rootedOwnershipRegistry()
		if err != nil {
			return errors.Join(err, rollback.Cleanup(cleanupCtx))
		}
	}

	err = rollback.Execute(ctx, authority.generalExecutionWorkBudget, beforeHostAction, recoveryIntentClaimGuard(writeOwner, plan, authority), gate)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		restoreErr := rollback.Restore(cleanupCtx, authority.generalExecutionWorkBudget, gate)
		return recoveryRollbackFailure(err, restoreErr, rollback.Cleanup(cleanupCtx))
	}

	// Once claim settlement starts, retain the recovered files and journal on failure.
	if err := claimoperation.RollbackToBeforeWithAcceptance(ctx, registryStore, plan.ClaimTransitions(), recoveryClaimEffectGate(authority, gate), authority.control.AdmitRegistrySuccessor); err != nil {
		return errors.Join(fmt.Errorf("rollback recovery ownership claims: %w; recovery journal retained", err), rollback.Cleanup(cleanupCtx))
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(fmt.Errorf("%w; recovery writes committed; recovery journal retained", err), rollback.Cleanup(cleanupCtx))
	}
	if err := rollback.Cleanup(cleanupCtx); err != nil {
		return fmt.Errorf("cleanup recovery rollback stage: %w; recovery journal retained", err)
	}
	return nil
}

func recoveryRollbackFailure(primary error, rollbackErr error, cleanupErr error) error {
	result := primary
	if rollbackErr != nil {
		result = fmt.Errorf("%w; rollback failed: %w", result, applyprogram.RollbackFailure{Cause: rollbackErr})
	}
	if cleanupErr != nil {
		result = errors.Join(
			result,
			fmt.Errorf("cleanup recovery rollback stage: %w; recovery journal retained", cleanupErr),
		)
	}
	return result
}

func recoveryVisibilityGate(options RecoveryOptions) applyprogram.VisibilityGate {
	return applyprogram.NewVisibilityGate(options.ValidateVisibilityAuthority, options.AcceptVisibilityChanges)
}
