package apply

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	assurancehostroute "github.com/isty2e/daem/internal/assurance/hostroute"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/delegate"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	payloadbuild "github.com/isty2e/daem/internal/effect/payload/build"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/subprocess"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

var errProspectiveCarrierHandoff = errors.New("prospective carrier handoff decisions require fresh post-retirement assessment")

var errUnsettledCarrierHandoff = errors.New("carrier source replacement requires its reserved retirement and replan phase")

type runResult struct {
	ActionCount              int
	StatePath                string
	State                    durable.Snapshot
	GlobalCarrierClaims      durablecarrier.GlobalCarrierClaims
	HostRouteAttempts        []durableattempt.HostRouteAttempt
	CarrierRecordRetirements []durablecarrier.ManagedCarrierClaim
	DelegateAttempts         []DelegateAttemptResult
	RelationOrderResults     []RelationOrderExecutionResult
	Reconciliation           reconcile.Result
	ReconciliationUpdated    bool
}

type runOptions struct {
	ExecuteEvents                     executionevent.Sink
	HostRouteExecutor                 subprocess.CommandExecutor
	HostRouteObserver                 HostRouteObserver
	CarrierRemovalAdapter             executehostroute.RemovalAdapter
	CarrierRemovalObserver            CarrierRemovalObserver
	CarrierRemovalBaselineObserver    CarrierRemovalBaselineObserver
	DelegateExecutor                  delegate.Executor
	RelationOrderRiskAuthorizer       RelationOrderRiskAuthorizer
	orderRiskBaseline                 relationOrderRiskBaseline
	nativeOrderResult                 *relationOrderRunResult
	nativeOrderChecks                 []selecteddoc.SelectedDocumentEdit
	deferredNativeOrders              []relationOrderSequenceKey
	executionGuard                    applyExecutionGuard
	validateBeforeEffects             func(context.Context, mutation.PhysicalAuthoritySet) error
	validatePhysicalAuthorityRequests func(context.Context, []mutation.PhysicalAuthorityRequest) error
	validateRecoveryBarrier           func(context.Context) error
	validateStateDir                  func(context.Context) error
	reserveStatefileAuthority         reserveStatefileEffectAuthority
	statefileAuthority                *statefileEffectAuthority
	applyEffectPlan                   *applyprogram.Plan
	nativeInput                       *nativeoperation.NativeApplyInput
	nativeInvocations                 *nativeInvocationProgram
	afterNativeCore                   func(context.Context, nativeoperation.ApplyResult) (readiness.Assessment, applyContinuationPlan, error)
	afterNativeProviders              func(context.Context, durable.Snapshot, durablecarrier.GlobalCarrierClaims, mutation.OperationFingerprint) (applyContinuationPlan, error)
	afterHostRoutes                   func(context.Context, durable.Snapshot, durablecarrier.GlobalCarrierClaims) (nativeSegmentResult, error)
	afterDelegates                    func(context.Context, durable.Snapshot, durablecarrier.GlobalCarrierClaims) (nativeSegmentResult, error)
	journalStateCodec                 durable.SnapshotCodec
	physicalStateCodec                statefile.PhysicalCodec
	ownerReferences                   []pathauthority.Reference
	preparedContinuation              applyContinuationPlan
	currentContinuation               applyContinuationPlan
	requireContinuation               bool
	acceptVisibilityChanges           func(context.Context) error
	validateCompensationAuthority     func(context.Context) error
	acceptCompensationChanges         func(context.Context) error
	projectRoot                       *rootedpath.CapturedRoot
	markExecutionAttempted            func()
	recoveryProvenancePreflight       recoveryProvenancePreflight
}

func (options runOptions) markAttempted() {
	if options.markExecutionAttempted != nil {
		options.markExecutionAttempted()
	}
}

func (options runOptions) journalCodec() durable.SnapshotCodec {
	if options.journalStateCodec != nil {
		return options.journalStateCodec
	}
	return statefile.Codec{}
}

// HostRouteObserver returns a post-attempt observation fact for one host route
// command using exact carrier correlation facts persisted before invocation.
// It must not execute the route itself or treat durable state as current host
// evidence.
type HostRouteObserver func(
	context.Context,
	executehostroute.Command,
	[]durablecarrier.PendingCarrierInstall,
	[]durablecarrier.ManagedCarrierClaim,
) assurancehostroute.ObservationFact

func runWithOptions(
	ctx context.Context,
	paths daempaths.Paths,
	environment desired.Environment,
	locked lock.File,
	selection targetselection.Selection,
	assessment readiness.Assessment,
	options runOptions,
) (result runResult, resultErr error) {
	if assessment.Reconciliation.IsProspective() {
		return runResult{State: assessment.CurrentState, GlobalCarrierClaims: assessment.GlobalCarrierClaims},
			errProspectiveCarrierHandoff
	}
	if requiresCarrierHandoffPhase(assessment.Reconciliation) && (options.nativeInput == nil || options.afterNativeCore == nil) {
		return runResult{State: assessment.CurrentState, GlobalCarrierClaims: assessment.GlobalCarrierClaims}, errUnsettledCarrierHandoff
	}
	if options.nativeInput != nil {
		return runNativeWithOptions(ctx, paths, environment, locked, selection, assessment, options)
	}
	filesystem := storagecommit.Adapter{}
	validateBeforeEffects := options.validateBeforeEffects
	if options.validatePhysicalAuthorityRequests != nil {
		validateBeforeEffects = nil
	}
	if err := execute.RejectUnsupportedActions(assessment.Reconciliation); err != nil {
		return runResult{}, err
	}
	if assessment.CurrentState.ContainsAgentConfig() {
		return runResult{}, effectpreparation.ErrNativeOperationRequired
	}

	managedPathEffects, err := effectpreparation.ManagedPathEffects(assessment.Reconciliation.ManagedPaths())
	if err != nil {
		return runResult{}, err
	}
	aggregateEffects, err := effectpreparation.AggregateEffects(assessment.Reconciliation.Aggregates())
	if err != nil {
		return runResult{}, err
	}
	carrierOwner := assessment.Owner
	projectCarrierRetirements, globalCarrierRetirements, err := stateOnlyCarrierClaimRetirements(
		assessment.Reconciliation.CarrierAbsences(),
	)
	if err != nil {
		return runResult{}, err
	}
	projectCarrierAdoptions, globalCarrierAdoptions, err := stateOnlyCarrierClaimAdoptions(
		assessment.CurrentState,
		assessment.Reconciliation.CarrierAdoptions(),
	)
	if err != nil {
		return runResult{}, err
	}
	if options.requireContinuation {
		if err := bindApplyContinuationPlans(
			assessment.Reconciliation,
			options.preparedContinuation,
			options.currentContinuation,
		); err != nil {
			return runResult{}, err
		}
	}
	statefileAuthority := options.statefileAuthority
	ownedStatefileAuthority := false
	// Scheduled execution has already reserved its statefile demand, including
	// an empty plan. Only legacy execution derives authority here.
	if statefileAuthority == nil && !options.requireContinuation {
		statefilePlan, planErr := statefileEffectPlanFor(
			assessment.CurrentState,
			assessment.Reconciliation,
		)
		if planErr != nil {
			return runResult{}, planErr
		}
		statefileAuthority, planErr = newStatefileEffectAuthority(
			assessment.StatePath,
			statefilePlan,
			options.reserveStatefileAuthority,
		)
		if planErr != nil {
			return runResult{}, planErr
		}
		ownedStatefileAuthority = statefileAuthority != nil
	}
	options.statefileAuthority = statefileAuthority
	if ownedStatefileAuthority {
		defer func() {
			if closeErr := statefileAuthority.Close(); closeErr != nil {
				resultErr = errors.Join(resultErr, closeErr)
			}
		}()
	}
	if len(managedPathEffects) == 0 && len(aggregateEffects) == 0 {
		stateResult, err := applyWithPreparedEffectPlan(ctx, options.applyEffectPlan, execute.ApplyInput{
			Paths:                       executePaths(paths, assessment.StatePath),
			OrdinaryCodexHome:           assessment.OrdinaryCodexHome,
			Resolver:                    destinationResolver(paths).Resolve,
			CurrentState:                assessment.CurrentState,
			GlobalCarrierClaims:         assessment.GlobalCarrierClaims,
			RetiredProjectCarrierClaims: projectCarrierRetirements,
			AdoptedProjectCarrierClaims: projectCarrierAdoptions,
			ManagedPathEffects:          managedPathEffects,
			AggregateEffects:            aggregateEffects,
			NativeNarrowings:            assessment.Reconciliation.NativeNarrowings(),
			ManagedPathEvidence:         assessment.ManagedPathEvidence,
			ConfirmedRelationActions:    assessment.Reconciliation.Relations(),
			Owner:                       assessment.Owner,
			OwnerReference:              assessment.OwnerReference,
			Ownership:                   assessment.Ownership,
			ProjectRoot:                 options.projectRoot,
			Codecs:                      aggregatecodec.Catalog(),
			OwnershipRegistryBinder:     ownershipstore.BindRooted,
			StateCodec:                  options.journalCodec(),
			StatefileCodec:              options.physicalStateCodec,
			Filesystem:                  filesystem,
		}, execute.ApplyOptions{
			Events:                              options.ExecuteEvents,
			ValidateBeforeEffects:               validateBeforeEffects,
			ValidatePhysicalAuthorityRequests:   options.validatePhysicalAuthorityRequests,
			AcceptVisibilityChanges:             options.acceptVisibilityChanges,
			ValidateCompensationAuthority:       options.validateCompensationAuthority,
			AcceptCompensationVisibilityChanges: options.acceptCompensationChanges,
		})
		if stateResult.ExecutionAttempted {
			options.markAttempted()
		}
		if err != nil {
			return runResult{
				ActionCount:         stateResult.ActionCount,
				StatePath:           stateResult.StatePath,
				State:               stateResult.State,
				GlobalCarrierClaims: assessment.GlobalCarrierClaims,
			}, err
		}
		return runAfterCarrierClaimRetirements(
			ctx,
			paths,
			locked,
			selection,
			stateResult,
			carrierOwner,
			assessment.GlobalCarrierClaims,
			globalCarrierRetirements,
			globalCarrierAdoptions,
			assessment.Reconciliation,
			assessment.RelationObservations,
			options,
		)
	}

	payloads, err := payloadbuild.PayloadSet(ctx, payloadbuild.Input{
		Paths:                      paths,
		Environment:                environment,
		Lockfile:                   locked,
		Selection:                  selection,
		ManagedPathPayloadSubjects: managedPathPayloadSubjects(managedPathEffects),
	})
	if err != nil {
		return runResult{}, err
	}
	defer func() {
		if cleanupErr := payloads.Cleanup(); cleanupErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("release host payloads: %w", cleanupErr))
		}
	}()
	applyResult, err := applyWithPreparedEffectPlan(ctx, options.applyEffectPlan, execute.ApplyInput{
		Paths:                       executePaths(paths, assessment.StatePath),
		OrdinaryCodexHome:           assessment.OrdinaryCodexHome,
		Resolver:                    destinationResolver(paths).Resolve,
		ManagedPathEffects:          managedPathEffects,
		AggregateEffects:            aggregateEffects,
		NativeNarrowings:            assessment.Reconciliation.NativeNarrowings(),
		ManagedPathEvidence:         assessment.ManagedPathEvidence,
		CurrentState:                assessment.CurrentState,
		GlobalCarrierClaims:         assessment.GlobalCarrierClaims,
		RetiredProjectCarrierClaims: projectCarrierRetirements,
		AdoptedProjectCarrierClaims: projectCarrierAdoptions,
		Payloads:                    payloads,
		ConfirmedRelationActions:    assessment.Reconciliation.Relations(),
		Owner:                       assessment.Owner,
		OwnerReference:              assessment.OwnerReference,
		Ownership:                   assessment.Ownership,
		ProjectRoot:                 options.projectRoot,
		Codecs:                      aggregatecodec.Catalog(),
		OwnershipRegistryBinder:     ownershipstore.BindRooted,
		StateCodec:                  options.journalCodec(),
		StatefileCodec:              options.physicalStateCodec,
		Filesystem:                  filesystem,
	}, execute.ApplyOptions{
		Events:                              options.ExecuteEvents,
		ValidateBeforeEffects:               validateBeforeEffects,
		ValidatePhysicalAuthorityRequests:   options.validatePhysicalAuthorityRequests,
		AcceptVisibilityChanges:             options.acceptVisibilityChanges,
		ValidateCompensationAuthority:       options.validateCompensationAuthority,
		AcceptCompensationVisibilityChanges: options.acceptCompensationChanges,
	})
	if applyResult.ExecutionAttempted {
		options.markAttempted()
	}
	if err != nil {
		return runResult{
			ActionCount:         applyResult.ActionCount,
			StatePath:           applyResult.StatePath,
			State:               applyResult.State,
			GlobalCarrierClaims: assessment.GlobalCarrierClaims,
		}, err
	}
	return runAfterCarrierClaimRetirements(
		ctx,
		paths,
		locked,
		selection,
		applyResult,
		carrierOwner,
		assessment.GlobalCarrierClaims,
		globalCarrierRetirements,
		globalCarrierAdoptions,
		assessment.Reconciliation,
		assessment.RelationObservations,
		options,
	)
}

func applyWithPreparedEffectPlan(
	ctx context.Context,
	plan *applyprogram.Plan,
	input execute.ApplyInput,
	options execute.ApplyOptions,
) (execute.ApplyResult, error) {
	if plan == nil {
		return execute.ApplyWithOptions(ctx, input, options)
	}
	return execute.ApplyWithEffectPlan(ctx, input, *plan, options)
}

func managedPathPayloadSubjects(effects []effectpreparation.ManagedPathEffect) []topology.SubjectID {
	subjects := make([]topology.SubjectID, 0, len(effects))
	for _, effect := range effects {
		if effect.RequiresPayload() {
			subjects = append(subjects, effect.Subject())
		}
	}
	return subjects
}

func runHostRoutesOrderDelegatesAndPersistAttemptRecords(
	ctx context.Context,
	paths daempaths.Paths,
	locked lock.File,
	selection targetselection.Selection,
	statePath string,
	current durable.Snapshot,
	carrierOwner stateauthority.Authority,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
	actionCount int,
	reconciliation reconcile.Result,
	options runOptions,
) (runResult, error) {
	var nextState durable.Snapshot
	var nextGlobalClaims durablecarrier.GlobalCarrierClaims
	var hostRouteAttempts []durableattempt.HostRouteAttempt
	var hostRouteErr error
	if options.requireContinuation {
		nextState, nextGlobalClaims, hostRouteAttempts, hostRouteErr = runScheduledHostRoutesAndPersistAttemptRecords(
			ctx,
			paths,
			locked,
			statePath,
			current,
			carrierOwner,
			globalCarrierClaims,
			options,
			options.preparedContinuation,
			options.currentContinuation,
		)
	} else {
		nextState, nextGlobalClaims, hostRouteAttempts, hostRouteErr = runHostRoutesAndPersistAttemptRecords(
			ctx,
			paths,
			locked,
			statePath,
			current,
			carrierOwner,
			globalCarrierClaims,
			reconciliation.Relations(),
			options,
		)
	}
	result := runResult{
		ActionCount:         actionCount,
		StatePath:           statePath,
		State:               nextState,
		GlobalCarrierClaims: nextGlobalClaims,
		HostRouteAttempts:   hostRouteAttempts,
	}
	if hostRouteErr != nil {
		return result, hostRouteErr
	}
	if options.afterHostRoutes != nil {
		segment, err := options.afterHostRoutes(ctx, nextState, nextGlobalClaims)
		applied := segment.applied
		result.ActionCount += applied.ActionCount
		result.RelationOrderResults = segment.orders.results
		if applied.StatePath != "" {
			result.State, nextState = applied.State, applied.State
		}
		if err != nil {
			return result, err
		}
		options.nativeOrderResult = &segment.orders
	}

	orderResult, orderErr := runRelationOrderConvergence(
		ctx,
		paths,
		locked,
		reconciliation,
		options,
	)
	result.RelationOrderResults = orderResult.results
	result.Reconciliation = orderResult.reconciliation
	result.ReconciliationUpdated = orderResult.updated
	result.ActionCount += orderResult.actionCount
	if orderErr != nil {
		return result, orderErr
	}

	delegateResult, delegateErr := runDelegatesAndPersistAttemptRecords(
		ctx,
		paths,
		locked,
		selection,
		statePath,
		nextState,
		result.ActionCount,
		orderResult.reconciliation,
		orderResult.planFingerprint,
		options,
	)
	delegateResult.HostRouteAttempts = hostRouteAttempts
	delegateResult.GlobalCarrierClaims = nextGlobalClaims
	delegateResult.RelationOrderResults = orderResult.results
	delegateResult.Reconciliation = orderResult.reconciliation
	delegateResult.ReconciliationUpdated = orderResult.updated
	if delegateErr == nil && options.afterDelegates != nil {
		segment, err := options.afterDelegates(ctx, delegateResult.State, nextGlobalClaims)
		delegateResult.ActionCount += segment.applied.ActionCount
		if segment.applied.StatePath != "" {
			delegateResult.State, delegateResult.StatePath = segment.applied.State, segment.applied.StatePath
		}
		for _, completed := range segment.orders.results {
			found := false
			for index, row := range delegateResult.RelationOrderResults {
				if row.classID == completed.classID && row.sequenceID == completed.sequenceID {
					delegateResult.RelationOrderResults[index], found = completed, true
					break
				}
			}
			if !found {
				delegateResult.RelationOrderResults = append(delegateResult.RelationOrderResults, completed)
			}
		}
		delegateErr = err
	}
	return delegateResult, delegateErr
}
