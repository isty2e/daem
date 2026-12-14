package apply

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/reconcile"
)

type applyRequalificationPhase uint8

const (
	requalificationAfterNativePrefix applyRequalificationPhase = iota + 1
	requalificationAfterHostRoutes
	requalificationAfterProviders
	requalificationAfterDelegates
	requalificationAfterCarrierHandoff
	requalificationAfterPathRelease
)

func (phase applyRequalificationPhase) label() (string, error) {
	switch phase {
	case requalificationAfterNativePrefix:
		return "post-native-prefix replan", nil
	case requalificationAfterHostRoutes:
		return "post-host-route native suffix", nil
	case requalificationAfterProviders:
		return "post-native-provider replan", nil
	case requalificationAfterDelegates:
		return "post-native-delegate suffix", nil
	case requalificationAfterPathRelease:
		return "post-management-release replan", nil
	case requalificationAfterCarrierHandoff:
		return "post-carrier-handoff replan", nil
	default:
		return "", fmt.Errorf("unknown apply requalification phase")
	}
}

type applyRequalificationInput struct {
	request                   CommandInput
	operationContext          reconcile.OperationContext
	current                   commandPlan
	currentAuthority          applyAuthorityEvidence
	originalOwnership         []observe.OwnershipObservation
	schedule                  applyForwardEffectSchedule
	guard                     applyExecutionGuard
	leases                    *mutation.LeaseSet
	validateBarrier           func(context.Context) error
	stateDirBoundaryValidated bool
	conflicts                 *applyContinuationConflicts
}

type requalifiedApplyPlan struct {
	plan                      commandPlan
	authority                 applyAuthorityEvidence
	revisions                 mutation.RevisionSet
	stateDirBoundaryValidated bool
}

type requalifiedNativePrefix struct {
	continuation applyContinuationPlan
	registry     ownership.Registry
	scope        ownership.DocumentScope
}

type requalifiedNativeSuffix struct {
	input nativeoperation.NativeApplyInput
	plan  applyprogram.Plan
}

// requalifyApplyPlan owns the live-plan handoff. The phase callback proves the
// observed outcome and binds its already-reserved remainder, not new authority.
func requalifyApplyPlan[T any](
	ctx context.Context,
	input applyRequalificationInput,
	phase applyRequalificationPhase,
	qualify func(context.Context, *commandPlan) (T, error),
) (_ requalifiedApplyPlan, _ T, returnErr error) {
	var empty T
	for {
		inspected, remainder, err := inspectApplyRemainder(ctx, input, phase, qualify)
		if err != nil {
			return requalifiedApplyPlan{}, empty, err
		}
		if input.conflicts != nil && len(inspected.plan.result.DeferredOutputs) > len(input.conflicts.approved) {
			reobserve, err := input.conflicts.accept(ctx, inspected.plan, input.guard.planWasDisclosed)
			if err != nil || reobserve {
				inspected.plan.projectRoot = nil
				if err := errors.Join(err, closeCommandPlan(&inspected.plan)); err != nil {
					return requalifiedApplyPlan{}, empty, err
				}
				// Additional observations use the same retained barrier, but
				// do not consume another phase's reserved validation.
				input.validateBarrier = input.current.barrier.Validate
				continue
			}
		}

		previous := input.current
		previous.projectRoot = nil
		if err := closeCommandPlan(&previous); err != nil {
			inspected.plan.projectRoot = nil
			return requalifiedApplyPlan{}, empty, errors.Join(err, closeCommandPlan(&inspected.plan))
		}
		if phase != requalificationAfterPathRelease {
			inspected.plan.result.Reconciliation = input.current.result.Reconciliation
		}
		return inspected, remainder, nil
	}
}

func inspectApplyRemainder[T any](
	ctx context.Context,
	input applyRequalificationInput,
	phase applyRequalificationPhase,
	qualify func(context.Context, *commandPlan) (T, error),
) (_ requalifiedApplyPlan, _ T, returnErr error) {
	var empty T
	label, err := phase.label()
	if err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	if err := input.guard.requireDeclarationsCurrent(ctx, label); err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	request := input.conflicts.applyTo(input.request).requalifyHookAssetsFrom(input.current)
	// The retained invocation can already have reserved ownership or permission
	// records. These are not an orphaned first-run baseline.
	request.ownedRequalification = true
	fresh, err := planReadinessAtPathsWithAssessor(ctx, request, input.operationContext, input.current.context.Paths, &input.current.barrier, input.validateBarrier, retainedReadiness)
	keep := false
	defer func() {
		if !keep {
			fresh.projectRoot = nil
			returnErr = errors.Join(returnErr, closeCommandPlan(&fresh))
		}
	}()
	if err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	if fresh.assessment.Reconciliation.IsProspective() {
		return requalifiedApplyPlan{}, empty, errProspectiveCarrierHandoff
	}
	if fresh.pathRelease != nil {
		return requalifiedApplyPlan{}, empty, staleApplyError(input.guard.planWasDisclosed, fmt.Errorf("a later apply phase cannot start a management release"))
	}
	fresh.preserved = input.current.preserved
	fresh.projectRoot = input.current.projectRoot
	fresh.handoffReservation = input.current.handoffReservation
	fresh.settledProviderCarriers = input.current.settledProviderCarriers
	if phase != requalificationAfterPathRelease && input.schedule.managedSuffix != nil {
		fresh.assessment.Ownership = input.originalOwnership
	}
	if input.conflicts != nil && len(fresh.result.DeferredOutputs) > input.conflicts.initial &&
		phase != requalificationAfterDelegates &&
		!reflect.DeepEqual(delegateFingerprintRows(input.current.assessment.Reconciliation.Delegates()), delegateFingerprintRows(fresh.assessment.Reconciliation.Delegates())) {
		return requalifiedApplyPlan{}, empty, staleApplyError(input.guard.planWasDisclosed, fmt.Errorf("deferring the conflict changes pending delegated work"))
	}
	remainder, err := qualify(ctx, &fresh)
	if err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	authority, err := buildApplyAuthorityEvidence(ctx, fresh)
	if err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	if phase == requalificationAfterPathRelease {
		if err := input.requireReleasedRemainder(ctx, fresh, authority); err != nil {
			return requalifiedApplyPlan{}, empty, staleApplyError(input.guard.planWasDisclosed, err)
		}
	}
	narrowed := input.conflicts != nil && len(fresh.result.DeferredOutputs) > input.conflicts.initial
	revisions, err := qualifyPostEffectAuthority(ctx, phase, input.currentAuthority, authority, input.leases, input.guard.planWasDisclosed, narrowed)
	if err != nil {
		return requalifiedApplyPlan{}, empty, err
	}
	keep = true
	return requalifiedApplyPlan{
		plan: fresh, authority: authority, revisions: revisions,
		stateDirBoundaryValidated: (phase == requalificationAfterHostRoutes || phase == requalificationAfterDelegates) && input.stateDirBoundaryValidated,
	}, remainder, nil
}

type requalificationLeases interface {
	CoversPhysicalAuthority(mutation.PhysicalAuthoritySet) (bool, error)
	MatchCurrentPhysicalRequests(context.Context, ...mutation.PhysicalAuthorityRequest) (bool, error)
}

func qualifyPostEffectAuthority(ctx context.Context, phase applyRequalificationPhase, previous, fresh applyAuthorityEvidence, leases requalificationLeases, disclosed, narrowed bool) (mutation.RevisionSet, error) {
	if _, err := phase.label(); err != nil {
		return mutation.RevisionSet{}, err
	}
	// Prefix settlement and host commands replace identity facts. Their complete
	// observed state/Registry and reserved remainder are checked by the phase.
	// Provider installation must preserve all remaining stable authority facts.
	if phase == requalificationAfterProviders {
		covered := operationplan.FactsCover(previous.facts, fresh.facts)
		if !covered && narrowed {
			var err error
			covered, err = previous.coversRemainder(fresh)
			if err != nil {
				return mutation.RevisionSet{}, err
			}
		}
		if !covered {
			return mutation.RevisionSet{}, staleApplyError(disclosed, nil)
		}
	}
	if covered, err := leases.CoversPhysicalAuthority(fresh.documentWrites); err != nil || !covered {
		return mutation.RevisionSet{}, staleApplyError(disclosed, err)
	}
	if matches, err := leases.MatchCurrentPhysicalRequests(ctx, fresh.metadataRequests...); err != nil || !matches {
		return mutation.RevisionSet{}, staleApplyError(disclosed, err)
	}
	return mutation.CaptureRevisionSet(ctx, fresh.firstEffectRevisions...)
}
