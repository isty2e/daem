package apply

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	assurancehostroute "github.com/isty2e/daem/internal/assurance/hostroute"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/execute"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
	lock "github.com/isty2e/daem/internal/realization/lock"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/workflow/codexhome"
)

func runHostRoutesAndPersistAttemptRecords(
	ctx context.Context,
	paths daempaths.Paths,
	locked lock.File,
	statePath string,
	current durable.Snapshot,
	owner stateauthority.Authority,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
	relationActions []reconciliation.RelationAction,
	options runOptions,
) (
	resultState durable.Snapshot,
	resultClaims durablecarrier.GlobalCarrierClaims,
	resultRecords []durableattempt.HostRouteAttempt,
	returnErr error,
) {
	return runHostRoutesAndPersistAttemptRecordsWithPrefix(
		ctx,
		paths,
		locked,
		statePath,
		current,
		owner,
		globalCarrierClaims,
		relationActions,
		options,
		nil,
	)
}

func runScheduledHostRoutesAndPersistAttemptRecords(
	ctx context.Context,
	paths daempaths.Paths,
	locked lock.File,
	statePath string,
	current durable.Snapshot,
	owner stateauthority.Authority,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
	options runOptions,
	prepared applyContinuationPlan,
	currentPlan applyContinuationPlan,
) (
	resultState durable.Snapshot,
	resultClaims durablecarrier.GlobalCarrierClaims,
	resultRecords []durableattempt.HostRouteAttempt,
	returnErr error,
) {
	execution, err := newApplyFinalRoutePrefixExecution(prepared, currentPlan)
	if err != nil {
		return current, globalCarrierClaims, nil, err
	}
	return runHostRoutesAndPersistAttemptRecordsWithPrefix(
		ctx,
		paths,
		locked,
		statePath,
		current,
		owner,
		globalCarrierClaims,
		nil,
		options,
		execution,
	)
}

func runHostRoutesAndPersistAttemptRecordsWithPrefix(
	ctx context.Context,
	paths daempaths.Paths,
	locked lock.File,
	statePath string,
	current durable.Snapshot,
	owner stateauthority.Authority,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
	relationActions []reconciliation.RelationAction,
	options runOptions,
	prefixExecution *applyContinuationExecution,
) (
	resultState durable.Snapshot,
	resultClaims durablecarrier.GlobalCarrierClaims,
	resultRecords []durableattempt.HostRouteAttempt,
	returnErr error,
) {
	attemptedPhase := ""
	defer func() {
		if attemptedPhase == "" {
			return
		}
		returnErr = errors.Join(
			returnErr,
			options.executionGuard.requireDeclarationsCurrent(
				ctx,
				"after "+attemptedPhase,
			),
		)
	}()
	defer func() {
		if prefixExecution != nil {
			returnErr = prefixExecution.finish(returnErr)
		}
	}()

	records := make([]durableattempt.HostRouteAttempt, 0)
	failures := make([]durableattempt.HostRouteAttempt, 0)
	prepared := make([]preparedHostRoute, 0)
	globalPromotions := make([]preparedGlobalCarrierPromotion, 0)
	if prefixExecution != nil {
		for _, route := range prefixExecution.plan.finalRoutePlan.routes {
			if route.work.InvokesHost {
				if err := consumeApplyRoutePreflight(prefixExecution, route); err != nil {
					return current, globalCarrierClaims, records, err
				}
			}
			if route.work.Promotion {
				globalPromotions = append(globalPromotions, preparedGlobalCarrierPromotion{
					ref:    route.ref,
					action: route.action,
				})
			}
			if !route.work.InvokesHost {
				continue
			}
			if route.preflight.rejected() {
				record, recordErr := durableAttemptFromHostRoutePreflight(
					route.action,
					route.preflight.attemptError(),
					time.Now().UTC(),
				)
				if recordErr != nil {
					return current, globalCarrierClaims, records, fmt.Errorf(
						"compose host route preflight attempt: %w",
						recordErr,
					)
				}
				records = append(records, record)
				failures = append(failures, record)
				continue
			}
			prepared = append(prepared, preparedHostRoute{
				action:  route.action,
				command: route.preflight.command,
			})
		}
	} else {
		for _, action := range relationActions {
			if isGlobalCarrierPromotionCandidate(current, action) {
				globalPromotions = append(globalPromotions, preparedGlobalCarrierPromotion{action: action})
			}
			if !action.InvokesHostRoute() {
				continue
			}
			command, err := executehostroute.BuildCommand(executehostroute.BuildInput{
				Action:   action,
				Lockfile: locked,
				WorkDir:  paths.ManifestRoot,
			})
			if err != nil {
				record, recordErr := durableAttemptFromHostRoutePreflight(action, err, time.Now().UTC())
				if recordErr != nil {
					return current, globalCarrierClaims, records, fmt.Errorf(
						"compose host route preflight attempt: %w",
						recordErr,
					)
				}
				records = append(records, record)
				failures = append(failures, record)
				continue
			}
			prepared = append(prepared, preparedHostRoute{action: action, command: command})
		}
	}

	nextState := current
	stateAuthority := options.statefileAuthority
	ownedStateAuthority := false
	if len(records) != 0 || len(prepared) != 0 || len(globalPromotions) != 0 {
		if options.validateBeforeEffects == nil || options.validateStateDir == nil {
			return current, globalCarrierClaims, records, fmt.Errorf(
				"host route StateDir effect authority is required",
			)
		}
		if stateAuthority == nil {
			var plan statefileEffectPlan
			var planErr error
			if prefixExecution != nil {
				plan, planErr = hostRouteStatefileEffectPlanForWorks(
					prefixExecution.plan.finalRoutePlan.routeWorks(),
				)
			} else {
				plan, planErr = hostRouteStatefileEffectPlan(current, relationActions)
			}
			if planErr != nil {
				return current, globalCarrierClaims, records, planErr
			}
			stateAuthority, planErr = newStatefileEffectAuthority(
				statePath,
				plan,
				options.reserveStatefileAuthority,
			)
			if planErr != nil {
				return current, globalCarrierClaims, records, planErr
			}
			ownedStateAuthority = true
		}
		if ownedStateAuthority {
			defer func() {
				returnErr = errors.Join(returnErr, stateAuthority.Close())
			}()
		}
		if err := scheduledContinuationCall(
			prefixExecution,
			"apply/final-routes/initial-project-root",
			operationplan.EffectStepObservation,
			func() error { return validateHostRouteProjectRoot(options, paths.ManifestRoot) },
		); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), err)
		}
	}
	ensureStateAuthority := func(ctx context.Context) error {
		if err := options.validateBeforeEffects(ctx, mutation.PhysicalAuthoritySet{}); err != nil {
			return err
		}
		return stateAuthority.Ensure(ctx)
	}
	if len(records) != 0 || len(globalPromotions) != 0 {
		if prefixExecution != nil {
			if err := scheduledContinuationForwardCall(
				prefixExecution,
				"apply/final-routes/preflight-state/forward",
				func() error {
					return options.validateBeforeEffects(ctx, mutation.PhysicalAuthoritySet{})
				},
			); err != nil {
				return current, globalCarrierClaims, records, fmt.Errorf(
					"validate host-route preflight state effect: %w",
					err,
				)
			}
			if err := scheduledCarrierRemovalEnsure(
				ctx,
				prefixExecution,
				"apply/final-routes/preflight-state/statefile",
				stateAuthority,
				nil,
			); err != nil {
				return current, globalCarrierClaims, records, fmt.Errorf(
					"validate host-route preflight state effect: %w",
					err,
				)
			}
		} else if err := ensureStateAuthority(ctx); err != nil {
			return current, globalCarrierClaims, records, fmt.Errorf(
				"validate host-route preflight state effect: %w",
				err,
			)
		}
	}
	var err error
	if len(records) != 0 {
		persistRecords := func() error {
			entry, entryErr := stateAuthority.EntryForCommit()
			if entryErr != nil {
				return entryErr
			}
			options.markAttempted()
			nextState, err = execute.CommitHostRouteAttempts(
				ctx,
				storagecommit.Adapter{},
				entry,
				nextState,
				records,
				options.physicalStateCodec,
			)
			return err
		}
		if prefixExecution != nil {
			err = scheduledCarrierRemovalStatefilePublication(
				prefixExecution,
				"apply/final-routes/preflight-records",
				persistRecords,
				nil,
			)
		} else {
			err = persistRecords()
		}
		if err != nil {
			return nextState, globalCarrierClaims, records, fmt.Errorf("persist host route preflight record: %w", err)
		}
		if prefixExecution != nil {
			err = scheduledCarrierRemovalStatefileValidation(
				ctx,
				prefixExecution,
				"apply/final-routes/preflight-records",
				stateAuthority,
				nil,
			)
		} else {
			err = stateAuthority.Validate(ctx)
		}
		if err != nil {
			return nextState, globalCarrierClaims, records, fmt.Errorf(
				"validate StateDir after host route preflight persistence: %w",
				err,
			)
		}
		if prefixExecution != nil {
			if err := scheduledContinuationCall(
				prefixExecution,
				"apply/final-routes/preflight-declarations",
				operationplan.EffectStepObservation,
				func() error {
					return options.executionGuard.requireDeclarationsCurrent(
						ctx,
						"after host route preflight persistence",
					)
				},
			); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), err)
			}
		}
		if err := scheduledContinuationCall(
			prefixExecution,
			"apply/final-routes/preflight-project-root",
			operationplan.EffectStepObservation,
			func() error { return validateHostRouteProjectRoot(options, paths.ManifestRoot) },
		); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), err)
		}
	}
	nextState, globalCarrierClaims, err = commitPreparedGlobalCarrierPromotions(
		ctx,
		paths,
		stateAuthority,
		nextState,
		globalCarrierClaims,
		globalPromotions,
		options,
		prefixExecution,
	)
	if err != nil {
		return nextState, globalCarrierClaims, records, fmt.Errorf(
			"promote interrupted global carrier install: %w",
			err,
		)
	}
	if prefixExecution != nil {
		if err := prefixExecution.finish(nil); err != nil {
			return nextState, globalCarrierClaims, records, err
		}
		prefixExecution = nil
	}

	for index, item := range prepared {
		if _, pinChange := item.action.PinTransition(); pinChange {
			var pinRecords []durableattempt.HostRouteAttempt
			nextState, globalCarrierClaims, pinRecords, err = runPinTransition(ctx, paths, stateAuthority, nextState, globalCarrierClaims, item, options)
			records = append(records, pinRecords...)
			if err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), err)
			}
			continue
		}
		phase := fmt.Sprintf("host route[%d]", index)
		if err := ensureStateAuthority(ctx); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				fmt.Errorf("validate host route[%d] before effect: %w", index, err),
			)
		}
		binding, bindErr := acquireHostRouteWorkingDirectory(options, paths.ManifestRoot)
		if bindErr != nil {
			if options.nativeInvocations != nil {
				return nextState, globalCarrierClaims, records, bindErr
			}
			attemptedPhase = phase
			attempt := options.HostRouteExecutor.ExecuteInWorkingDirectory(
				ctx,
				item.command.AttemptRequest(),
				func() (subprocess.WorkingDirectoryBinding, error) { return nil, bindErr },
			)
			result, classifyErr := assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
				Subject:      item.command.Subject(),
				RouteRequest: item.command.RouteRequest(),
				Attempt:      observedHostRouteAttempt(attempt),
				Observation: assurancehostroute.ObservationUnavailable(
					assurancehostroute.ResultReasonObservationUnavailable,
				),
				RequiredPostcondition: installRelationPostcondition(item.action),
			})
			if classifyErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(bindErr, classifyErr)
			}
			record, recordErr := durableAttemptFromHostRouteResult(item.action, result, false)
			if recordErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(bindErr, recordErr)
			}
			records = append(records, record)
			failures = append(failures, record)
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				bindErr,
			)
		}
		var entry *rootedpath.EntryAuthority
		var entryErr error
		plannedObservation, _ := item.action.Correlation()
		home := plannedObservation.Namespace()
		executor := options.HostRouteExecutor
		if !home.IsZero() {
			executor = codexhome.BindCodexHome(executor, paths, home)
		}
		prepareCorrelation := func(ctx context.Context, budget *physicalwork.Budget) error {
			if !home.IsZero() {
				if _, err := codexhome.RequireCodexHome(ctx, paths, home); err != nil {
					return err
				}
			}
			entry, err := stateAuthority.EntryForCommit()
			if err != nil {
				return err
			}
			options.markAttempted()
			commit := func(entry *rootedpath.EntryAuthority) (durable.Snapshot, error) {
				return execute.CommitPendingCarrierInstalls(ctx, storagecommit.Adapter{}, entry, nextState, owner, []reconciliation.RelationAction{item.action}, options.physicalStateCodec)
			}
			if budget == nil {
				nextState, err = commit(entry)
			} else {
				nextState, err = options.nativeInvocations.commitCorrelation(ctx, budget, commit)
			}
			if err != nil {
				return fmt.Errorf("persist pending carrier install: %w", err)
			}
			return stateAuthority.Validate(ctx)
		}
		var attempt subprocess.CommandAttemptResult
		var bindingReleaseErr error
		if options.nativeInvocations != nil {
			var observed bool
			attemptedPhase = phase
			attempt, observed, bindingReleaseErr = options.nativeInvocations.execute(ctx, executor, item.command.AttemptRequest(), binding, prepareCorrelation)
			if bindingReleaseErr != nil {
				if observed {
					classified, classifyErr := assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
						Subject: item.command.Subject(), RouteRequest: item.command.RouteRequest(), Attempt: observedHostRouteAttempt(attempt),
						Observation: assurancehostroute.ObservationUnavailable(assurancehostroute.ResultReasonObservationUnavailable), RequiredPostcondition: installRelationPostcondition(item.action),
					})
					if classifyErr != nil {
						return nextState, globalCarrierClaims, records, errors.Join(bindingReleaseErr, classifyErr)
					}
					record, err := durableAttemptFromHostRouteResult(item.action, classified, false)
					if err != nil {
						return nextState, globalCarrierClaims, records, errors.Join(bindingReleaseErr, err)
					}
					records = append(records, record)
				}
				return nextState, globalCarrierClaims, records, bindingReleaseErr
			}
		} else {
			if err := prepareCorrelation(ctx, nil); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(err, binding.Close())
			}
			attempt, bindingReleaseErr = executeHostRouteAttempt(ctx, executor, item.command.AttemptRequest(), binding)
		}
		attemptedPhase = phase
		if authorityErr := stateAuthority.Validate(ctx); authorityErr != nil {
			if errors.Is(authorityErr, context.Canceled) || errors.Is(authorityErr, context.DeadlineExceeded) {
				return nextState, globalCarrierClaims, records, errors.Join(authorityErr, bindingReleaseErr)
			}
			result, classifyErr := assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
				Subject:      item.command.Subject(),
				RouteRequest: item.command.RouteRequest(),
				Attempt:      observedHostRouteAttempt(attempt),
				Observation: assurancehostroute.ObservationUnavailable(
					assurancehostroute.ResultReasonObservationUnavailable,
				),
				RequiredPostcondition: installRelationPostcondition(item.action),
			})
			if classifyErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(authorityErr, classifyErr, bindingReleaseErr)
			}
			record, recordErr := durableAttemptFromHostRouteResult(item.action, result, true)
			if recordErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(authorityErr, recordErr, bindingReleaseErr)
			}
			records = append(records, record)
			failures = append(failures, record)
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				fmt.Errorf("validate StateDir after host route[%d]: %w", index, authorityErr),
				bindingReleaseErr,
			)
		}
		observation := assurancehostroute.ObservationUnavailable(assurancehostroute.ResultReasonObservationUnavailable)
		if options.HostRouteObserver != nil {
			observation = options.HostRouteObserver(
				ctx,
				item.command,
				nextState.PendingCarrierInstalls(),
				append(
					nextState.ManagedCarrierClaims(),
					globalCarrierClaims.Claims()...,
				),
			)
		}
		result, classifyErr := assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
			Subject:               item.command.Subject(),
			RouteRequest:          item.command.RouteRequest(),
			Attempt:               observedHostRouteAttempt(attempt),
			Observation:           observation,
			RequiredPostcondition: installRelationPostcondition(item.action),
		})
		if classifyErr != nil {
			classificationFailure := fmt.Errorf(
				"classify host route post-attempt observation: %w",
				classifyErr,
			)
			fallbackResult, fallbackErr := assurancehostroute.ClassifyResult(assurancehostroute.ResultInput{
				Subject:      item.command.Subject(),
				RouteRequest: item.command.RouteRequest(),
				Attempt:      observedHostRouteAttempt(attempt),
				Observation: assurancehostroute.ObservationUnavailable(
					assurancehostroute.ResultReasonObservationParseFailed,
				),
				RequiredPostcondition: installRelationPostcondition(item.action),
			})
			if fallbackErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(classificationFailure, fallbackErr, bindingReleaseErr)
			}
			rootErr := validateHostRouteProjectRoot(options, paths.ManifestRoot)
			if rootErr != nil {
				record, recordErr := durableAttemptFromHostRouteResult(
					item.action,
					fallbackResult,
					true,
				)
				if recordErr != nil {
					return nextState, globalCarrierClaims, records, errors.Join(
						classificationFailure,
						recordErr,
						rootErr,
						bindingReleaseErr,
					)
				}
				records = append(records, record)
				failures = append(failures, record)
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					rootErr,
					bindingReleaseErr,
				)
			}
			if err := stateAuthority.Validate(ctx); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					classificationFailure,
					err,
					bindingReleaseErr,
				)
			}
			entry, entryErr := stateAuthority.EntryForCommit()
			if entryErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					classificationFailure,
					entryErr,
					bindingReleaseErr,
				)
			}
			nextState, err = execute.CommitRetiredPendingCarrierInstall(
				ctx,
				storagecommit.Adapter{},
				entry,
				nextState,
				owner,
				item.action,
				options.physicalStateCodec,
			)
			if err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					classificationFailure,
					fmt.Errorf("retire completed carrier install: %w", err),
					bindingReleaseErr,
				)
			}
			record, recordErr := durableAttemptFromHostRouteResult(
				item.action,
				fallbackResult,
				false,
			)
			if recordErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(classificationFailure, recordErr, bindingReleaseErr)
			}
			records = append(records, record)
			failures = append(failures, record)
			if err := stateAuthority.Validate(ctx); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					err,
					bindingReleaseErr,
				)
			}
			entry, entryErr = stateAuthority.EntryForCommit()
			if entryErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					entryErr,
					bindingReleaseErr,
				)
			}
			nextState, err = execute.CommitHostRouteAttempts(
				ctx,
				storagecommit.Adapter{},
				entry,
				nextState,
				[]durableattempt.HostRouteAttempt{record},
				options.physicalStateCodec,
			)
			if err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					fmt.Errorf("persist host route attempt record: %w", err),
					bindingReleaseErr,
				)
			}
			if err := stateAuthority.Validate(ctx); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					err,
					bindingReleaseErr,
				)
			}
			if err := validateHostRouteProjectRoot(options, paths.ManifestRoot); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					err,
					bindingReleaseErr,
				)
			}
			if bindingReleaseErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					classificationFailure,
					fmt.Errorf(
						"release unused host route working-directory authority: %w",
						bindingReleaseErr,
					),
				)
			}
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				classificationFailure,
			)
		}
		rootErr := validateHostRouteProjectRoot(options, paths.ManifestRoot)
		if rootErr != nil {
			record, recordErr := durableAttemptFromHostRouteResult(item.action, result, true)
			if recordErr != nil {
				return nextState, globalCarrierClaims, records, errors.Join(recordErr, rootErr, bindingReleaseErr)
			}
			records = append(records, record)
			failures = append(failures, record)
			return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), rootErr)
		}
		if correlation, observed := observation.Correlation(); observed && result.Class() == assurancehostroute.ResultAttemptedObservedPresent {
			if err := stateAuthority.Validate(ctx); err != nil {
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					err,
					bindingReleaseErr,
				)
			}
			if item.action.CarrierIdentity().ClaimStore() == durablecarrier.ClaimStoreGlobalRegistry {
				plan, planErr := prepareGlobalCarrierPromotionSettlementPlan(
					paths.CarrierClaimRegistryPath,
					nextState,
					globalCarrierClaims,
					item.action,
					correlation,
				)
				if planErr != nil {
					return nextState, globalCarrierClaims, records, errors.Join(
						hostRouteFailuresError(failures),
						planErr,
						bindingReleaseErr,
					)
				}
				nextState, globalCarrierClaims, err = commitObservedGlobalCarrierClaim(
					ctx,
					paths,
					stateAuthority,
					nextState,
					globalCarrierClaims,
					item.action,
					correlation,
					plan,
					options,
				)
			} else {
				entry, entryErr := stateAuthority.EntryForCommit()
				if entryErr != nil {
					return nextState, globalCarrierClaims, records, errors.Join(
						hostRouteFailuresError(failures),
						entryErr,
						bindingReleaseErr,
					)
				}
				nextState, err = execute.CommitObservedProjectCarrierClaim(
					ctx,
					storagecommit.Adapter{},
					entry,
					nextState,
					item.action,
					correlation,
					options.physicalStateCodec,
				)
			}
			if err != nil {
				record, recordErr := durableAttemptFromHostRouteResult(item.action, result, false)
				if recordErr == nil {
					records = append(records, record)
					if hostRouteResultFailed(result) {
						failures = append(failures, record)
					}
				}
				return nextState, globalCarrierClaims, records, errors.Join(
					hostRouteFailuresError(failures),
					recordErr,
					fmt.Errorf("persist observed carrier claim: %w", err),
					bindingReleaseErr,
				)
			}
		}
		if err := stateAuthority.Validate(ctx); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				err,
				bindingReleaseErr,
			)
		}
		entry, entryErr = stateAuthority.EntryForCommit()
		if entryErr != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				entryErr,
				bindingReleaseErr,
			)
		}
		nextState, err = execute.CommitRetiredPendingCarrierInstall(
			ctx,
			storagecommit.Adapter{},
			entry,
			nextState,
			owner,
			item.action,
			options.physicalStateCodec,
		)
		if err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				fmt.Errorf("retire completed carrier install: %w", err),
				bindingReleaseErr,
			)
		}
		record, recordErr := durableAttemptFromHostRouteResult(item.action, result, false)
		if recordErr != nil {
			return nextState, globalCarrierClaims, records, errors.Join(recordErr, bindingReleaseErr)
		}
		records = append(records, record)
		if hostRouteResultFailed(result) {
			failures = append(failures, record)
		}
		if err := stateAuthority.Validate(ctx); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				err,
				bindingReleaseErr,
			)
		}
		entry, entryErr = stateAuthority.EntryForCommit()
		if entryErr != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				entryErr,
				bindingReleaseErr,
			)
		}
		nextState, err = execute.CommitHostRouteAttempts(
			ctx,
			storagecommit.Adapter{},
			entry,
			nextState,
			[]durableattempt.HostRouteAttempt{record},
			options.physicalStateCodec,
		)
		if err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), fmt.Errorf("persist host route attempt record: %w", err), bindingReleaseErr)
		}
		if err := stateAuthority.Validate(ctx); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				err,
				bindingReleaseErr,
			)
		}
		if err := validateHostRouteProjectRoot(options, paths.ManifestRoot); err != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				err,
				bindingReleaseErr,
			)
		}
		if bindingReleaseErr != nil {
			return nextState, globalCarrierClaims, records, errors.Join(hostRouteFailuresError(failures), fmt.Errorf("release unused host route working-directory authority: %w", bindingReleaseErr))
		}
		declarationErr := options.executionGuard.requireDeclarationsCurrent(
			ctx,
			"after "+phase,
		)
		attemptedPhase = ""
		if declarationErr != nil {
			return nextState, globalCarrierClaims, records, errors.Join(
				hostRouteFailuresError(failures),
				declarationErr,
			)
		}
	}
	return nextState, globalCarrierClaims, records, hostRouteFailuresError(failures)
}

func executeHostRouteAttempt(
	ctx context.Context,
	executor subprocess.CommandExecutor, request subprocess.CommandAttemptRequest, binding subprocess.WorkingDirectoryBinding,
) (subprocess.CommandAttemptResult, error) {
	transferred := false
	attempt := executor.ExecuteInWorkingDirectory(
		ctx,
		request,
		func() (subprocess.WorkingDirectoryBinding, error) {
			transferred = true
			return binding, nil
		},
	)
	if transferred {
		return attempt, nil
	}
	return attempt, binding.Close()
}

func hostRouteFailuresError(records []durableattempt.HostRouteAttempt) error {
	if len(records) == 0 {
		return nil
	}
	return hostRouteExecutionError{records: records}
}

type preparedHostRoute struct {
	action  reconciliation.RelationAction
	command executehostroute.Command
}

type hostRouteExecutionError struct {
	records []durableattempt.HostRouteAttempt
}

func (err hostRouteExecutionError) Error() string {
	if len(err.records) == 0 {
		return "host route attempt failed"
	}
	parts := make([]string, 0, len(err.records))
	for _, record := range err.records {
		parts = append(parts, fmt.Sprintf(
			"%s/%s %q: %s/%s",
			record.Subject().Kind(),
			record.Subject().Namespace(),
			record.Subject().Key(),
			record.ResultClass(),
			record.Reason(),
		))
	}
	return "host route attempt failed: " + strings.Join(parts, "; ")
}

func (err hostRouteExecutionError) BoundedErrorEvidence(maximumRunes int) (string, bool) {
	if maximumRunes <= 0 {
		return "", len(err.records) != 0
	}
	var builder strings.Builder
	remaining := maximumRunes
	write := func(value string) bool {
		for _, character := range value {
			if remaining == 0 {
				return false
			}
			builder.WriteRune(character)
			remaining--
		}
		return true
	}
	if !write("host route attempt failed") {
		return builder.String(), true
	}
	for index, record := range err.records {
		separator := ": "
		if index != 0 {
			separator = "; "
		}
		for _, part := range []string{
			separator,
			string(record.ResultClass()),
			"/",
			string(record.Reason()),
		} {
			if write(part) {
				continue
			}
			return builder.String(), true
		}
	}
	return builder.String(), false
}

func durableAttemptFromHostRouteResult(
	action reconciliation.RelationAction,
	result assurancehostroute.Result,
	workDirAuthorityLost bool,
) (durableattempt.HostRouteAttempt, error) {
	return assurancehostroute.NewDurableAttempt(assurancehostroute.DurableAttemptInput{
		Result:               result,
		Target:               action.Target(),
		Scope:                action.Scope(),
		Operation:            lock.OperationInstall,
		WorkDirAuthorityLost: workDirAuthorityLost,
	})
}

func durableAttemptFromHostRoutePreflight(
	action reconciliation.RelationAction,
	err error,
	observedAt time.Time,
) (durableattempt.HostRouteAttempt, error) {
	subject := action.Subject()
	route := action.RouteRequest()
	class := durableattempt.HostRouteResultBlockedPreflight
	reason := durableattempt.HostRouteReasonPreflightFailed
	var validationErr *executehostroute.ValidationError
	if errors.As(err, &validationErr) {
		reason = durableattempt.HostRouteResultReason(validationErr.Code())
		switch validationErr.Code() {
		case executehostroute.ReasonUnsupportedSource:
			class = durableattempt.HostRouteResultUnsupportedSource
		case executehostroute.ReasonUnsupportedScope:
			class = durableattempt.HostRouteResultUnsupportedScope
		default:
			class = durableattempt.HostRouteResultBlockedPreflight
		}
	}
	return durableattempt.NewHostRouteAttempt(durableattempt.HostRouteAttemptInput{
		Subject:          subject,
		Target:           action.Target(),
		Scope:            action.Scope(),
		Operation:        lock.OperationInstall,
		RouteID:          route.RouteID(),
		RouteRequestHash: route.CanonicalRequestHash(),
		ObservedAt:       observedAt,
		ResultClass:      class,
		Reason:           reason,
		AttemptObserved:  false,
		Observation:      observerelation.ObservationNotObserved,
		Postcondition:    observerelation.PostconditionNotObserved,
	})
}

func hostRouteResultFailed(result assurancehostroute.Result) bool {
	switch result.Class() {
	case assurancehostroute.ResultFailed,
		assurancehostroute.ResultAttemptedObservedAbsent,
		assurancehostroute.ResultAmbiguousObservation,
		assurancehostroute.ResultBlocked:
		return true
	default:
		return false
	}
}

func observedHostRouteAttempt(result subprocess.CommandAttemptResult) assurancehostroute.AttemptFact {
	return assurancehostroute.ObservedAttempt(
		result,
		assurancehostroute.AttemptReason(result.Reason()),
	)
}
