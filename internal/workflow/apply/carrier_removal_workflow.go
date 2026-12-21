package apply

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	assurancehostroute "github.com/isty2e/daem/internal/assurance/hostroute"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/configrelation"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/effectpostcondition"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/workflow/codexhome"
)

// CarrierRemovalObserver returns current exact relation and effect facts for
// one durable pending removal. It must not execute the route or treat durable
// state as current host evidence.
type CarrierRemovalObserver func(
	context.Context,
	durablecarrier.PendingCarrierRemoval,
	[]durablecarrier.ManagedCarrierClaim,
) assurancehostroute.ObservationFact

// CarrierRemovalBaselineObserver captures immutable pre-effect facts for one
// fresh invoking action. It must not execute the route or derive facts from a
// previous pending removal.
type CarrierRemovalBaselineObserver func(
	context.Context,
	carrierabsence.Action,
) (durablecarrier.EffectBaselineSet, error)

// GlobalClaimRemover retires one exact global claim only when its dedicated
// compare-and-swap registry still equals the supplied confirmed baseline.
type carrierRemovalGlobalClaimRemover func(
	context.Context,
	durablecarrier.GlobalCarrierClaims,
	durablecarrier.ManagedCarrierClaim,
) (durablecarrier.GlobalCarrierClaims, error)

// Input supplies already-authorized operation facts and effect capabilities.
// It does not perform planning or host-specific route selection.
type carrierRemovalInput struct {
	Paths                  daempaths.Paths
	SelectedRoot           string
	Current                durable.Snapshot
	StatefileCodec         statefile.PhysicalCodec
	GlobalClaims           durablecarrier.GlobalCarrierClaims
	Actions                []carrierabsence.Action
	RelationAuthorityPaths []observerelation.AuthorityPath
	ProjectRoot            *rootedpath.CapturedRoot
	Filesystem             mutationfs.RootedStore
	Adapter                executehostroute.RemovalAdapter
	Executor               subprocess.CommandExecutor
	Observer               CarrierRemovalObserver
	BaselineObserver       CarrierRemovalBaselineObserver
	RemoveGlobalClaim      carrierRemovalGlobalClaimRemover
	ValidateBeforeEffects  func(context.Context, mutation.PhysicalAuthoritySet) error
	StatefileAuthority     *statefileEffectAuthority
	CloseBoundRemoval      func(*configrelation.BoundRemoval) error
	MarkExecutionAttempted func()
	NativeInvocations      *nativeInvocationProgram
}

func (input carrierRemovalInput) markAttempted() {
	if input.MarkExecutionAttempted != nil {
		input.MarkExecutionAttempted()
	}
}

func (input carrierRemovalInput) closeBoundRemoval(
	removal *configrelation.BoundRemoval,
) error {
	if input.CloseBoundRemoval != nil {
		return input.CloseBoundRemoval(removal)
	}
	return removal.Close()
}

// Result reports the last state/registry successors and bounded attempt history.
type carrierRemovalResult struct {
	State        durable.Snapshot
	GlobalClaims durablecarrier.GlobalCarrierClaims
	Attempts     []durableattempt.HostRouteAttempt
	ActionCount  int
}

func runScheduledCarrierRemovals(
	ctx context.Context,
	input carrierRemovalInput,
	prepared applyContinuationPlan,
	current applyContinuationPlan,
) (carrierRemovalResult, error) {
	result := carrierRemovalResult{
		State:        input.Current,
		GlobalClaims: input.GlobalClaims,
	}
	if ctx == nil {
		return result, fmt.Errorf("carrier removal context is required")
	}
	for index, action := range input.Actions {
		if err := action.Validate(); err != nil {
			return result, fmt.Errorf("carrier removal action[%d]: %w", index, err)
		}
	}
	removalFacts, err := bindCarrierRemovalPlans(
		input.Actions,
		prepared,
		current,
	)
	if err != nil {
		return result, err
	}
	for index, action := range input.Actions {
		mode := removalFacts[index].mode
		if mode == applyCarrierScheduleNone || mode == applyCarrierScheduleNoOp {
			continue
		}
		if current.statefileInitiallyBound && !input.StatefileAuthority.isBound() {
			return result, fmt.Errorf("carrier removal lost the statefile binding from the previous phase")
		}
		var actionErr error
		switch mode {
		case applyCarrierScheduleRetireProject:
			actionErr = retireAlreadyAbsentProjectClaim(ctx, input, action, &result)
		case applyCarrierScheduleVerifyPending:
			actionErr = settlePendingRemoval(ctx, input, action, &result)
		case applyCarrierScheduleHostRoute:
			actionErr = runHostRemoval(ctx, input, action, &result)
		case applyCarrierScheduleDirectProjection:
			actionErr = runDirectProjectionRemoval(ctx, input, action, &result)
		default:
			actionErr = fmt.Errorf("invalid carrier removal mode %d", mode)
		}
		if actionErr != nil {
			return result, fmt.Errorf("carrier removal action[%d] %s: %w", index, action.Subject().String(), actionErr)
		}
		// Already-absent claims count at publication, even if revalidation fails.
		if mode != applyCarrierScheduleRetireProject {
			result.ActionCount++
		}
	}
	return result, nil
}

func bindCarrierRemovalPlans(
	actions []carrierabsence.Action,
	prepared applyContinuationPlan,
	current applyContinuationPlan,
) ([]applyCarrierScheduleFact, error) {
	if !prepared.available || !current.available {
		return nil, fmt.Errorf("carrier removal continuation plan pair is incomplete")
	}
	removals := current.scheduledRemovals()
	if prepared.statefileInitiallyBound != current.statefileInitiallyBound ||
		prepared.carrierPhaseEstablished != current.carrierPhaseEstablished ||
		!carrierRemovalScheduleFactsEqual(prepared.scheduledRemovals(), removals) {
		return nil, fmt.Errorf("prepared and current apply continuation plans differ")
	}
	facts := make([]applyCarrierScheduleFact, len(actions))
	scheduled := 0
	// Reconciliation and compiled carrier facts share canonical action order.
	// Bind them in lockstep so semantic verification remains input-linear.
	for index, action := range actions {
		if !action.StateOnly() &&
			!action.VerifiesPendingRemoval() &&
			!action.InvokesHostRoute() &&
			!action.MutatesDirectProjection() {
			continue
		}
		if scheduled >= len(removals) {
			return nil, fmt.Errorf(
				"carrier removal action[%d] %s: apply continuation carrier removal is not scheduled",
				index,
				action.Subject().String(),
			)
		}
		fact := removals[scheduled]
		fingerprint, err := carrierRemovalScheduleFingerprint(action)
		if err != nil {
			return nil, fmt.Errorf(
				"carrier removal action[%d] %s: %w",
				index,
				action.Subject().String(),
				err,
			)
		}
		if fact.action.Compare(action) != 0 || !fact.fingerprint.Equal(fingerprint) {
			return nil, fmt.Errorf(
				"carrier removal action[%d] %s: apply continuation carrier removal is not scheduled",
				index,
				action.Subject().String(),
			)
		}
		facts[index] = fact
		scheduled++
	}
	if scheduled != len(removals) {
		return nil, fmt.Errorf(
			"carrier removal schedule contains %d actions for %d executable removals",
			len(removals),
			scheduled,
		)
	}
	return facts, nil
}

func runHostRemoval(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	result *carrierRemovalResult,
) (resultErr error) {
	stateAuthority := input.StatefileAuthority
	command, err := executehostroute.BuildRemovalCommand(executehostroute.RemovalBuildInput{
		Action:  action,
		WorkDir: input.SelectedRoot,
		Adapter: input.Adapter,
	})
	if err != nil {
		request := action.RouteAdmission().Request()
		record, recordErr := preflightAttempt(durableattempt.HostRouteAttemptInput{
			Subject: action.Subject(), Target: action.Target(), Scope: action.Scope(), Operation: lock.OperationRemove,
			RouteID: request.RouteID(), RouteRequestHash: request.CanonicalRequestHash(),
		}, err)
		if recordErr != nil {
			return errors.Join(err, recordErr)
		}
		if setupErr := prepareRemovalEffects(ctx, input, mutation.PhysicalAuthoritySet{}); setupErr != nil {
			return errors.Join(err, setupErr)
		}
		return recordFailedRemoval(ctx, input, result, record, err)
	}

	var binding rootedpath.WorkingDirectoryCapability
	err = validateRetainedRemovalBoundary(ctx, input)
	if err == nil {
		binding, err = input.ProjectRoot.AcquireSelectedWorkingDirectory(input.SelectedRoot)
	}
	if err != nil {
		if setupErr := prepareRemovalEffects(ctx, input, mutation.PhysicalAuthoritySet{}); setupErr != nil {
			return errors.Join(err, setupErr)
		}
		attempt := input.Executor.ExecuteInWorkingDirectory(
			ctx,
			command.AttemptRequest(),
			func() (subprocess.WorkingDirectoryBinding, error) { return nil, err },
		)
		record, recordErr := unobservedRemovalAttempt(command, attempt, action, action.RouteAdmission().Operation().EffectPostconditions())
		if recordErr != nil {
			return errors.Join(err, recordErr)
		}
		return recordFailedRemoval(ctx, input, result, record, err)
	}

	bindingOwned := true
	closeBinding := func() error {
		if !bindingOwned {
			return nil
		}
		bindingOwned = false
		return binding.Close()
	}
	defer func() {
		resultErr = errors.Join(resultErr, closeBinding())
	}()

	var baselines durablecarrier.EffectBaselineSet
	if input.BaselineObserver != nil {
		baselines, err = input.BaselineObserver(ctx, action)
		if err != nil {
			return fmt.Errorf("capture carrier removal baselines: %w", err)
		}
	}
	if err := prepareRemovalEffects(ctx, input, mutation.PhysicalAuthoritySet{}); err != nil {
		return err
	}
	var pending durablecarrier.PendingCarrierRemoval
	home := action.Claim().CodexHome()
	executor := input.Executor
	if !home.IsZero() {
		executor = codexhome.BindCodexHome(executor, input.Paths, home)
	}
	prepareCorrelation := func(ctx context.Context, budget *physicalwork.Budget) error {
		if !home.IsZero() {
			if _, err := codexhome.RequireCodexHome(ctx, input.Paths, home); err != nil {
				return err
			}
		}
		var err error
		pending, err = commitPendingRemoval(ctx, input, action, result, baselines, budget)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stateAuthority.Validate(ctx); err != nil {
			return fmt.Errorf("validate StateDir before carrier removal command: %w", err)
		}
		return nil
	}

	var attempt subprocess.CommandAttemptResult
	var releaseErr error
	if input.NativeInvocations != nil {
		bindingOwned = false
		var observed bool
		attempt, observed, releaseErr = input.NativeInvocations.execute(ctx, executor, command.AttemptRequest(), binding, prepareCorrelation)
		if !observed {
			return errors.Join(fmt.Errorf("protected carrier removal did not issue a command"), releaseErr)
		}
	} else {
		if err := prepareCorrelation(ctx, nil); err != nil {
			return err
		}
		attempt = executor.ExecuteInWorkingDirectory(ctx, command.AttemptRequest(), func() (subprocess.WorkingDirectoryBinding, error) {
			bindingOwned = false
			return binding, nil
		})
		releaseErr = closeBinding()
	}
	if authorityErr := stateAuthority.Validate(ctx); authorityErr != nil {
		if errors.Is(authorityErr, context.Canceled) || errors.Is(authorityErr, context.DeadlineExceeded) {
			return errors.Join(authorityErr, releaseErr)
		}
		record, recordErr := unobservedRemovalAttempt(command, attempt, action, pending.EffectPostconditions())
		if recordErr != nil {
			return errors.Join(authorityErr, recordErr, releaseErr)
		}
		result.Attempts = append(result.Attempts, record)
		return errors.Join(hostRouteFailuresError([]durableattempt.HostRouteAttempt{record}), authorityErr, releaseErr)
	}
	observation := assurancehostroute.ObservationUnavailable(
		assurancehostroute.ResultReasonObservationUnavailable,
	)
	if input.Observer != nil && !(input.NativeInvocations != nil && releaseErr != nil) {
		observation = input.Observer(
			ctx,
			pending,
			append(
				result.State.ManagedCarrierClaims(),
				result.GlobalClaims.Claims()...,
			),
		)
	}
	classified, classifyErr := classify(
		command,
		attempt,
		observation,
		pending.EffectPostconditions(),
	)
	if classifyErr != nil {
		classified, err = classify(
			command,
			attempt,
			assurancehostroute.ObservationUnavailable(
				assurancehostroute.ResultReasonObservationParseFailed,
			),
			pending.EffectPostconditions(),
		)
		if err != nil {
			return errors.Join(classifyErr, err, releaseErr)
		}
	}
	boundaryErr := validateRetainedRemovalBoundary(ctx, input)
	record, recordErr := durableAttempt(action, classified, boundaryErr != nil)
	if recordErr != nil {
		return errors.Join(classifyErr, recordErr, boundaryErr, releaseErr)
	}
	var attemptFailure error
	if !classified.PostconditionsSatisfied() || record.Reason() == durableattempt.HostRouteReasonWorkDirAuthority {
		attemptFailure = hostRouteFailuresError([]durableattempt.HostRouteAttempt{record})
	}
	persistErr := persistAttempt(ctx, input, result, record)
	if err := errors.Join(attemptFailure, classifyErr, persistErr, boundaryErr, releaseErr); err != nil {
		return err
	}
	return retireClaim(ctx, input, action, pending, result)
}

func unobservedRemovalAttempt(
	command executehostroute.Command,
	attempt subprocess.CommandAttemptResult,
	action carrierabsence.Action,
	postconditions effectpostcondition.Set,
) (durableattempt.HostRouteAttempt, error) {
	classified, err := classify(command, attempt, assurancehostroute.ObservationUnavailable(
		assurancehostroute.ResultReasonObservationUnavailable,
	), postconditions)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, err
	}
	return durableAttempt(action, classified, true)
}

func recordFailedRemoval(
	ctx context.Context,
	input carrierRemovalInput,
	result *carrierRemovalResult,
	record durableattempt.HostRouteAttempt,
	cause error,
) error {
	if err := persistAttempt(ctx, input, result, record); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(hostRouteFailuresError([]durableattempt.HostRouteAttempt{record}), cause)
}

func commitPendingRemoval(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	result *carrierRemovalResult,
	baselines durablecarrier.EffectBaselineSet,
	budget *physicalwork.Budget,
) (durablecarrier.PendingCarrierRemoval, error) {
	var pending durablecarrier.PendingCarrierRemoval
	entry, err := input.StatefileAuthority.EntryForCommit()
	if err != nil {
		return pending, err
	}
	input.markAttempted()
	commit := func(entry *rootedpath.EntryAuthority) (durable.Snapshot, error) {
		next, fact, err := execute.CommitPendingCarrierRemoval(
			ctx, filesystem(input), entry, result.State, result.GlobalClaims, action, baselines, input.StatefileCodec,
		)
		pending = fact
		return next, err
	}
	var next durable.Snapshot
	if budget == nil {
		next, err = commit(entry)
	} else {
		next, err = input.NativeInvocations.commitCorrelation(ctx, budget, commit)
	}
	if err != nil {
		return durablecarrier.PendingCarrierRemoval{}, err
	}
	result.State = next
	return pending, nil
}

// settlePendingRemoval verifies a prior attempt without issuing a new command.
func settlePendingRemoval(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	result *carrierRemovalResult,
) error {
	pending, present := action.PendingRemoval()
	if !present {
		return fmt.Errorf("pending-removal verification has no exact durable fact")
	}
	if err := verifyCurrentRemovalPostconditions(ctx, input, action, pending, result); err != nil {
		return err
	}
	if err := prepareRemovalEffects(ctx, input, mutation.PhysicalAuthoritySet{}); err != nil {
		return err
	}
	return retireClaim(ctx, input, action, pending, result)
}

func prepareRemovalEffects(
	ctx context.Context,
	input carrierRemovalInput,
	authority mutation.PhysicalAuthoritySet,
) error {
	if err := validateRetainedRemovalBoundary(ctx, input); err != nil {
		return err
	}
	if input.ValidateBeforeEffects != nil {
		if err := input.ValidateBeforeEffects(ctx, authority); err != nil {
			return err
		}
	}
	return input.StatefileAuthority.Ensure(ctx)
}

func validateRetainedRemovalBoundary(ctx context.Context, input carrierRemovalInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectRoot == nil {
		return rootedpath.NewBoundaryFailure(
			rootedpath.FailureRootUnavailable,
			input.SelectedRoot,
			"carrier removal requires retained project-root authority",
			nil,
		)
	}
	if err := input.ProjectRoot.ValidateSelection(input.SelectedRoot); err != nil {
		return err
	}
	return nil
}

func classify(
	command executehostroute.Command,
	attempt subprocess.CommandAttemptResult,
	observation assurancehostroute.ObservationFact,
	effectPostconditions effectpostcondition.Set,
) (assurancehostroute.Result, error) {
	return assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
		Subject:      command.Subject(),
		RouteRequest: command.RouteRequest(),
		Attempt:      assurancehostroute.ObservedAttempt(attempt, assurancehostroute.AttemptReason(attempt.Reason())),
		Observation:  observation,
		RequiredPostcondition: assurancehostroute.RequirePostconditions(
			assurancehostroute.RelationPostconditionAbsent,
			effectPostconditions,
		),
	})
}

func durableAttempt(
	action carrierabsence.Action,
	result assurancehostroute.Result,
	workDirAuthorityLost bool,
) (durableattempt.HostRouteAttempt, error) {
	return assurancehostroute.NewDurableAttempt(assurancehostroute.DurableAttemptInput{
		Result:               result,
		Target:               action.Target(),
		Scope:                action.Scope(),
		Operation:            lock.OperationRemove,
		WorkDirAuthorityLost: workDirAuthorityLost,
	})
}

func persistAttempt(
	ctx context.Context,
	input carrierRemovalInput,
	result *carrierRemovalResult,
	record durableattempt.HostRouteAttempt,
) error {
	authority := input.StatefileAuthority
	if err := authority.Validate(ctx); err != nil {
		return err
	}
	entry, err := authority.EntryForCommit()
	if err != nil {
		return err
	}
	input.markAttempted()
	next, err := execute.CommitHostRouteAttempts(
		ctx, filesystem(input), entry, result.State, []durableattempt.HostRouteAttempt{record}, input.StatefileCodec,
	)
	if err != nil {
		return fmt.Errorf("persist carrier removal attempt: %w", err)
	}
	result.State = next
	result.Attempts = append(result.Attempts, record)
	return authority.Validate(ctx)
}

func filesystem(input carrierRemovalInput) mutationfs.RootedStore {
	if input.Filesystem != nil {
		return input.Filesystem
	}
	return storagecommit.Adapter{}
}
