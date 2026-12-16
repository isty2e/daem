package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/effect/execute/delegate"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/execute/managementrelease"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	"github.com/isty2e/daem/internal/effect/execute/registrysettlement"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/workflow/readiness"
	"github.com/isty2e/daem/internal/workflow/workspacecleanup"
)

type ExecuteOptions struct {
	NativeFilesystem               mutationfs.Store
	RecoveryCleanupFilesystem      mutationfs.Store
	ExecuteEvents                  executionevent.Sink
	RelationObservations           *relationobserve.Batch
	HostRouteExecutor              subprocess.CommandExecutor
	HostRouteObserver              HostRouteObserver
	CarrierRemovalAdapter          executehostroute.RemovalAdapter
	CarrierRemovalObserver         CarrierRemovalObserver
	CarrierRemovalBaselineObserver CarrierRemovalBaselineObserver
	DelegateExecutor               delegate.Executor
	RelationOrderRiskAuthorizer    RelationOrderRiskAuthorizer
	ResolveNewConflicts            ConflictAuthorizer
	PlanWasDisclosed               bool
}

type executeDependencies struct {
	recoveryProvenancePreflight recoveryProvenancePreflight
	reserveForwardEffects       func(
		recoverygate.EffectAuthority,
		operationplan.EffectStructure,
		operationplan.Demand,
	) (*recoverygate.ForwardEffectAuthority, error)
}

func ExecuteWithOptions(
	ctx context.Context,
	prepared *PreparedWrite,
	options ExecuteOptions,
) (CommandResult, error) {
	return executeWithDependencies(ctx, prepared, options, executeDependencies{})
}

func executeWithDependencies(
	ctx context.Context,
	prepared *PreparedWrite,
	options ExecuteOptions,
	dependencies executeDependencies,
) (result CommandResult, returnErr error) {
	defer func() {
		if returnErr != nil && result.CarrierHandoffProgress != nil {
			result.CarrierHandoffProgress.Complete = false
		}
	}()
	execution, err := prepared.beginExecution()
	if err != nil {
		return CommandResult{}, err
	}
	defer func() {
		if err := errors.Join(closeCommandPlan(&execution.planned), execution.request.sourceCache.Close()); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()

	planned := execution.planned
	cleanupSteps := slices.Clone(planned.result.RecoveryCleanup)
	for index := range cleanupSteps {
		cleanupSteps[index].Outcome = workspacecleanup.NotAttempted
	}
	var handoffProgress *CarrierHandoffProgress
	var handoffPlan reconcile.Result
	var continuationConflicts *applyContinuationConflicts
	if _, present := planned.assessment.Reconciliation.CarrierHandoff(); present {
		handoffProgress = &CarrierHandoffProgress{}
		handoffPlan = planned.result.Reconciliation.Clone()
	}
	var releaseProgress managementrelease.Progress
	approvedReleases := planned.result.PathReleases
	approvedScripts := planned.result.ScriptChanges
	original := planned.assessment
	initialDeferrals := len(planned.result.DeferredOutputs)
	approvedCarriers := planned.result.CarrierReleases
	remainderAttempted := false
	uncompensatedEffectsAttempted := false
	disclose := func(planned commandPlan) CommandResult {
		result := cloneCommandResult(planned.result)
		result.PathReleaseProgress = releaseProgress
		result.ScriptChanges = approvedScripts
		result.PathReleases = nil
		result.CarrierReleases = nil
		if releaseProgress.Settled() {
			result.PathReleases = slices.Clone(approvedReleases)
			result.CarrierReleases = slices.Clone(approvedCarriers)
			result.ActionCount += len(approvedReleases) + len(approvedCarriers)
		}
		if continuationConflicts != nil && len(continuationConflicts.approved) > len(result.DeferredOutputs) {
			result.DeferredOutputs = slices.Clone(continuationConflicts.approved)
		}
		if len(result.DeferredOutputs) > initialDeferrals {
			if selection, e := deferOutputProjections(result.DeferredOutputs[initialDeferrals:]); e == nil {
				releases := slices.DeleteFunc(slices.Clone(approvedScripts), func(change reconcile.HookAssetChange) bool { return !change.Release })
				result.ScriptChanges = slices.Concat(releases, original.RemainingScriptChanges(selection))
			}
		}
		result.RecoveryCleanup = slices.Clone(cleanupSteps)
		result.ExecutionAttempted = releaseProgress.Attempted() || remainderAttempted
		result.RemainderAttempted = remainderAttempted
		result.UncompensatedEffectsAttempted = uncompensatedEffectsAttempted
		if handoffProgress != nil {
			result.Reconciliation = handoffPlan.Clone()
			result.CarrierHandoffProgress = cloneCarrierHandoffProgress(handoffProgress)
		}
		return result
	}
	markExecutionAttempted := func() { remainderAttempted = true }
	if planned.assessment.Reconciliation.IsProspective() {
		return disclose(planned), errProspectiveCarrierHandoff
	}
	if err := rejectBlockedCarrierHandoffPlan(planned.assessment.Reconciliation); err != nil {
		return disclose(planned), err
	}
	if ctx == nil {
		return disclose(planned), fmt.Errorf("apply context is required")
	}
	if err := ctx.Err(); err != nil {
		return disclose(planned), err
	}
	visibleFingerprint, err := applyOperationFingerprint(planned, execution.operationContext)
	if err != nil || !execution.operationEvidence.Equal(visibleFingerprint) {
		return disclose(planned), staleApplyError(options.PlanWasDisclosed, err)
	}
	visibleAuthority, err := buildApplyAuthorityEvidence(ctx, planned)
	if err != nil || !execution.authorityEvidence.authorityFingerprint.Equal(visibleAuthority.authorityFingerprint) {
		return disclose(planned), staleApplyError(options.PlanWasDisclosed, err)
	}
	executionGuard := newApplyExecutionGuard(
		execution.declarationRevisions,
		options.PlanWasDisclosed,
	)
	if err := executionGuard.requireDeclarationsCurrent(
		ctx,
		"prepared apply plan",
	); err != nil {
		return disclose(planned), err
	}

	var metadataErr error
	revalidateState := func(ctx context.Context) error {
		return planned.stateAdmission().Revalidate(ctx, planned.context.Paths)
	}
	if planned.cleanup != nil {
		cleanupSteps, err = planned.cleanup.Retire(ctx, options.RecoveryCleanupFilesystem, func(ctx context.Context) error {
			if err := executionGuard.requireDeclarationsCurrent(ctx, "retire approved recovery records"); err != nil {
				return err
			}
			if err := planned.projectRoot.ValidateSelection(planned.context.Paths.ManifestRoot); err != nil {
				return err
			}
			return revalidateState(ctx)
		})
		if err != nil {
			var loss *ownershipobserve.MissingStateRefusal
			if errors.As(err, &loss) && !recoverygate.IsCancellation(err) {
				// A prior cleanup step may have succeeded. Report only fences
				// still observed, without replacing the retirement receipts.
				err = errors.Join(planned.barrier.Validate(ctx), err)
			}
			if errors.Is(err, mutation.StaleSnapshotError{}) {
				err = staleApplyError(options.PlanWasDisclosed, err)
			}
			return disclose(planned), fmt.Errorf("%w: %w", errRecoveryCleanupFailed, err)
		}
	} else {
		if err := planned.barrier.Validate(ctx); err != nil {
			return disclose(planned), staleApplyError(options.PlanWasDisclosed, err)
		}
		if err := revalidateState(ctx); err != nil {
			return disclose(planned), staleApplyError(options.PlanWasDisclosed, err)
		}
		if execution.request.handoff == nil {
			metadataErr = attemptMetadataConversion(ctx, planned)
		}
	}
	if recoverygate.IsCancellation(metadataErr) {
		return disclose(planned), metadataErr
	}
	if err := ctx.Err(); err != nil {
		return disclose(planned), err
	}
	defer func() {
		if metadataErr != nil && recoverygate.IsGlobalMetadataRefusal(returnErr) {
			returnErr = errors.Join(returnErr, fmt.Errorf("automatic metadata conversion: %w", metadataErr))
		}
	}()

	store, err := mutation.NewStore(planned.context.Paths.DataDir)
	if err != nil {
		return disclose(planned), err
	}
	effectPaths, err := planned.context.Paths.WithDataDir(store.DataDir())
	if err != nil {
		return disclose(planned), err
	}
	leases, err := store.Acquire(ctx, execution.authorityEvidence.domains...)
	if err != nil {
		return disclose(planned), err
	}
	defer func() {
		if err := leases.Release(); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()
	if matches, err := leases.DomainsMatchCurrent(ctx); err != nil {
		return disclose(planned), err
	} else if !matches {
		return disclose(planned), staleApplyError(options.PlanWasDisclosed, nil)
	}
	if err := planned.barrier.Validate(ctx); err != nil {
		return disclose(planned), staleApplyError(
			options.PlanWasDisclosed,
			fmt.Errorf("validate planned recovery barrier: %w", err),
		)
	}
	if _, err := projectRootFingerprint(planned); err != nil {
		return disclose(planned), staleApplyError(options.PlanWasDisclosed, err)
	}
	firstEffectRevisions, err := mutation.CaptureRevisionSet(
		ctx,
		execution.authorityEvidence.firstEffectRevisions...,
	)
	if err != nil {
		return disclose(planned), err
	}

	currentInput := cloneCommandInput(execution.request)
	if options.RelationObservations != nil {
		currentInput.RelationObservations = options.RelationObservations
	}
	recheck, err := recheckInitialApply(ctx, execution, currentInput, options, executionGuard)
	if err != nil {
		if recheck.plan.result.ReconciliationReady {
			return disclose(recheck.plan), err
		}
		return disclose(planned), err
	}
	current, currentAuthority, currentInput := recheck.plan, recheck.authority, recheck.request
	defer func() { current.projectRoot = nil; returnErr = errors.Join(returnErr, closeCommandPlan(&current)) }()
	if matches, err := firstEffectRevisions.MatchesCurrent(ctx); err != nil {
		return disclose(current), err
	} else if !matches {
		return disclose(current), staleApplyError(options.PlanWasDisclosed, nil)
	}
	if err := executionGuard.requireDeclarationsCurrent(
		ctx,
		"initial apply revalidation",
	); err != nil {
		return disclose(current), err
	}
	if matches, err := leases.DomainsMatchCurrent(ctx); err != nil {
		return disclose(current), err
	} else if !matches {
		return disclose(current), staleApplyError(options.PlanWasDisclosed, nil)
	}
	if covered, err := leases.CoversPhysicalAuthority(currentAuthority.documentWrites); err != nil || !covered {
		return disclose(current), staleApplyError(options.PlanWasDisclosed, err)
	}

	settleRelease := func() error {
		progress, err := executionGuard.executePathRelease(ctx, current, options.NativeFilesystem, leases, currentAuthority.documentWriteRequests)
		releaseProgress = progress
		uncompensatedEffectsAttempted = uncompensatedEffectsAttempted || progress.Attempted()
		return err
	}
	if currentInput.handoff != nil {
		if currentInput.handoff.release {
			if current.pathRelease != nil {
				err = settleRelease()
			}
			return disclose(current), err
		}
		changed := len(current.assessment.Reconciliation.MutatingDecisions()) != 0
		for _, action := range current.assessment.Reconciliation.CarrierAdoptions() {
			changed = changed || action.StateOnly()
		}
		if !changed {
			return disclose(current), nil
		}
	}

	providerActions, err := prepareMCPProviderPrerequisiteActions(
		current,
		dependencies.recoveryProvenancePreflight,
	)
	if err != nil {
		return disclose(current), err
	}
	carrierRemovalAdapter := options.CarrierRemovalAdapter
	if carrierRemovalAdapter == nil {
		carrierRemovalAdapter = executehostroute.BuildDelegatedRemovalAttempt
	}
	nativeInvocations, err := prepareNativeInvocations(ctx, current, leases, currentAuthority.metadataRequests, carrierRemovalAdapter, options.DelegateExecutor)
	if err != nil {
		return disclose(current), err
	}
	stateDirPlan, err := stateDirEffectPlanFor(current, providerActions)
	if err != nil {
		return disclose(current), err
	}
	structure, demand := stateDirPlan.schedule.full, stateDirPlan.demand
	mixed := current.pathRelease != nil && !demand.Empty()
	var remainderAuthority applyAuthorityEvidence
	if mixed {
		remainderAuthority, err = prepareReleasedRemainder(ctx, current, providerActions, carrierRemovalAdapter)
		if err != nil {
			return disclose(current), err
		}
		structure, demand, err = structure.WithLeadingBarrier("apply/path-release/replan", demand)
		if err != nil {
			return disclose(current), err
		}
	}
	prepareCache := currentInput.sourceCache.Temporary() && stateDirPlan.needsSourceCache
	if prepareCache {
		structure, demand, err = structure.WithLeadingStateDirEstablishment("apply/source-cache", demand)
		if err != nil {
			return disclose(current), err
		}
	}
	reserveForwardEffects := dependencies.reserveForwardEffects
	if reserveForwardEffects == nil {
		reserveForwardEffects = func(
			authority recoverygate.EffectAuthority,
			structure operationplan.EffectStructure,
			demand operationplan.Demand,
		) (*recoverygate.ForwardEffectAuthority, error) {
			return authority.ReserveForwardEffectStructure(structure, demand)
		}
	}
	forwardAuthority, err := reserveForwardEffects(current.barrier, structure, demand)
	if err != nil {
		return disclose(current), err
	}
	var statefileAuthority *statefileEffectAuthority
	if !stateDirPlan.statefile.empty() {
		descendant, takeErr := forwardAuthority.TakeDescendant()
		if takeErr != nil {
			return disclose(current), takeErr
		}
		statefileAuthority, err = newStatefileEffectAuthorityFromReservation(
			stateDirPlan.statefile,
			transactionStatefileEffectReservation{reservation: descendant},
		)
		if err != nil {
			return disclose(current), err
		}
		defer func() {
			if closeErr := statefileAuthority.Close(); closeErr != nil {
				returnErr = errors.Join(returnErr, closeErr)
			}
		}()
	}

	continuationConflicts = newApplyContinuationConflicts(currentInput, options.ResolveNewConflicts)
	if current.pathRelease != nil {
		if matches, err := firstEffectRevisions.MatchesCurrent(ctx); err != nil || !matches {
			return disclose(current), staleApplyError(options.PlanWasDisclosed, err)
		}
		if matches, err := leases.DomainsMatchCurrent(ctx); err != nil || !matches {
			return disclose(current), staleApplyError(options.PlanWasDisclosed, err)
		}
		err = settleRelease()
		if err != nil || !mixed {
			return disclose(current), err
		}
		if !releaseProgress.Retired() {
			return disclose(current), fmt.Errorf("management release did not retire its journal")
		}
		currentInput.RelationObservations = nil
		qualified, remaining, err := requalifyReleasedRemainder(ctx, applyRequalificationInput{
			request: currentInput, operationContext: execution.operationContext, current: current,
			currentAuthority: remainderAuthority, guard: executionGuard, leases: leases,
			validateBarrier: forwardAuthority.Validate, conflicts: continuationConflicts,
		}, stateDirPlan)
		if err != nil {
			return disclose(current), err
		}
		current, currentAuthority, firstEffectRevisions = qualified.plan, qualified.authority, qualified.revisions
		providerActions, stateDirPlan = remaining.providers, remaining.forward
		currentInput = continuationConflicts.applyTo(currentInput)
		continuationConflicts = newApplyContinuationConflicts(currentInput, options.ResolveNewConflicts)
		nativeInvocations, err = prepareNativeInvocations(ctx, current, leases, currentAuthority.metadataRequests, carrierRemovalAdapter, options.DelegateExecutor)
		if err != nil {
			return disclose(current), err
		}
	}

	replanInput := currentInput
	if stateDirPlan.schedule.managedSuffix != nil {
		replanInput.persistenceBudget = physicalwork.NewCaptureBudget(nil)
	}
	delegateReplanInput := currentInput
	if stateDirPlan.schedule.delegateSuffix != nil {
		delegateReplanInput.persistenceBudget = physicalwork.NewCaptureBudget(nil)
	}

	// These revisions describe the world before the first ordinary effect,
	// including any settled release. Later phases retain lease and project-root
	// checks, while direct file mutations add effect-local CAS.
	stateDirBoundaryValidated := false
	revisionsValidated := false
	validatePeerAuthority := func(
		ctx context.Context,
		validateLeases func(context.Context) (bool, error),
	) error {
		if err := executionGuard.requireDeclarationsCurrent(
			ctx,
			"apply effect validation",
		); err != nil {
			return err
		}
		if current.nativePlan != nil {
			if _, err := current.context.SourceEpoch.NativeSources(ctx, current.context.RuntimeEnvironment.ManagedAgentConfigs(), current.context.Selection); err != nil {
				return err
			}
			if err := current.assessment.RecheckKeyRemovals(ctx); err != nil {
				return err
			}
		}
		if !revisionsValidated {
			matches, err := firstEffectRevisions.MatchesCurrent(ctx)
			if err != nil {
				return err
			}
			if !matches {
				return staleApplyError(options.PlanWasDisclosed, nil)
			}
		}
		matches, err := validateLeases(ctx)
		if err != nil {
			return err
		}
		if !matches {
			return staleApplyError(options.PlanWasDisclosed, nil)
		}
		if _, err := projectRootFingerprint(current); err != nil {
			return staleApplyError(options.PlanWasDisclosed, err)
		}
		return nil
	}
	establishStateDir := func(ctx context.Context, validateLeases func(context.Context) (bool, error)) error {
		created, err := forwardAuthority.EnsureStateDirForEffect(
			ctx,
			func(ctx context.Context) error {
				return validatePeerAuthority(ctx, validateLeases)
			},
		)
		if created {
			markExecutionAttempted()
		}
		if err != nil {
			return fmt.Errorf("establish recovery barrier before apply effect: %w", err)
		}
		return nil
	}

	// Payloads can populate the persistent cache before the first journal
	// gate. Keep that gate's revision and recovery checks independent.
	if prepareCache {
		if err := establishStateDir(ctx, leases.DomainsMatchCurrent); err != nil {
			return disclose(current), err
		}
	}

	validateBeforeEffectsWith := func(ctx context.Context, validateLeases func(context.Context) (bool, error)) error {
		if stateDirBoundaryValidated {
			if err := validatePeerAuthority(ctx, validateLeases); err != nil {
				return err
			}
			if err := forwardAuthority.ValidateStateDir(ctx); err != nil {
				return err
			}
			revisionsValidated = true
			return nil
		}
		if err := establishStateDir(ctx, validateLeases); err != nil {
			return err
		}
		stateDirBoundaryValidated, revisionsValidated = true, true
		return nil
	}
	validateBeforeEffects := func(ctx context.Context, authority mutation.PhysicalAuthoritySet) error {
		return validateBeforeEffectsWith(ctx, func(ctx context.Context) (bool, error) {
			matches, err := leases.MatchCurrentPhysicalRequests(ctx, currentAuthority.documentWriteRequests...)
			if err != nil || !matches {
				return matches, err
			}
			covered, err := leases.CoversPhysicalAuthority(authority)
			if err != nil || !covered {
				return covered, err
			}
			return true, currentAuthority.documentView.RequireProtectionClear()
		})
	}
	validatePhysicalAuthorityRequests := func(ctx context.Context, requests []mutation.PhysicalAuthorityRequest) error {
		return validateBeforeEffectsWith(ctx, func(ctx context.Context) (bool, error) {
			selected := slices.Concat(requests, currentAuthority.documentWriteRequests)
			matches, err := leases.MatchCurrentPhysicalRequests(ctx, selected...)
			if err != nil || !matches {
				return matches, err
			}
			return true, currentAuthority.documentView.RequireProtectionClear()
		})
	}
	validateCompensationAuthority := func(ctx context.Context) error {
		matches, err := leases.VisibilityAuthorityMatchesCurrent(ctx)
		if err != nil {
			return err
		}
		if !matches {
			return staleApplyError(options.PlanWasDisclosed, nil)
		}
		if _, err := projectRootFingerprint(current); err != nil {
			return staleApplyError(options.PlanWasDisclosed, err)
		}
		return nil
	}
	acceptCompensationChanges := func(ctx context.Context) error {
		accepted, err := leases.AcceptVisibilityChanges(ctx)
		if err != nil {
			return err
		}
		if !accepted {
			return staleApplyError(options.PlanWasDisclosed, nil)
		}
		if _, err := projectRootFingerprint(current); err != nil {
			return staleApplyError(options.PlanWasDisclosed, err)
		}
		return nil
	}
	acceptVisibilityChanges := func(ctx context.Context) error {
		if err := acceptCompensationChanges(ctx); err != nil {
			return err
		}
		return executionGuard.requireDeclarationsCurrent(
			ctx,
			"apply visibility acceptance",
		)
	}

	hostRouteObserver := options.HostRouteObserver
	if hostRouteObserver == nil && !current.context.RelationObservationsExplicit {
		hostRouteObserver = passiveHostRouteObserver(
			current.context.Paths,
			current.context.Lockfile,
			current.context.Selection,
		)
	}
	carrierRemovalObserver := options.CarrierRemovalObserver
	if carrierRemovalObserver == nil {
		carrierRemovalObserver = passiveCarrierRemovalObserver(current.context.Paths)
	}
	carrierRemovalBaselineObserver := options.CarrierRemovalBaselineObserver
	if carrierRemovalBaselineObserver == nil {
		carrierRemovalBaselineObserver = passiveCarrierRemovalBaselineObserver(current.context.Paths)
	}
	physicalStateCodec, err := current.context.PersistenceEpoch.PhysicalStateCodec(statefile.DefaultPhysicalCodec())
	if err != nil {
		return disclose(current), err
	}
	ownerReference, err := statefile.SelectStatefileReference(physicalStateCodec.StatefileReference(), current.assessment.OwnerReference)
	if err != nil {
		return disclose(current), fmt.Errorf("select carrier-owner lookup evidence: %w", err)
	}
	executionOptions := runOptions{
		physicalStateCodec:             physicalStateCodec,
		ownerReferences:                []pathauthority.Reference{ownerReference},
		ExecuteEvents:                  options.ExecuteEvents,
		HostRouteExecutor:              options.HostRouteExecutor,
		HostRouteObserver:              hostRouteObserver,
		CarrierRemovalAdapter:          carrierRemovalAdapter,
		CarrierRemovalObserver:         carrierRemovalObserver,
		CarrierRemovalBaselineObserver: carrierRemovalBaselineObserver,
		DelegateExecutor:               options.DelegateExecutor,
		RelationOrderRiskAuthorizer:    options.RelationOrderRiskAuthorizer,
		orderRiskBaseline: newRelationOrderRiskBaseline(
			planned.assessment.Reconciliation.RelationOrders(),
		),
		executionGuard:                    executionGuard,
		validateBeforeEffects:             validateBeforeEffects,
		validatePhysicalAuthorityRequests: validatePhysicalAuthorityRequests,
		validateRecoveryBarrier:           forwardAuthority.Validate,
		validateStateDir: func(ctx context.Context) error {
			return forwardAuthority.ValidateStateDir(ctx)
		},
		statefileAuthority:            statefileAuthority,
		applyEffectPlan:               &stateDirPlan.schedule.effectPlan,
		preparedContinuation:          stateDirPlan.schedule.continuation,
		currentContinuation:           stateDirPlan.schedule.continuation,
		requireContinuation:           true,
		acceptVisibilityChanges:       acceptVisibilityChanges,
		validateCompensationAuthority: validateCompensationAuthority,
		acceptCompensationChanges:     acceptCompensationChanges,
		projectRoot:                   planned.projectRoot,
		markExecutionAttempted:        markExecutionAttempted,
		recoveryProvenancePreflight:   dependencies.recoveryProvenancePreflight,
	}

	var providerPhase providerPhaseExecution
	var handoffPhase carrierHandoffPhaseResult
	handoffFailed, providerFailed := false, false
	runHandoffs := func(ctx context.Context) error {
		if _, present := current.assessment.Reconciliation.CarrierHandoff(); !present {
			return nil
		}
		phaseOptions := executionOptions
		phaseOptions.markExecutionAttempted = func() {
			uncompensatedEffectsAttempted = true
			markExecutionAttempted()
		}
		phase, phaseErr := runCarrierHandoffPrerequisite(ctx, applyRequalificationInput{
			request: currentInput, operationContext: execution.operationContext,
			current: current, currentAuthority: currentAuthority, originalOwnership: planned.assessment.Ownership,
			schedule: stateDirPlan.schedule, guard: executionGuard, leases: leases, validateBarrier: forwardAuthority.Validate,
			conflicts: continuationConflicts,
		}, providerActions, stateDirPlan, phaseOptions)
		expectation, _ := current.assessment.Reconciliation.CarrierHandoff()
		*handoffProgress = carrierHandoffProgressFor(phase, expectation.Handoffs().Retirements(), phaseErr == nil && phase.settled, phaseErr)
		handoffPhase = phase
		handoffFailed = phaseErr != nil
		if phaseErr != nil {
			return phaseErr
		}
		current, currentAuthority, firstEffectRevisions = phase.qualified.plan, phase.qualified.authority, phase.qualified.revisions
		stateDirBoundaryValidated, revisionsValidated = false, false
		currentInput = continuationConflicts.applyTo(currentInput)
		currentInput.conflictDiscovery = fixedDeferrals
		currentInput.selectedProjections = current.context.SelectedProjections
		executionOptions.currentContinuation = phase.schedule.continuation
		if current.nativePlan == nil {
			executionOptions.preparedContinuation = phase.schedule.continuation
		}
		executionOptions.applyEffectPlan = &phase.schedule.effectPlan
		return nil
	}
	if current.nativePlan != nil {
		native, err := nativePrefixApplyInputFor(current)
		if err != nil {
			return disclose(current), err
		}
		if options.NativeFilesystem != nil {
			native.ApplyInput.Filesystem = options.NativeFilesystem
		}
		executionOptions.nativeInput = &native
		executionOptions.journalStateCodec = current.nativePlan.stateCodec
		executionOptions.physicalStateCodec = current.nativePlan.statefileCodec
		executionOptions.nativeInvocations = nativeInvocations
		if !current.nativePlan.opaque {
			executionOptions.nativeOrderChecks = current.nativePlan.orders
		}
		if current.nativePlan.opaque {
			originalOwnership := current.assessment.Ownership
			requalificationInput := func() applyRequalificationInput {
				return applyRequalificationInput{
					request: replanInput, operationContext: execution.operationContext,
					current: current, currentAuthority: currentAuthority,
					originalOwnership: originalOwnership, schedule: stateDirPlan.schedule,
					guard: executionGuard, leases: leases, validateBarrier: forwardAuthority.Validate,
					stateDirBoundaryValidated: stateDirBoundaryValidated,
				}
			}
			prefixRegistry := native.Registry
			var prerequisiteSettlement *registrysettlement.PersistenceSnapshot
			prefixRegistryScope, err := native.Documents.Evidence().RegistryScope()
			if err != nil {
				return disclose(current), err
			}
			executionOptions.afterNativeCore = func(ctx context.Context, applied nativeoperation.ApplyResult) (_ readiness.Assessment, _ applyContinuationPlan, returnErr error) {
				if !applied.ExecutionAttempted {
					return current.assessment, stateDirPlan.schedule.continuation, nil
				}
				qualification := requalificationInput()
				qualification.conflicts = continuationConflicts
				updated, remainder, err := requalifyApplyPlan(ctx, qualification, requalificationAfterNativePrefix, func(ctx context.Context, candidate *commandPlan) (requalifiedNativePrefix, error) {
					refreshed := *candidate
					fresh, err := nativeBeforeDelegateInput(refreshed)
					if err != nil {
						return requalifiedNativePrefix{}, err
					}
					settled, present := applied.NativeSettlement()
					if !present {
						return requalifiedNativePrefix{}, fmt.Errorf("native prefix has no observed settlement")
					}
					continuationConflicts.recordSettlement(native.Preparation)
					if matches, err := settled.Matches(refreshed.assessment.CurrentState, fresh.Registry); err != nil || !matches {
						return requalifiedNativePrefix{}, staleApplyError(options.PlanWasDisclosed, err)
					}

					if requiresCarrierHandoffPhase(refreshed.assessment.Reconciliation) {
						// The selected suffix is conditional on retirement; its live
						// binding is checked by the handoff requalification below.
					} else if stateDirPlan.schedule.managedSuffix != nil {
						if _, err := continuationConflicts.bind(stateDirPlan.schedule.managedSuffix, fresh, refreshed); err != nil {
							return requalifiedNativePrefix{}, staleApplyError(options.PlanWasDisclosed, err)
						}
					} else {
						gates, err := nativeoperation.MaximumNativeForwardEffectValidationCount(fresh)
						if err != nil || gates != 0 {
							return requalifiedNativePrefix{}, staleApplyError(options.PlanWasDisclosed, err)
						}
					}
					selected, err := continuationConflicts.selection(refreshed)
					if err != nil {
						return requalifiedNativePrefix{}, err
					}
					var schedule applyForwardEffectSchedule
					if selected.LimitsEffects() {
						schedule, err = bindNativeReservedContinuation(refreshed, providerActions, stateDirPlan)
					} else {
						schedule, err = compileApplyForwardEffectSchedule(refreshed, providerActions, fresh.ApplyInput)
					}
					if err != nil {
						return requalifiedNativePrefix{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					if requiresCarrierHandoffPhase(refreshed.assessment.Reconciliation) {
						if !stateDirPlan.schedule.continuation.equal(schedule.continuation) {
							return requalifiedNativePrefix{}, staleApplyError(options.PlanWasDisclosed, nil)
						}
					} else if err := bindApplyContinuationPlans(refreshed.assessment.Reconciliation, stateDirPlan.schedule.continuation, schedule.continuation); err != nil {
						return requalifiedNativePrefix{}, err
					}
					scope, err := fresh.Documents.Evidence().RegistryScope()
					if err != nil {
						return requalifiedNativePrefix{}, err
					}
					return requalifiedNativePrefix{continuation: schedule.continuation, registry: fresh.Registry, scope: scope}, nil
				})
				if err != nil {
					return readiness.Assessment{}, applyContinuationPlan{}, err
				}
				current, currentAuthority, firstEffectRevisions, stateDirBoundaryValidated, revisionsValidated = updated.plan, updated.authority, updated.revisions, updated.stateDirBoundaryValidated, false
				prefixRegistry, prefixRegistryScope = remainder.registry, remainder.scope
				return current.assessment, remainder.continuation, nil
			}
			if stateDirPlan.schedule.managedSuffix != nil {
				executionOptions.afterHostRoutes = func(ctx context.Context, state durable.Snapshot, claims durablecarrier.GlobalCarrierClaims) (_ nativeSegmentResult, returnErr error) {
					qualification := requalificationInput()
					qualification.conflicts = continuationConflicts
					updated, remainder, err := requalifyApplyPlan(ctx, qualification, requalificationAfterHostRoutes, func(ctx context.Context, candidate *commandPlan) (requalifiedNativeSuffix, error) {
						refreshed := *candidate
						if !refreshed.assessment.CurrentState.Equal(state) || !refreshed.assessment.GlobalCarrierClaims.Equal(claims) {
							return requalifiedNativeSuffix{}, staleApplyError(options.PlanWasDisclosed, nil)
						}
						input, err := nativeBeforeDelegateInput(refreshed)
						if err != nil {
							return requalifiedNativeSuffix{}, err
						}
						if matches, err := prefixRegistryScope.Matches(prefixRegistry, input.Registry); err != nil || !matches {
							return requalifiedNativeSuffix{}, staleApplyError(options.PlanWasDisclosed, err)
						}
						plan, err := continuationConflicts.bind(stateDirPlan.schedule.managedSuffix, input, refreshed)
						if err != nil {
							return requalifiedNativeSuffix{}, staleApplyError(options.PlanWasDisclosed, err)
						}
						return requalifiedNativeSuffix{input: input, plan: plan}, nil
					})
					if err != nil {
						return nativeSegmentResult{}, err
					}
					current, currentAuthority, firstEffectRevisions, stateDirBoundaryValidated, revisionsValidated = updated.plan, updated.authority, updated.revisions, updated.stateDirBoundaryValidated, false
					reconciliation := current.assessment.Reconciliation
					input, plan := remainder.input, remainder.plan
					if options.NativeFilesystem != nil {
						input.Filesystem = options.NativeFilesystem
					}
					// Exact classes also need fresh qualification; journal mutations
					// alone do not cover the final order checks.
					orders := current.nativePlan.orders
					if nativeDelegatesScheduled(reconciliation.Delegates()) {
						orders = nil
					}
					segment, err := executeNativeOrderedSegment(ctx, current.context.Paths, current.context.RuntimeEnvironment, current.context.Lockfile, current.context.Selection, reconciliation, input, plan, orders, executionOptions)
					if err == nil && segment.applied.ExecutionAttempted {
						settled, present := segment.applied.NativeSettlement()
						if !present {
							return segment, fmt.Errorf("native prerequisites have no observed settlement")
						}
						prerequisiteSettlement = &settled
						continuationConflicts.recordSettlement(input.Preparation)
					}
					return segment, err
				}
			}
			if stateDirPlan.schedule.delegateSuffix != nil {
				for _, order := range current.nativePlan.orders {
					executionOptions.deferredNativeOrders = append(executionOptions.deferredNativeOrders, selectedOrderSequenceKey(order))
				}
				executionOptions.afterDelegates = func(ctx context.Context, state durable.Snapshot, claims durablecarrier.GlobalCarrierClaims) (nativeSegmentResult, error) {
					qualification := requalificationInput()
					qualification.request = delegateReplanInput
					qualification.conflicts = continuationConflicts
					updated, remainder, err := requalifyApplyPlan(ctx, qualification, requalificationAfterDelegates, func(ctx context.Context, candidate *commandPlan) (requalifiedNativeSuffix, error) {
						if !candidate.assessment.CurrentState.Equal(state) || !candidate.assessment.GlobalCarrierClaims.Equal(claims) {
							return requalifiedNativeSuffix{}, staleApplyError(options.PlanWasDisclosed, nil)
						}
						input, err := nativeApplyInputFor(*candidate)
						if err != nil {
							return requalifiedNativeSuffix{}, err
						}
						matches, err := prefixRegistryScope.Matches(prefixRegistry, input.Registry)
						if prerequisiteSettlement != nil {
							matches, err = prerequisiteSettlement.MatchesRegistry(input.Registry)
						}
						if err != nil || !matches {
							return requalifiedNativeSuffix{}, staleApplyError(options.PlanWasDisclosed, err)
						}
						plan, err := continuationConflicts.bind(stateDirPlan.schedule.delegateSuffix, input, *candidate)
						return requalifiedNativeSuffix{input: input, plan: plan}, err
					})
					if err != nil {
						return nativeSegmentResult{}, err
					}
					current, currentAuthority, firstEffectRevisions, stateDirBoundaryValidated, revisionsValidated = updated.plan, updated.authority, updated.revisions, updated.stateDirBoundaryValidated, false
					reconciliation := current.assessment.Reconciliation
					input := remainder.input
					if options.NativeFilesystem != nil {
						input.Filesystem = options.NativeFilesystem
					}
					phaseOptions := executionOptions
					phaseOptions.deferredNativeOrders = nil
					return executeNativeOrderedSegment(ctx, current.context.Paths, current.context.RuntimeEnvironment, current.context.Lockfile, current.context.Selection, reconciliation, input, remainder.plan, current.nativePlan.orders, phaseOptions)
				}
			}
			executionOptions.afterNativeProviders = func(ctx context.Context, state durable.Snapshot, claims durablecarrier.GlobalCarrierClaims, stable mutation.OperationFingerprint) (_ applyContinuationPlan, returnErr error) {
				qualification := requalificationInput()
				qualification.conflicts = continuationConflicts
				updated, continuation, err := requalifyApplyPlan(ctx, qualification, requalificationAfterProviders, func(ctx context.Context, refreshed *commandPlan) (applyContinuationPlan, error) {
					if !refreshed.assessment.CurrentState.Equal(state) || !refreshed.assessment.GlobalCarrierClaims.Equal(claims) {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, nil)
					}
					if err := requireStableNativeProviderRemainder(current, refreshed, execution.operationContext, stable); err != nil {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					if err := prepareNativeInvocationRemainder(ctx, refreshed); err != nil {
						return applyContinuationPlan{}, err
					}
					prefix, err := nativePrefixApplyInputFor(*refreshed)
					if err != nil {
						return applyContinuationPlan{}, err
					}
					if gates, err := nativeoperation.MaximumNativeForwardEffectValidationCount(prefix); err != nil || gates != 0 {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					fresh, err := nativeBeforeDelegateInput(*refreshed)
					if err != nil {
						return applyContinuationPlan{}, err
					}
					if matches, err := prefixRegistryScope.Matches(prefixRegistry, fresh.Registry); err != nil || !matches {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					if stateDirPlan.schedule.managedSuffix != nil {
						if _, err := continuationConflicts.bind(stateDirPlan.schedule.managedSuffix, fresh, *refreshed); err != nil {
							return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
						}
					} else if gates, err := nativeoperation.MaximumNativeForwardEffectValidationCount(fresh); err != nil || gates != 0 {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					selected, err := continuationConflicts.selection(*refreshed)
					if err != nil {
						return applyContinuationPlan{}, err
					}
					var schedule applyForwardEffectSchedule
					if selected.LimitsEffects() {
						schedule, err = bindNativeReservedContinuation(*refreshed, providerActions, stateDirPlan)
					} else {
						schedule, err = equivalentProviderFinalSchedule(stateDirPlan.schedule.finalBinding(), *refreshed, providerActions)
					}
					if err != nil {
						return applyContinuationPlan{}, staleApplyError(options.PlanWasDisclosed, err)
					}
					return schedule.continuation, nil
				})
				if err != nil {
					return applyContinuationPlan{}, err
				}
				current, currentAuthority, firstEffectRevisions, stateDirBoundaryValidated, revisionsValidated = updated.plan, updated.authority, updated.revisions, updated.stateDirBoundaryValidated, false
				return continuation, nil
			}
		}
	}
	if _, present := current.assessment.Reconciliation.CarrierHandoff(); present {
		if executionOptions.afterNativeCore != nil {
			afterPrefix := executionOptions.afterNativeCore
			executionOptions.afterNativeCore = func(ctx context.Context, applied nativeoperation.ApplyResult) (readiness.Assessment, applyContinuationPlan, error) {
				_, continuation, err := afterPrefix(ctx, applied)
				if err != nil {
					return readiness.Assessment{}, applyContinuationPlan{}, err
				}
				if err := runHandoffs(ctx); err != nil {
					return readiness.Assessment{}, applyContinuationPlan{}, err
				}
				if handoffPhase.settled {
					continuation = handoffPhase.schedule.continuation
				}
				return current.assessment, continuation, nil
			}
		} else if err := runHandoffs(ctx); err != nil {
			current.result.HostRouteAttempts = handoffPhase.retired.HostRouteAttempts
			current.result.ActionCount += handoffPhase.retired.ActionCount
			current.result.StatefilePath = handoffPhase.retired.StatePath
			return disclose(current), err
		}
	}
	runProviders := func(ctx context.Context, phaseOptions runOptions) (providerPhaseExecution, error) {
		reserved := stateDirPlan
		if handoffPhase.settled {
			reserved.schedule = handoffPhase.schedule
		}
		phase, err := runMCPProviderPrerequisitePhase(
			ctx,
			&current,
			providerActions,
			reserved,
			currentInput,
			execution,
			currentAuthority,
			effectPaths,
			store,
			leases,
			firstEffectRevisions,
			executionGuard,
			phaseOptions,
			options.ResolveNewConflicts,
			options.PlanWasDisclosed,
		)
		providerFailed = err != nil
		return phase, err
	}
	if executionOptions.afterNativeProviders != nil && len(providerActions) != 0 {
		afterPrefix := executionOptions.afterNativeCore
		executionOptions.afterNativeCore = func(ctx context.Context, applied nativeoperation.ApplyResult) (readiness.Assessment, applyContinuationPlan, error) {
			_, continuation, prefixErr := afterPrefix(ctx, applied)
			if prefixErr != nil {
				return readiness.Assessment{}, applyContinuationPlan{}, prefixErr
			}
			phaseOptions := executionOptions
			phaseOptions.currentContinuation = continuation
			phase, phaseErr := runProviders(ctx, phaseOptions)
			providerPhase = phase
			uncompensatedEffectsAttempted = uncompensatedEffectsAttempted || phase.uncompensatedEffectsAttempted
			return current.assessment, phase.currentContinuation, phaseErr
		}
	} else {
		providerPhase, err = runProviders(ctx, executionOptions)
	}
	uncompensatedEffectsAttempted = uncompensatedEffectsAttempted || providerPhase.uncompensatedEffectsAttempted
	if err != nil {
		if providerPhase.approvedReport != nil {
			current.result = *providerPhase.approvedReport
		}
		current.result.HostRouteAttempts = append(handoffPhase.retired.HostRouteAttempts, providerPhase.attempts...)
		current.result.ActionCount += handoffPhase.retired.ActionCount
		if handoffProgress != nil {
			current.result.StatefilePath = current.assessment.StatePath
		}
		return disclose(current), err
	}
	if providerPhase.rebound {
		leases = providerPhase.leases
		currentAuthority = providerPhase.authorityEvidence
		firstEffectRevisions = providerPhase.firstEffectRevisions
		stateDirBoundaryValidated, revisionsValidated = false, false
		executionOptions.currentContinuation = providerPhase.currentContinuation
		if schedule := providerPhase.narrowedSchedule; schedule != nil {
			executionOptions.applyEffectPlan = &schedule.effectPlan
			executionOptions.preparedContinuation = schedule.continuation
		}
	}

	runResult, err := runWithOptions(
		ctx,
		effectPaths,
		current.context.RuntimeEnvironment,
		current.context.Lockfile,
		current.context.Selection,
		current.assessment,
		executionOptions,
	)
	runResult.ActionCount += handoffPhase.retired.ActionCount
	prerequisiteAttempts := append(handoffPhase.retired.HostRouteAttempts, providerPhase.attempts...)
	runResult.HostRouteAttempts = append(prerequisiteAttempts, runResult.HostRouteAttempts...)
	current.result.CarrierRecordRetirements = runResult.CarrierRecordRetirements
	if err != nil && handoffFailed && handoffPhase.retired.StatePath != "" {
		// The native callback may fail after committing newer state/registry.
		// Preserve that actual successor rather than the native prefix baseline.
		runResult.State, runResult.GlobalCarrierClaims = handoffPhase.retired.State, handoffPhase.retired.GlobalCarrierClaims
		runResult.StatePath = handoffPhase.retired.StatePath
	}
	if err != nil && providerFailed && handoffPhase.settled {
		runResult.State, runResult.GlobalCarrierClaims = providerPhase.state, providerPhase.claims
		runResult.StatePath = current.assessment.StatePath
	}
	if nativeInvocations != nil {
		current.result.PermissionProtection = ownershipobserve.ObservePendingProtections(context.WithoutCancel(ctx), current.context.Paths)
	}
	if err != nil {
		current.result.DelegateAttempts = runResult.DelegateAttempts
		current.result.RelationOrderResults = runResult.RelationOrderResults
		if runResult.ReconciliationUpdated {
			current.result.Reconciliation = runResult.Reconciliation
		}
		current.result.HostRouteAttempts = runResult.HostRouteAttempts
		committedAdoptions, _, adoptionErr := committedCarrierAdoptionClaims(
			current.assessment.Reconciliation.CarrierAdoptions(),
			runResult.State,
			runResult.GlobalCarrierClaims,
			err,
		)
		current.result.CarrierAdoptionResults = committedAdoptions
		if runResult.ActionCount != 0 {
			current.result.ActionCount = runResult.ActionCount
		}
		if runResult.StatePath != "" {
			current.result.StatefilePath = runResult.StatePath
		}
		return disclose(current), errors.Join(err, adoptionErr)
	}

	carrierAdoptionResults, err := finalizedCarrierAdoptionClaims(
		current.assessment.Reconciliation.CarrierAdoptions(),
		runResult.State,
		runResult.GlobalCarrierClaims,
	)
	if err != nil {
		return disclose(current), fmt.Errorf("resolve finalized carrier adoption claims: %w", err)
	}
	current.result.ActionCount = runResult.ActionCount
	current.result.StatefilePath = runResult.StatePath
	current.result.DelegateAttempts = runResult.DelegateAttempts
	current.result.RelationOrderResults = runResult.RelationOrderResults
	if runResult.ReconciliationUpdated {
		current.result.Reconciliation = runResult.Reconciliation
	}
	current.result.HostRouteAttempts = runResult.HostRouteAttempts
	current.result.CarrierAdoptionResults = carrierAdoptionResults
	if handoffProgress != nil {
		handoffProgress.Complete = true
	}
	return disclose(current), nil
}

func staleApplyError(disclosed bool, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	if recoverygate.IsBarrierRefusal(cause) {
		return cause
	}
	var stale error = mutation.StaleSnapshotError{}
	if disclosed {
		stale = mutation.StalePlanError{}
	}
	return errors.Join(stale, cause)
}

type applyExecutionGuard struct {
	declarationRevisions mutation.RevisionSet
	planWasDisclosed     bool
	valid                bool
}

func newApplyExecutionGuard(
	revisions mutation.RevisionSet,
	planWasDisclosed bool,
) applyExecutionGuard {
	return applyExecutionGuard{
		declarationRevisions: revisions,
		planWasDisclosed:     planWasDisclosed,
		valid:                true,
	}
}

func captureDeclarationRevisions(
	ctx context.Context,
	paths ...string,
) (mutation.RevisionSet, error) {
	return mutation.CaptureBoundedFileRevisionSet(
		ctx,
		declarationartifact.MaximumBytes,
		paths...,
	)
}

func (guard applyExecutionGuard) requireDeclarationsCurrent(
	ctx context.Context,
	phase string,
) error {
	if !guard.valid {
		return fmt.Errorf("apply execution guard is required")
	}
	matches, err := guard.declarationRevisions.MatchesCurrent(ctx)
	if err != nil {
		return err
	}
	if matches {
		return nil
	}
	return staleApplyError(
		guard.planWasDisclosed,
		errors.New(phase+": manifest or selected lockfile changed"),
	)
}

func (guard applyExecutionGuard) requirePlanCurrent(
	ctx context.Context,
	expected mutation.OperationFingerprint,
	actual mutation.OperationFingerprint,
	phase string,
) error {
	if err := guard.requireDeclarationsCurrent(ctx, phase); err != nil {
		return err
	}
	if expected.Equal(actual) {
		return nil
	}
	return staleApplyError(
		guard.planWasDisclosed,
		errors.New(phase+": remaining execution plan changed"),
	)
}

func remainingExecutionFingerprint(
	reconciliation reconcile.Result,
) (mutation.OperationFingerprint, error) {
	relationOrders, err := marshalRemainingExecutionFingerprintProjection(
		relationOrderFingerprintRows(reconciliation.RelationOrders()),
	)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	delegateActions, err := marshalRemainingExecutionFingerprintProjection(
		delegateFingerprintRows(reconciliation.Delegates()),
	)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return operationplan.RemainingApplyOperationFingerprint(operationplan.RemainingApplyIdentityInput{
		RelationOrders:  relationOrders,
		DelegateActions: delegateActions,
	})
}

func marshalRemainingExecutionFingerprintProjection[T any](value T) (json.RawMessage, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("fingerprint remaining apply execution: %w", err)
	}
	return json.RawMessage(payload), nil
}
