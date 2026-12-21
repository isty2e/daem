package apply

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	"github.com/isty2e/daem/internal/operationplan"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
)

// applyForwardEffectSchedule binds the reserved work across replans. Full and
// final are priced and compared; only the core drives an execution cursor.
type applyForwardEffectSchedule struct {
	full           operationplan.EffectStructure
	final          operationplan.EffectStructure
	continuation   applyContinuationPlan
	handoff        applyContinuationPlan
	effectPlan     applyprogram.Plan
	managedSuffix  *nativeoperation.NativeManagedSuffixShape
	delegateSuffix *nativeoperation.NativeManagedSuffixShape
}

type applyContinuationPlan struct {
	segment                 operationplan.EffectNode
	phaseEstablished        bool
	carrierPhaseEstablished bool
	statefileInitiallyBound bool
	carrierRemovals         []applyCarrierScheduleFact
	finalRoutePlan          applyFinalRoutePlan
	available               bool
}

func (plan applyContinuationPlan) scheduledRemovals() []applyCarrierScheduleFact {
	removals := make([]applyCarrierScheduleFact, 0, len(plan.carrierRemovals))
	for _, removal := range plan.carrierRemovals {
		if removal.mode != applyCarrierScheduleNone {
			removals = append(removals, removal)
		}
	}
	return removals
}

func bindApplyContinuationPlans(reconciliation reconcile.Result, prepared, current applyContinuationPlan) error {
	if err := bindApplyFinalRoutePlans(prepared, current); err != nil {
		return err
	}
	_, err := bindCarrierRemovalPlans(reconciliation.CarrierAbsences(), prepared, current)
	return err
}

func (plan applyContinuationPlan) equal(other applyContinuationPlan) bool {
	if !plan.available || !other.available {
		return plan.available == other.available
	}
	return plan.statefileInitiallyBound == other.statefileInitiallyBound &&
		plan.phaseEstablished == other.phaseEstablished &&
		plan.carrierPhaseEstablished == other.carrierPhaseEstablished &&
		plan.segment.Equal(other.segment) &&
		carrierRemovalScheduleFactsEqual(plan.carrierRemovals, other.carrierRemovals) &&
		plan.finalRoutePlan.equal(other.finalRoutePlan)
}

func carrierRemovalScheduleFactsEqual(
	left []applyCarrierScheduleFact,
	right []applyCarrierScheduleFact,
) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		leftFact := left[index]
		rightFact := right[index]
		if leftFact.ref != rightFact.ref ||
			leftFact.action.Compare(rightFact.action) != 0 ||
			!leftFact.fingerprint.Equal(rightFact.fingerprint) ||
			leftFact.mode != rightFact.mode ||
			leftFact.claimStore != rightFact.claimStore {
			return false
		}
	}
	return true
}

type applyFinalScheduleBinding struct {
	structure operationplan.EffectStructure
	routes    applyFinalRoutePlan
}

func (schedule applyForwardEffectSchedule) finalBinding() applyFinalScheduleBinding {
	return applyFinalScheduleBinding{
		structure: schedule.final,
		routes:    schedule.continuation.finalRoutePlan,
	}
}

func equivalentFinalSchedule(
	reserved applyFinalScheduleBinding,
	current commandPlan,
) (applyForwardEffectSchedule, error) {
	applyInput, err := applyEffectInput(current)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	currentSchedule, err := compileApplyForwardEffectSchedule(
		current,
		applyInput,
	)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if !reserved.structure.Equal(currentSchedule.final) ||
		!reserved.routes.equal(currentSchedule.continuation.finalRoutePlan) {
		return applyForwardEffectSchedule{}, fmt.Errorf(
			"reserved and current final apply effect plans differ",
		)
	}
	return currentSchedule, nil
}

func bindReducedOrdinarySchedule(fresh commandPlan, reserved applyStateDirEffectPlan) (applyForwardEffectSchedule, error) {
	current, err := stateDirEffectPlanFor(fresh)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if !slices.EqualFunc(reserved.schedule.continuation.finalRoutePlan.routes, current.schedule.continuation.finalRoutePlan.routes, applyRouteScheduleFactsEqual) {
		return applyForwardEffectSchedule{}, fmt.Errorf("the remaining host routes changed")
	}
	if !reserved.demand.Covers(current.demand) {
		return applyForwardEffectSchedule{}, fmt.Errorf("the narrowed work exceeds the reserved apply capacity")
	}
	return current.schedule, nil
}

// A narrowed native actor program binds inside its original slots. Recompile
// the surrounding work with those same slots, so deferral cannot change what
// carrier, order, or delegate work the containing reservation authorizes.
func bindNativeReservedContinuation(
	fresh commandPlan,
	reserved applyStateDirEffectPlan,
) (applyForwardEffectSchedule, error) {
	input, err := applyScheduleInputFor(fresh, fresh.assessment.CurrentState, operationplan.EffectSequence(), false)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	input.managedSuffix = reserved.schedule.managedSuffix
	input.delegateSuffix = reserved.schedule.delegateSuffix
	schedule, err := compileApplySchedule(input)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if !reserved.schedule.final.Equal(schedule.final) || !reserved.schedule.continuation.equal(schedule.continuation) {
		return applyForwardEffectSchedule{}, fmt.Errorf("deferral changes work outside the reserved native suffix")
	}
	schedule.effectPlan = reserved.schedule.effectPlan
	schedule.managedSuffix = input.managedSuffix
	schedule.delegateSuffix = input.delegateSuffix
	return schedule, nil
}

func compileApplyForwardEffectSchedule(
	current commandPlan,
	applyInput execute.ApplyInput,
) (applyForwardEffectSchedule, error) {
	effectPlan, err := prepareCommandApplyEffectPlan(current, applyInput)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	input, err := applyScheduleInputFor(
		current,
		applyInput.CurrentState,
		effectPlan.Segment(),
		effectPlan.Changed(),
	)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if current.nativePlan != nil && current.nativePlan.opaque {
		if effectPlan.Changed() {
			prefix := effectPlan.Segment()
			input.positivePrefix = &prefix
		}
		input.core, input.coreChanged = operationplan.EffectSequence(), false
		full, err := nativeApplyInputFor(current)
		if err != nil {
			return applyForwardEffectSchedule{}, err
		}
		shape, late, err := nativeInvocationSuffixes(current, full)
		if err != nil {
			return applyForwardEffectSchedule{}, err
		}
		if shape.HasWork() {
			input.managedSuffix = &shape
		}
		if late.HasWork() {
			input.delegateSuffix = &late
		}
	}
	schedule, err := compileApplySchedule(input)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	schedule.effectPlan = effectPlan
	schedule.managedSuffix = input.managedSuffix
	schedule.delegateSuffix = input.delegateSuffix
	return schedule, nil
}

func nativeInvocationSuffixes(current commandPlan, full nativeoperation.NativeApplyInput) (nativeoperation.NativeManagedSuffixShape, nativeoperation.NativeManagedSuffixShape, error) {
	// Carrier removal currently settles every selected retirement before either
	// suffix. Tail-settled native-covered retirements must be excluded here.
	retiring := current.assessment.Reconciliation.CarrierRetirementClaims()
	orders := make([]selecteddoc.SelectedDocumentEdit, 0, len(current.nativePlan.orders))
	for _, order := range current.nativePlan.orders {
		reservation, err := order.AfterRetiringClaims(retiring)
		if err != nil {
			return nativeoperation.NativeManagedSuffixShape{}, nativeoperation.NativeManagedSuffixShape{}, err
		}
		orders = append(orders, reservation)
	}
	if nativeDelegatesScheduled(current.assessment.Reconciliation.Delegates()) {
		return nativeoperation.ProjectNativeDelegateSuffixes(full, current.nativePlan.prefix, current.nativePlan.suffix, orders)
	}
	shape, err := nativeoperation.ProjectNativeManagedSuffix(full, current.nativePlan.prefix, current.nativePlan.suffix, orders)
	return shape, nativeoperation.NativeManagedSuffixShape{}, err
}

func nativeBeforeDelegateInput(current commandPlan) (nativeoperation.NativeApplyInput, error) {
	input, err := nativeApplyInputFor(current)
	if err != nil {
		return nativeoperation.NativeApplyInput{}, err
	}
	if nativeDelegatesScheduled(current.assessment.Reconciliation.Delegates()) {
		return input.DelegatePrerequisites()
	}
	return input, nil
}

func applyScheduleInputFor(
	current commandPlan,
	baseline durable.Snapshot,
	effectSegment operationplan.EffectNode,
	coreChanged bool,
) (applyScheduleInput, error) {
	reserved := current.assessment.ReservationReconciliation()
	_, globalRetirements, err := stateOnlyCarrierClaimRetirements(reserved.CarrierAbsences())
	if err != nil {
		return applyScheduleInput{}, err
	}
	_, globalAdoptions, err := stateOnlyCarrierClaimAdoptions(
		current.assessment.CurrentState,
		reserved.CarrierAdoptions(),
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	orderClasses, err := admittedOrderClassFacts(current)
	if err != nil {
		return applyScheduleInput{}, err
	}
	finalRelations, err := finalRelationActions(current, baseline)
	if err != nil {
		return applyScheduleInput{}, err
	}
	finalRoutes, err := applyRouteScheduleFacts(
		"apply/final/route",
		baseline,
		finalRelations,
		current.context.Lockfile,
		current.context.Paths.ManifestRoot,
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	if current.pathRelease != nil {
		for _, route := range finalRoutes {
			if route.preflight.rejected() {
				return applyScheduleInput{}, route.preflight.attemptError()
			}
		}
	}
	carrierRemovals, err := commandCarrierScheduleFacts(current)
	if err != nil {
		return applyScheduleInput{}, err
	}
	prefix := handoffReservationActions(current)
	handoffFacts, err := applyCarrierScheduleFactsForOwner(prefix, projectCarrierRetirementContinuation)
	if err != nil {
		return applyScheduleInput{}, err
	}
	for index := range handoffFacts {
		handoffFacts[index].ref = applyOrdinalScheduleReference("apply/carrier-handoff/removal", index)
	}
	_, handoffGlobal, err := stateOnlyCarrierClaimRetirements(prefix)
	if err != nil {
		return applyScheduleInput{}, err
	}
	return applyScheduleInput{
		handoffRemovals:         handoffFacts,
		handoffGlobalRetirement: len(handoffGlobal) != 0,
		coreChanged:             coreChanged,
		core:                    effectSegment,
		hasGlobalRetirement:     len(globalRetirements) != 0,
		carrierRemovals:         carrierRemovals,
		finalRoutes:             finalRoutes,
		orderClasses:            orderClasses,
		mayReclassifyOrder: relationOrderMayReclassifyBeforeExecution(
			finalRelations,
			current.assessment.Reconciliation.CarrierAbsences(),
		),
		delegates:         reserved.Delegates(),
		hasGlobalAdoption: len(globalAdoptions) != 0,
	}, nil
}

func applyRouteScheduleFacts(
	prefix string,
	currentState durable.Snapshot,
	actions []reconcile.RelationAction,
	locked lock.File,
	workDir string,
) ([]applyRouteScheduleFact, error) {
	result := make([]applyRouteScheduleFact, 0, len(actions))
	for index, action := range actions {
		work := routeWork(currentState, action)
		preflight := applyRoutePreflight{}
		if work.InvokesHost {
			command, err := executehostroute.BuildCommand(executehostroute.BuildInput{
				Action:   action,
				Lockfile: locked,
				WorkDir:  workDir,
			})
			if err != nil {
				preflight = rejectedApplyRoutePreflight(err)
			} else {
				preflight = acceptedApplyRoutePreflight(command)
			}
		}
		result = append(result, applyRouteScheduleFact{
			ref:       applyOrdinalScheduleReference(prefix, index),
			action:    action,
			work:      work,
			preflight: preflight,
		})
	}
	return result, nil
}

func delegateScheduleReference(index int) string {
	return applyOrdinalScheduleReference("apply/delegate", index)
}

// Schedule references identify structural positions only; operation fingerprints
// and authority checks retain semantic plan identity.
func applyOrdinalScheduleReference(prefix string, index int) string {
	return fmt.Sprintf("%s/%06d", prefix, index)
}
