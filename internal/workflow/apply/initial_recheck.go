package apply

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
)

type initialApplyRecheck struct {
	plan      commandPlan
	authority applyAuthorityEvidence
	request   CommandInput
}

// recheckInitialApply narrows a qualified plan before the first host effect.
// Once a phase has started, its own settlement and continuation rules apply.
func recheckInitialApply(
	ctx context.Context,
	execution preparedExecution,
	request CommandInput,
	options ExecuteOptions,
	guard applyExecutionGuard,
) (_ initialApplyRecheck, returnErr error) {
	approved := execution.planned
	refuse := func(result CommandResult, err error) (initialApplyRecheck, error) {
		return initialApplyRecheck{plan: commandPlan{result: result}}, err
	}
	approvedOperation, approvedAuthority := execution.operationEvidence, execution.authorityEvidence
	if request.ConflictPolicy != StrictConflicts {
		request.conflictDiscovery = newConflicts
	}
	reapproved := false
	assessor := readinessAssessor(previewReadiness)
	if approved.nativePlan != nil {
		assessor = retainedReadiness
	}

	var current commandPlan
	keep := false
	defer func() {
		if !keep {
			current.projectRoot = nil
			returnErr = errors.Join(returnErr, closeCommandPlan(&current))
		}
	}()
	for {
		if err := guard.requireDeclarationsCurrent(ctx, "initial apply replan"); err != nil {
			return initialApplyRecheck{}, err
		}
		var err error
		current, err = planReadinessAtPathsWithAssessor(
			ctx, request.requalifyHookAssetsFrom(approved), execution.operationContext, approved.context.Paths,
			&approved.barrier, nil, assessor,
		)
		if err != nil {
			return refuse(approved.result, staleApplyError(options.PlanWasDisclosed, err))
		}
		if !approved.context.PersistenceEpoch.MissingState().Equal(current.context.PersistenceEpoch.MissingState()) {
			return initialApplyRecheck{}, staleApplyError(options.PlanWasDisclosed, nil)
		}
		failureResult := current.result
		if len(current.result.DeferredOutputs) != len(request.deferredOutputs) {
			failureResult = approved.result
		}
		if err := rejectLocalSourceMutationOverlap(current); err != nil {
			return refuse(failureResult, staleApplyError(options.PlanWasDisclosed, err))
		}
		if err := rejectUnsupportedCommandPlan(current); err != nil {
			return refuse(failureResult, staleApplyError(options.PlanWasDisclosed, err))
		}
		if err := rejectBlockedCarrierHandoffPlan(current.assessment.Reconciliation); err != nil {
			return refuse(failureResult, staleApplyError(options.PlanWasDisclosed, err))
		}
		if !slices.EqualFunc(approved.preserved, current.preserved, preservedReleasePath.equal) {
			return refuse(approved.result, staleApplyError(options.PlanWasDisclosed, nil))
		}
		current.projectRoot = approved.projectRoot
		operation, err := applyOperationFingerprint(current, execution.operationContext)
		if err != nil {
			return refuse(approved.result, staleApplyError(options.PlanWasDisclosed, err))
		}
		authority, err := buildApplyAuthorityEvidence(ctx, current)
		if err != nil {
			return initialApplyRecheck{}, fmt.Errorf("derive current apply mutation authority: %w", err)
		}

		newlyDeferred := current.result.DeferredOutputs[len(request.deferredOutputs):]
		if len(newlyDeferred) != 0 || reapproved {
			if err := requireUnchangedApplyRemainder(approved, current, approvedAuthority, authority, newlyDeferred); err != nil {
				return refuse(approved.result, staleApplyError(options.PlanWasDisclosed, err))
			}
		} else if !approvedOperation.Equal(operation) ||
			!approvedAuthority.authorityFingerprint.Equal(authority.authorityFingerprint) ||
			!slices.Equal(approvedAuthority.routeReadDomains, authority.routeReadDomains) {
			return initialApplyRecheck{}, staleApplyError(options.PlanWasDisclosed, nil)
		}
		if binding := execution.planned.result.PreviewFingerprint; binding != "" {
			fingerprint, err := namedApplyApprovalFingerprint(current, operation, authority)
			if err != nil || fingerprint.Hex() != binding {
				return refuse(approved.result, staleApplyError(options.PlanWasDisclosed, err))
			}
		}

		request.deferredOutputs = current.result.DeferredOutputs
		request.selectedProjections = current.context.SelectedProjections
		if len(newlyDeferred) == 0 || request.ConflictPolicy == IgnoreConflicts {
			request.conflictDiscovery = fixedDeferrals
			keep = true
			return initialApplyRecheck{plan: current, authority: authority, request: request}, nil
		}
		if options.ResolveNewConflicts == nil {
			return initialApplyRecheck{}, staleApplyError(options.PlanWasDisclosed, nil)
		}
		choice, err := options.ResolveNewConflicts(ctx, slices.Clone(newlyDeferred))
		if err != nil {
			return refuse(approved.result, fmt.Errorf("confirm newly deferred outputs: %w", err))
		}
		switch choice {
		case DeferShownConflicts:
		case IgnoreNewConflicts:
			request.ConflictPolicy = IgnoreConflicts
		case StopForConflicts:
			return refuse(approved.result, context.Canceled)
		default:
			return initialApplyRecheck{}, fmt.Errorf("unknown conflict choice")
		}

		// Consent can take time. A new observation can narrow this approved
		// remainder further, but never bring back one of these exclusions.
		approved, approvedOperation, approvedAuthority = current, operation, authority
		current.projectRoot = nil
		if err := closeCommandPlan(&current); err != nil {
			return initialApplyRecheck{}, err
		}
		reapproved = true
	}
}

func requireUnchangedApplyRemainder(
	approved, current commandPlan,
	before, after applyAuthorityEvidence,
	newlyDeferred []DeferredOutput,
) error {
	covered, err := before.coversRemainder(after)
	if err != nil {
		return err
	}
	if !approved.assessment.CurrentState.Equal(current.assessment.CurrentState) ||
		!slices.EqualFunc(approved.assessment.Reconciliation.NativeNarrowings(), current.assessment.Reconciliation.NativeNarrowings(), reconcile.NativeNarrowingAction.Equal) ||
		!covered {
		return fmt.Errorf("the remaining apply work has different state or authority")
	}
	excluding, err := deferOutputProjections(newlyDeferred)
	if err != nil {
		return err
	}
	prior, err := applyRemainderFingerprint(approved, excluding, after.documentWriteRequests)
	if err != nil {
		return err
	}
	fresh, err := applyRemainderFingerprint(current, reconcile.SelectedProjections{}, after.documentWriteRequests)
	if err != nil {
		return err
	}
	if !prior.Equal(fresh) {
		return fmt.Errorf("the remaining apply work has changed")
	}
	return nil
}

func applyRemainderFingerprint(
	plan commandPlan,
	selection reconcile.SelectedProjections,
	writes []mutation.PhysicalAuthorityRequest,
) (mutation.OperationFingerprint, error) {
	identity, err := applyOperationIdentity(plan, reconcile.ContextApply)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}

	direct, err := directApplyRemainder(plan, selection, writes)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	identity.ManagedPaths, identity.Aggregates = nil, nil
	payload, err := marshalApplyFingerprintProjection(struct {
		Plan   operationplan.ApplyIdentityInput
		Direct directApplyRemainderFacts
	}{identity, direct})
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return mutation.NewOperationFingerprint(payload), nil
}

type directApplyRemainderFacts struct {
	Managed    []managedPathFingerprintFacts
	Scripts    []scriptApproval
	Aggregates []aggregateRemainderFact
	Modes      []operationplan.NamedApplyFileMode
	Protection []operationplan.DocumentApprovalProtection
}

func directApplyRemainder(
	plan commandPlan,
	selection reconcile.SelectedProjections,
	writes []mutation.PhysicalAuthorityRequest,
) (directApplyRemainderFacts, error) {
	managed := remainingPathFacts(plan.assessment.Reconciliation.ManagedPaths(), selection)
	scripts := scriptApprovals(plan.assessment.RemainingScriptChanges(selection), false)
	aggregates, err := aggregateRemainderFacts(plan.assessment.Reconciliation.Aggregates(), selection)
	if err != nil {
		return directApplyRemainderFacts{}, err
	}
	protection, err := nativeWriteProtections(plan, writes)
	if err != nil {
		return directApplyRemainderFacts{}, err
	}
	return directApplyRemainderFacts{managed, scripts, aggregates, applyFileModes(plan, selection), protection}, nil
}

type aggregateRemainderFact struct {
	BeforeExists  bool
	AfterExists   bool
	Preconditions []aggregatePreconditionFingerprintFacts
	Projections   []aggregateProjectionFingerprintFacts
}

func aggregateRemainderFacts(
	decisions []reconcile.AggregateDecision,
	selection reconcile.SelectedProjections,
) ([]aggregateRemainderFact, error) {
	var remaining []aggregateRemainderFact
	for _, row := range aggregateFingerprintRows(decisions) {
		part := aggregateRemainderFact{
			BeforeExists: row.BeforeExists, AfterExists: row.AfterExists, Preconditions: row.Preconditions,
		}
		for _, projection := range row.Projections {
			retained, excluded := false, false
			for _, member := range projection.Subjects {
				if selection.Excludes(member.Subject) {
					excluded = true
				} else {
					retained = true
				}
			}
			if retained && excluded {
				return nil, fmt.Errorf("cannot split one managed contribution")
			}
			if !excluded {
				part.Projections = append(part.Projections, projection)
			}
		}
		if len(part.Projections) != 0 {
			remaining = append(remaining, part)
		}
	}
	return remaining, nil
}
