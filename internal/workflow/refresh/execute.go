package refresh

import (
	"context"
	"errors"
	"fmt"
	"time"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	assurancehostroute "github.com/isty2e/daem/internal/assurance/hostroute"
	executeeffect "github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/metadataconversion"
	"github.com/isty2e/daem/internal/effect/mutation"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/workflow/codexhome"
)

const attemptPersistenceTimeout = 5 * time.Second

// ExecuteOptions supplies subprocess boundary dependencies while the workflow
// retains timeout, output-bound, route, and working-directory policy.
type ExecuteOptions struct {
	CommandOptions subprocess.CommandOptions
}

// Execute consumes one disclosed plan exactly once, revalidates its complete
// authority, invokes one exact host request, and records bounded operation
// history only when a process started.
func Execute(
	ctx context.Context,
	prepared *PreparedCommand,
	options ExecuteOptions,
) (result CommandResult, returnErr error) {
	execution, err := prepared.beginExecution()
	if err != nil {
		if prepared == nil {
			return CommandResult{}, err
		}
		return prepared.Disclosure(), err
	}
	result = cloneCommandResult(execution.planned.result)
	result.Mode = ModeExecute
	attemptStarted := false
	defer func() {
		if execution.root == nil {
			return
		}
		if closeErr := execution.root.Close(); closeErr != nil {
			result = resultWithCleanupFailure(result, attemptStarted)
			returnErr = errors.Join(returnErr, fmt.Errorf(
				"close refresh project-root witness: %w",
				closeErr,
			))
		}
	}()

	if ctx == nil {
		return cancelledBeforeAttempt(result, fmt.Errorf("refresh context is required"))
	}
	if err := ctx.Err(); err != nil {
		return cancelledBeforeAttempt(result, err)
	}
	visibleFingerprint, err := refreshFingerprint(execution.planned)
	if err != nil || !execution.planned.fingerprint.Equal(visibleFingerprint) {
		return staleBeforeAttempt(result, errors.Join(mutation.StalePlanError{}, err))
	}
	visibleAuthority, err := buildAuthorityEvidence(execution.planned, execution.root)
	if err != nil ||
		!execution.planned.authority.authorityFingerprint.Equal(
			visibleAuthority.authorityFingerprint,
		) {
		return staleBeforeAttempt(result, errors.Join(mutation.StalePlanError{}, err))
	}
	if err := execution.planned.barrier.Validate(ctx); err != nil {
		return staleBeforeAttempt(result, err)
	}
	if err := execution.planned.stateAdmission().Revalidate(ctx, execution.planned.paths); err != nil {
		return staleBeforeAttempt(result, err)
	}
	if matches, revisionErr := execution.planned.revisions.MatchesCurrent(ctx); revisionErr != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, revisionErr)
	} else if !matches {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}

	metadata, metadataErr := metadataconversion.PrepareForCommand(ctx, execution.planned.barrier)
	replan := metadataErr == nil && metadata.Changed()
	if replan {
		metadataErr = metadata.Execute(ctx)
	}
	if recoverygate.IsCancellation(metadataErr) {
		return cancelledBeforeAttempt(result, metadataErr)
	}
	if err := ctx.Err(); err != nil {
		return cancelledBeforeAttempt(result, err)
	}
	defer func() {
		if metadataErr != nil && recoverygate.IsGlobalMetadataRefusal(returnErr) {
			returnErr = errors.Join(returnErr, fmt.Errorf("automatic metadata conversion: %w", metadataErr))
		}
	}()
	if replan {
		if err := replanAfterMetadataConversion(ctx, &execution); err != nil {
			if recoverygate.IsCancellation(err) {
				return cancelledBeforeAttempt(result, err)
			}
			return staleBeforeAttempt(result, err)
		}
	}

	store, err := mutation.NewStore(execution.planned.paths.DataDir)
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}
	effectPaths, err := execution.planned.paths.WithDataDir(store.DataDir())
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}
	leases, err := store.Acquire(ctx, execution.planned.authority.domains...)
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}
	defer func() {
		if releaseErr := leases.Release(); releaseErr != nil {
			result = resultWithCleanupFailure(result, attemptStarted)
			returnErr = errors.Join(returnErr, fmt.Errorf(
				"release refresh mutation authority: %w",
				releaseErr,
			))
		}
	}()
	if err := recoverygate.RequireGlobalMetadataClear(ctx, effectPaths); err != nil {
		return staleBeforeAttempt(result, err)
	}
	if matches, matchErr := leases.DomainsMatchCurrent(ctx); matchErr != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, matchErr)
	} else if !matches {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}
	if matches, matchErr := execution.planned.revisions.MatchesCurrent(ctx); matchErr != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, matchErr)
	} else if !matches {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}
	revisions, err := mutation.CaptureRevisionSet(
		ctx,
		execution.planned.authority.revisions...,
	)
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}

	current, err := planAtPathsWithBarrier(
		ctx,
		execution.input,
		execution.planned.timeout,
		execution.options,
		effectPaths,
		ModeExecute,
		&execution.planned.barrier,
	)
	if err != nil {
		if isPreservedReplanCause(err) {
			return staleBeforeAttempt(result, err)
		}
		return staleBeforeAttempt(result, errors.Join(mutation.StalePlanError{}, err))
	}
	current.authority, err = buildAuthorityEvidence(current, execution.root)
	if err != nil {
		return staleBeforeAttempt(result, errors.Join(mutation.StalePlanError{}, err))
	}
	if !execution.planned.sameApprovedWork(current) ||
		!execution.planned.authority.authorityFingerprint.Equal(
			current.authority.authorityFingerprint,
		) {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}
	if err := execution.root.ValidateSelection(current.paths.ManifestRoot); err != nil {
		return staleBeforeAttempt(result, errors.Join(mutation.StalePlanError{}, err))
	}
	if matches, matchErr := revisions.MatchesCurrent(ctx); matchErr != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, matchErr)
	} else if !matches {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}
	if matches, matchErr := leases.DomainsMatchCurrent(ctx); matchErr != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, matchErr)
	} else if !matches {
		return staleBeforeAttempt(result, mutation.StalePlanError{})
	}
	nativeInvocation, err := prepareNativeRefreshInvocation(ctx, current, leases)
	if err != nil {
		return refusedBeforeAttempt(result, ReasonNativeSettings, err)
	}
	if nativeInvocation != nil {
		defer func() {
			if err := nativeInvocation.observation.operation.Close(); err != nil {
				result = resultWithCleanupFailure(result, attemptStarted)
				returnErr = errors.Join(returnErr, err)
			}
		}()
	}
	persistenceRevisions, err := mutation.CaptureRevisionSet(
		ctx,
		refreshAttemptPersistenceRevisionRequests(current)...,
	)
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}

	forward, err := current.reserveAttempt()
	if err != nil {
		return refusedBeforeAttempt(result, ReasonMutationAuthority, err)
	}
	if err := validateRefreshPeerAuthority(
		ctx,
		execution.root,
		current,
		revisions,
		leases,
	); err != nil {
		return staleBeforeAttempt(result, err)
	}
	if err := forward.Validate(ctx); err != nil {
		return staleBeforeAttempt(result, err)
	}

	commandOptions := options.CommandOptions
	commandOptions.Timeout = time.Duration(
		current.result.Disclosure.Invocation.TimeoutSeconds,
	) * time.Second
	if current.command.attempt.OutputLimit > 0 {
		commandOptions.OutputLimit = current.command.attempt.OutputLimit
	}
	executor := subprocess.NewCommandExecutor(commandOptions)
	if !current.codexHome.IsZero() {
		executor = codexhome.BindCodexHome(executor, current.paths, current.codexHome)
	}
	bind := func() (subprocess.WorkingDirectoryBinding, error) {
		return execution.root.AcquireSelectedWorkingDirectory(current.paths.ManifestRoot)
	}
	var attempt subprocess.CommandAttemptResult
	var nativeErr error
	if nativeInvocation != nil {
		var observed bool
		attempt, observed, nativeErr = nativeInvocation.prepared.Execute(ctx, executor, current.command.attemptRequest(), bind, nil)
		if !observed {
			return refusedBeforeAttempt(result, ReasonNativeSettings, nativeErr)
		}
	} else {
		attempt = executor.ExecuteInWorkingDirectory(ctx, current.command.attemptRequest(), bind)
	}
	attemptStarted = attempt.Started()
	result.Attempted = attemptStarted
	result.ProcessOutcome = processOutcome(attempt)
	result.AuthorityOutcome = authorityOutcome(attempt)

	var persistenceErr error
	if attemptStarted {
		postAttemptCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx),
			attemptPersistenceTimeout,
		)
		persistenceErr = forward.Validate(postAttemptCtx)
		cancel()
	}

	observationFact := assurancehostroute.ObservationUnavailable(
		assurancehostroute.ResultReasonObservationUnsupported,
	)
	var postObservationErr error
	if current.result.Route.ObservationPosture == PostureRequireCurrent {
		postObservation, observeErr := execution.options.Observer(ctx, ObservationRequest{
			Paths:        current.paths,
			Lockfile:     current.lockfile,
			CurrentState: current.currentState,
			Subject:      current.subject,
			Target:       current.result.Selection.Target,
			Scope:        current.result.Selection.Scope,
		})
		switch {
		case observeErr != nil:
			postObservationErr = observeErr
			observationFact = assurancehostroute.ObservationUnavailable(
				assurancehostroute.ResultReasonObservationUnavailable,
			)
			result.Observation = nil
		case !postObservation.Present || (!current.codexHome.IsZero() && !current.codexHome.Identity().Equal(postObservation.Result.Namespace().Identity())):
			postObservationErr = fmt.Errorf("required post-attempt relation evidence is unavailable")
			observationFact = assurancehostroute.ObservationUnavailable(
				assurancehostroute.ResultReasonObservationUnavailable,
			)
			result.Observation = nil
		default:
			postPaths, authorityErr := canonicalObservationAuthorityPaths(
				postObservation.AuthorityPaths,
			)
			if authorityErr != nil ||
				!sameObservationAuthorityPaths(current.authorityPaths, postPaths) {
				postObservationErr = errors.Join(
					fmt.Errorf("post-attempt observer authority changed"),
					authorityErr,
				)
				observationFact = assurancehostroute.ObservationUnavailable(
					assurancehostroute.ResultReasonObservationUnavailable,
				)
				result.Observation = nil
			} else {
				observationFact = assurancehostroute.CurrentObservation(
					postObservation.Result,
				)
				result.Observation = observationSummary(postObservation.Result)
			}
		}
	}
	classified, classifyErr := assurancehostroute.ClassifyResult(
		assurancehostroute.ResultInput{
			Subject:      current.subject,
			RouteRequest: current.routeRequest,
			Attempt: assurancehostroute.ObservedAttempt(
				attempt,
				assurancehostroute.AttemptReason(attempt.Reason()),
			),
			Observation: observationFact,
			RequiredPostcondition: assurancehostroute.RequireRelationPostcondition(
				assurancehostroute.RelationPostconditionPresent,
			),
		},
	)
	if classifyErr != nil {
		postObservationErr = errors.Join(
			postObservationErr,
			fmt.Errorf("classify refresh post-attempt observation: %w", classifyErr),
		)
		classified, classifyErr = assurancehostroute.ClassifyResult(
			assurancehostroute.ResultInput{
				Subject:      current.subject,
				RouteRequest: current.routeRequest,
				Attempt: assurancehostroute.ObservedAttempt(
					attempt,
					assurancehostroute.AttemptReason(attempt.Reason()),
				),
				Observation: assurancehostroute.ObservationUnavailable(
					assurancehostroute.ResultReasonObservationParseFailed,
				),
				RequiredPostcondition: assurancehostroute.RequireRelationPostcondition(
					assurancehostroute.RelationPostconditionPresent,
				),
			},
		)
		if classifyErr != nil {
			result = resultAfterClassificationFailure(result, attempt)
			failure := errors.Join(
				postObservationErr,
				fmt.Errorf("classify refresh fallback result: %w", classifyErr),
			)
			return result, failure
		}
	}
	result = applyClassification(result, classified, attempt)

	if attemptStarted {
		record, recordErr := assurancehostroute.NewDurableAttempt(
			assurancehostroute.DurableAttemptInput{
				Result:    classified,
				Target:    current.result.Selection.Target,
				Scope:     current.result.Selection.Scope,
				Operation: lock.OperationRefresh,
			},
		)
		if recordErr != nil {
			persistenceErr = errors.Join(persistenceErr, recordErr)
		}
		if persistenceErr == nil {
			persistCtx, cancel := context.WithTimeout(
				context.WithoutCancel(ctx),
				attemptPersistenceTimeout,
			)
			persistenceErr = current.persistAttempt(persistCtx, forward, record, func(ctx context.Context) error {
				return validateRefreshPeerAuthority(ctx, execution.root, current, persistenceRevisions, leases)
			})
			cancel()
			if persistenceErr == nil {
				result.AttemptHistory.Persisted = true
			}
		}
	}
	if persistenceErr != nil {
		result.ResultClass = ResultPartial
		result.ReasonCode = ReasonAttemptPersistence
		result.Remediation = []string{
			"inspect daem status and the statefile before retrying refresh",
		}
		if nativeErr != nil {
			result.ReasonCode = ReasonNativeSettings
			result.Remediation = []string{"run daem recover --dry-run and inspect changed settings before retrying refresh; pending protection must not become a new baseline"}
		}
		failure := errors.Join(
			fmt.Errorf("persist refresh attempt history: %w", persistenceErr),
			postObservationErr,
			nativeErr,
		)
		return result, failure
	}
	if nativeErr != nil {
		result.ResultClass = ResultRefused
		if attemptStarted {
			result.ResultClass = ResultPartial
		}
		result.ReasonCode = ReasonNativeSettings
		result.Remediation = []string{"run daem status and daem recover --dry-run; inspect changed settings before retrying; use daem replace agent-config to replace selected values"}
		return result, errors.Join(nativeErr, postObservationErr)
	}
	if postObservationErr != nil && attempt.Succeeded() && !attempt.WorkDirAuthorityFailed() {
		result.ResultClass = ResultPartial
		result.ReasonCode = ReasonPostObservationFailed
		result.Remediation = []string{
			"run daem status and inspect the exact extension relation before retrying",
		}
		failure := fmt.Errorf(
			"refresh post-attempt observation: %w",
			postObservationErr,
		)
		return result, failure
	}
	if result.HasErrors() {
		return result, errors.New(string(result.ReasonCode))
	}
	return result, nil
}

// Every early exit uses a prefix of the work needed to record a started attempt.
func (current plan) reserveAttempt() (*recoverygate.ForwardEffectAuthority, error) {
	var b operationplan.EffectStructureBuilder
	work, err := b.Compile(operationplan.EffectSequence(
		b.Step("before-command", operationplan.EffectStepValidateBarrier),
		b.Step("after-start", operationplan.EffectStepValidateBarrier),
		b.Step("ensure-state", operationplan.EffectStepEstablishStateDir),
		b.Step("bind-state", operationplan.EffectStepBindDescendant),
		b.Step("before-commit", operationplan.EffectStepValidateBarrier),
		b.Step("check-entry", operationplan.EffectStepValidateDescendant),
		b.Step("publish", operationplan.EffectStepPublishDescendant),
		b.Step("recheck-entry", operationplan.EffectStepValidateDescendant),
		b.Step("after-commit", operationplan.EffectStepValidateBarrier),
	))
	if err != nil {
		return nil, err
	}
	return current.barrier.ReserveForwardEffectStructure(work, current.paths.StatefilePath)
}

func (current plan) persistAttempt(
	ctx context.Context,
	forward *recoverygate.ForwardEffectAuthority,
	record durableattempt.HostRouteAttempt,
	validatePeer func(context.Context) error,
) (returnErr error) {
	if _, err := forward.EnsureStateDirForEffect(ctx, validatePeer); err != nil {
		return err
	}
	reservation, err := forward.TakeDescendant()
	if err != nil {
		return err
	}
	statefile, err := reservation.Bind(ctx)
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, statefile.Close()) }()

	if err := forward.Validate(ctx); err != nil {
		return err
	}
	if err := statefile.Validate(ctx); err != nil {
		return err
	}
	if _, err := executeeffect.CommitHostRouteAttempts(
		ctx, storagecommit.Adapter{}, statefile.Entry(), current.currentState,
		[]durableattempt.HostRouteAttempt{record}, current.physicalStateCodec,
	); err != nil {
		return err
	}
	if err := statefile.Validate(ctx); err != nil {
		return err
	}
	return forward.Validate(ctx)
}
