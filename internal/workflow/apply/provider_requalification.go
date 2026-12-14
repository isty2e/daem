package apply

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
)

type providerRemainderBasis struct {
	approved  commandPlan
	authority applyAuthorityEvidence
	reserved  applyStateDirEffectPlan
	actions   []reconcile.RelationAction
	state     durable.Snapshot
	claims    durablecarrier.GlobalCarrierClaims
	stable    mutation.OperationFingerprint
	purpose   reconcile.OperationContext
}

type providerRemainderPlan struct {
	plan      commandPlan
	authority applyAuthorityEvidence
	schedule  applyForwardEffectSchedule
}

type qualifiedProviderRemainder struct {
	providerRemainderPlan
	leases         *mutation.LeaseSet
	revisions      mutation.RevisionSet
	approvedReport *CommandResult
}

// The provider has settled before this boundary. Only the unstarted plan is
// requalified, using the same recovery authority and reserved forward work.
func requalifySettledProviderRemainder(
	ctx context.Context,
	basis providerRemainderBasis,
	request CommandInput,
	store mutation.Store,
	guard applyExecutionGuard,
	validateReservedBarrier func(context.Context) error,
	resolveConflicts ConflictAuthorizer,
	disclosed bool,
) (qualifiedProviderRemainder, error) {
	request.RelationObservations = nil
	if request.ConflictPolicy != StrictConflicts {
		request.conflictDiscovery = newConflicts
	}

	// The original schedule reserves these three checks for the normal pass.
	// A renewed decision requires extra read-only observations, not a second
	// forward reservation. Those checks use the retained planning authority.
	scanBarrier, leaseBarrier, leasedScanBarrier := validateReservedBarrier, validateReservedBarrier, validateReservedBarrier
	planningBarrier := basis.approved.barrier.Validate
	var result qualifiedProviderRemainder
	accept := func(next providerRemainderPlan) error {
		if request.ConflictPolicy == OfferConflicts {
			if resolveConflicts == nil {
				return staleApplyError(disclosed, nil)
			}
			newDeferrals := next.plan.result.DeferredOutputs[len(request.deferredOutputs):]
			choice, err := resolveConflicts(ctx, slices.Clone(newDeferrals))
			if err != nil {
				return fmt.Errorf("confirm newly deferred outputs: %w", err)
			}
			switch choice {
			case DeferShownConflicts:
			case IgnoreNewConflicts:
				request.ConflictPolicy = IgnoreConflicts
			case StopForConflicts:
				return context.Canceled
			default:
				return fmt.Errorf("unknown conflict choice")
			}
		}
		request.deferredOutputs = next.plan.result.DeferredOutputs
		request.selectedProjections = next.plan.context.SelectedProjections
		result.approvedReport = &next.plan.result
		return nil
	}
	for {
		if err := guard.requireDeclarationsCurrent(ctx, "post-provider replan"); err != nil {
			return result, err
		}
		refreshed, err := basis.observe(ctx, request, scanBarrier, disclosed)
		scanBarrier = planningBarrier
		if err != nil {
			return result, err
		}
		if len(refreshed.plan.result.DeferredOutputs) > len(request.deferredOutputs) {
			if err := accept(refreshed); err != nil {
				return result, err
			}
			continue
		}

		leased, err := basis.rebind(ctx, request, store, guard, refreshed, leaseBarrier, leasedScanBarrier, disclosed)
		leaseBarrier, leasedScanBarrier = planningBarrier, planningBarrier
		if err != nil {
			return result, err
		}
		if leased.leases != nil {
			return leased, nil
		}
		// The leased observation found a separable conflict. Release the old
		// scope before asking, and acquire the newly selected scope afresh.
		if err := accept(leased.providerRemainderPlan); err != nil {
			return result, err
		}
	}
}

func (basis providerRemainderBasis) observe(
	ctx context.Context,
	request CommandInput,
	validateBarrier func(context.Context) error,
	disclosed bool,
) (providerRemainderPlan, error) {
	approved := basis.approved
	fresh, err := planReadinessAtPathsWithBarrierValidation(
		ctx, request.requalifyHookAssetsFrom(approved), basis.purpose, approved.context.Paths, &approved.barrier, validateBarrier,
	)
	if err != nil {
		return providerRemainderPlan{}, providerPhaseStale(disclosed, "replan after MCP provider prerequisite", err)
	}
	if fresh.pathRelease != nil {
		return providerRemainderPlan{}, providerPhaseStale(disclosed, "MCP provider prerequisite introduced a management release", nil)
	}
	fresh.preserved = approved.preserved
	fresh.projectRoot = approved.projectRoot
	fresh.handoffReservation = approved.handoffReservation
	newDeferrals := fresh.result.DeferredOutputs[len(approved.result.DeferredOutputs):]
	if len(newDeferrals) != 0 {
		// A consumer can be deferred after its provider was installed.
		// Keep the provider in the settled prefix, not in the final routes.
		fresh.settledProviderCarriers = providerCarrierSubjects(approved)
	}
	if err := validatePostProviderPlan(fresh); err != nil {
		return providerRemainderPlan{}, err
	}
	if err := requireCurrentMCPProviders(fresh.assessment.MCPProviders); err != nil {
		return providerRemainderPlan{}, err
	}
	authority, err := buildApplyAuthorityEvidence(ctx, fresh)
	if err != nil {
		return providerRemainderPlan{}, fmt.Errorf("derive post-provider apply authority: %w", err)
	}
	var covered bool
	if len(newDeferrals) != 0 {
		covered, err = basis.authority.coversRemainder(authority)
		if err != nil {
			return providerRemainderPlan{}, err
		}
	} else {
		covered = operationplan.FactsCover(basis.authority.facts, authority.facts)
	}
	if !covered {
		return providerRemainderPlan{}, providerPhaseStale(disclosed, "MCP provider prerequisite expanded apply authority", nil)
	}

	var schedule applyForwardEffectSchedule
	if len(newDeferrals) == 0 {
		stable, err := providerStableFingerprint(fresh, basis.purpose)
		if err != nil || !basis.stable.Equal(stable) {
			return providerRemainderPlan{}, providerPhaseStale(disclosed, "disclosed non-provider plan changed after MCP provider prerequisite", err)
		}
		schedule, err = equivalentProviderFinalSchedule(basis.reserved.schedule.finalBinding(), fresh, basis.actions)
		if err != nil {
			return providerRemainderPlan{}, providerPhaseStale(disclosed, "MCP provider prerequisite changed the reserved apply effect schedule", err)
		}
	} else {
		schedule, err = basis.qualifyNarrowed(fresh, authority, newDeferrals)
		if err != nil {
			return providerRemainderPlan{}, providerPhaseStale(disclosed, "cannot narrow the remaining work after the MCP provider prerequisite", err)
		}
	}
	return providerRemainderPlan{plan: fresh, authority: authority, schedule: schedule}, nil
}

func (basis providerRemainderBasis) qualifyNarrowed(
	fresh commandPlan,
	authority applyAuthorityEvidence,
	deferred []DeferredOutput,
) (applyForwardEffectSchedule, error) {
	approved := basis.approved
	if fresh.nativePlan != nil {
		return applyForwardEffectSchedule{}, fmt.Errorf("the completed and pending phases do not have an ordinary direct-work boundary")
	}
	if !basis.state.Equal(fresh.assessment.CurrentState) ||
		!basis.claims.Equal(fresh.assessment.GlobalCarrierClaims) ||
		!maps.Equal(providerCarrierSubjects(approved), providerCarrierSubjects(fresh)) ||
		!slices.Equal(routeWorks(approved.assessment.CurrentState, basis.actions), routeWorks(fresh.assessment.CurrentState, basis.actions)) {
		return applyForwardEffectSchedule{}, fmt.Errorf("the settled provider evidence changed")
	}
	excluded, err := deferOutputProjections(deferred)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	was, err := providerRemainderFingerprint(approved, basis.purpose, excluded, authority.documentWriteRequests)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	now, err := providerRemainderFingerprint(fresh, basis.purpose, reconcile.SelectedProjections{}, authority.documentWriteRequests)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if !was.Equal(now) {
		return applyForwardEffectSchedule{}, fmt.Errorf("the other disclosed work changed")
	}
	return bindReducedOrdinarySchedule(fresh, basis.actions, basis.reserved)
}

func requireStableNativeProviderRemainder(
	approved commandPlan,
	fresh *commandPlan,
	purpose reconcile.OperationContext,
	exact mutation.OperationFingerprint,
) error {
	newly := fresh.result.DeferredOutputs[len(approved.result.DeferredOutputs):]
	if len(newly) != 0 {
		fresh.settledProviderCarriers = providerCarrierSubjects(approved)
	}
	if err := validatePostProviderPlan(*fresh); err != nil {
		return err
	}
	if err := requireCurrentMCPProviders(fresh.assessment.MCPProviders); err != nil {
		return err
	}
	if len(newly) == 0 {
		observed, err := providerStableFingerprint(*fresh, purpose)
		if err != nil {
			return err
		}
		if !exact.Equal(observed) {
			return fmt.Errorf("the native provider's remaining work changed")
		}
		return nil
	}
	if !maps.Equal(providerCarrierSubjects(approved), providerCarrierSubjects(*fresh)) {
		return fmt.Errorf("deferring the conflict changes the settled providers")
	}
	excluded, err := deferOutputProjections(newly)
	if err != nil {
		return err
	}
	before, err := providerRemainderFingerprint(approved, purpose, excluded, nil)
	if err != nil {
		return err
	}
	after, err := providerRemainderFingerprint(*fresh, purpose, reconcile.SelectedProjections{}, nil)
	if err != nil {
		return err
	}
	if !before.Equal(after) {
		return fmt.Errorf("deferring the conflict changes other work after the native provider")
	}
	return nil
}

func providerRemainderFingerprint(
	plan commandPlan,
	purpose reconcile.OperationContext,
	excluded reconcile.SelectedProjections,
	writes []mutation.PhysicalAuthorityRequest,
) (mutation.OperationFingerprint, error) {
	stable, err := providerStableIdentity(plan, purpose)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	stable.ManagedPaths, stable.Aggregates = nil, nil
	direct, err := directApplyRemainder(plan, excluded, writes)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	// The stable provider projection excludes its settlement observations.
	// The narrowed schedule must still preserve every pending carrier write.
	retirements := slices.DeleteFunc(plan.assessment.Reconciliation.CarrierAbsences(), func(action carrierabsence.Action) bool {
		return !action.RetiresClaim()
	})
	adoptions := slices.DeleteFunc(plan.assessment.Reconciliation.CarrierAdoptions(), func(action carrieradoption.Action) bool {
		return !action.StateOnly()
	})
	payload, err := marshalApplyFingerprintProjection(struct {
		Stable      operationplan.ProviderStableIdentityInput
		Direct      directApplyRemainderFacts
		Retirements []carrierAbsenceFingerprintFacts
		Adoptions   []carrierAdoptionFingerprintFacts
	}{stable, direct, carrierAbsenceFingerprintRows(retirements), carrierAdoptionFingerprintRows(adoptions)})
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return mutation.NewOperationFingerprint(payload), nil
}

func (basis providerRemainderBasis) rebind(
	ctx context.Context,
	request CommandInput,
	store mutation.Store,
	guard applyExecutionGuard,
	refreshed providerRemainderPlan,
	validateLeaseBarrier, validateScanBarrier func(context.Context) error,
	disclosed bool,
) (result qualifiedProviderRemainder, returnErr error) {
	leases, err := store.Acquire(ctx, refreshed.authority.domains...)
	if err != nil {
		return result, err
	}
	defer func() {
		if result.leases == nil {
			returnErr = errors.Join(returnErr, leases.Release())
		}
	}()
	if err := validateLeaseBarrier(ctx); err != nil {
		return result, err
	}
	if _, err := projectRootFingerprint(refreshed.plan); err != nil {
		return result, providerPhaseStale(disclosed, "project root changed after MCP provider prerequisite", err)
	}
	revisions, err := mutation.CaptureRevisionSet(ctx, refreshed.authority.firstEffectRevisions...)
	if err != nil {
		return result, err
	}
	if err := guard.requireDeclarationsCurrent(ctx, "post-provider leased replan"); err != nil {
		return result, err
	}
	underLease, err := basis.observe(ctx, request, validateScanBarrier, disclosed)
	if err != nil {
		return result, err
	}
	newlyDeferred := underLease.plan.result.DeferredOutputs[len(request.deferredOutputs):]
	if len(newlyDeferred) != 0 {
		if err := requireUnchangedApplyRemainder(refreshed.plan, underLease.plan, refreshed.authority, underLease.authority, newlyDeferred); err != nil {
			return result, providerPhaseStale(disclosed, "remaining apply work changed while acquiring leases", err)
		}
		return qualifiedProviderRemainder{providerRemainderPlan: underLease}, nil
	}
	operation, err := applyOperationFingerprint(refreshed.plan, basis.purpose)
	if err != nil {
		return result, err
	}
	leasedOperation, err := applyOperationFingerprint(underLease.plan, basis.purpose)
	if err != nil || !operation.Equal(leasedOperation) {
		return result, providerPhaseStale(disclosed, "post-provider plan changed while acquiring leases", err)
	}
	if !refreshed.authority.authorityFingerprint.Equal(underLease.authority.authorityFingerprint) {
		return result, providerPhaseStale(disclosed, "post-provider authority changed while acquiring leases", nil)
	}

	if matches, err := revisions.MatchesCurrent(ctx); err != nil {
		return result, err
	} else if !matches {
		return result, providerPhaseStale(disclosed, "post-provider revisions changed before execution", nil)
	}
	if matches, err := leases.DomainsMatchCurrent(ctx); err != nil {
		return result, err
	} else if !matches {
		return result, providerPhaseStale(disclosed, "post-provider mutation domains changed before execution", nil)
	}
	if covered, err := leases.CoversPhysicalAuthority(underLease.authority.documentWrites); err != nil || !covered {
		return result, providerPhaseStale(disclosed, "document view changed under post-provider leases", err)
	}
	if _, err := projectRootFingerprint(underLease.plan); err != nil {
		return result, providerPhaseStale(disclosed, "project root changed under post-provider leases", err)
	}
	if err := guard.requireDeclarationsCurrent(ctx, "final MCP provider replan"); err != nil {
		return result, err
	}
	return qualifiedProviderRemainder{providerRemainderPlan: underLease, leases: leases, revisions: revisions}, nil
}
