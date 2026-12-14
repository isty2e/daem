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

// applyForwardEffectSchedule is the exact Apply-owned structural schedule used
// for provider-suffix comparison and structural State Barrier lowering. The
// Effect-owned core is consumed here; rollback and outer continuations remain
// later migration units.
type applyForwardEffectSchedule struct {
	full           operationplan.EffectStructure
	prefix         operationplan.EffectStructure
	final          operationplan.EffectStructure
	continuation   applyContinuationPlan
	handoff        applyContinuationPlan
	effectPlan     applyprogram.Plan
	managedSuffix  *nativeoperation.NativeManagedSuffixShape
	delegateSuffix *nativeoperation.NativeManagedSuffixShape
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

func equivalentProviderFinalSchedule(
	reserved applyFinalScheduleBinding,
	current commandPlan,
	providerActions []reconcile.RelationAction,
) (applyForwardEffectSchedule, error) {
	applyInput, err := applyEffectInput(current, providerActions)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	currentSchedule, err := compileApplyForwardEffectSchedule(
		current,
		providerActions,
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

func bindReducedOrdinarySchedule(fresh commandPlan, providers []reconcile.RelationAction, reserved applyStateDirEffectPlan) (applyForwardEffectSchedule, error) {
	current, err := stateDirEffectPlanFor(fresh, providers)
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
	providers []reconcile.RelationAction,
	reserved applyStateDirEffectPlan,
) (applyForwardEffectSchedule, error) {
	input, err := applyScheduleInputFor(fresh, providers, fresh.assessment.CurrentState, operationplan.EffectSequence(), 0)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	input.managedSuffix = reserved.schedule.managedSuffix
	input.delegateSuffix = reserved.schedule.delegateSuffix
	schedule, err := compileApplySchedule(input, reserved.demand)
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
	providerActions []reconcile.RelationAction,
	applyInput execute.ApplyInput,
) (applyForwardEffectSchedule, error) {
	envelope, executeGates, err := applyEnvelopeFor(current, providerActions, applyInput)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	return compileApplyForwardEffectScheduleWithEnvelope(
		current,
		providerActions,
		applyInput,
		envelope,
		executeGates,
	)
}

func compileApplyForwardEffectScheduleWithEnvelope(
	current commandPlan,
	providerActions []reconcile.RelationAction,
	applyInput execute.ApplyInput,
	envelope operationplan.Envelope,
	executeGates int,
) (applyForwardEffectSchedule, error) {
	effectPlan, err := prepareCommandApplyEffectPlan(current, applyInput)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	input, err := applyScheduleInputFor(
		current,
		providerActions,
		applyInput.CurrentState,
		effectPlan.Segment(),
		executeGates,
	)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	if current.nativePlan != nil && current.nativePlan.opaque {
		prefix, err := nativePrefixApplyInputFor(current)
		if err != nil {
			return applyForwardEffectSchedule{}, err
		}
		prefixGates, err := nativeoperation.MaximumNativeForwardEffectValidationCount(prefix)
		if err != nil {
			return applyForwardEffectSchedule{}, err
		}
		if prefixGates != 0 {
			input.positivePrefix = &applyDirectPrefix{segment: effectPlan.Segment(), gates: prefixGates}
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
		if shape.ForwardValidationCount() != 0 {
			input.managedSuffix = &shape
		}
		if late.ForwardValidationCount() != 0 {
			input.delegateSuffix = &late
		}
	}
	schedule, err := compileApplySchedule(input, envelope.Demand())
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
	providerActions []reconcile.RelationAction,
	postProviderState durable.Snapshot,
	effectSegment operationplan.EffectNode,
	executeGates int,
) (applyScheduleInput, error) {
	_, globalRetirements, err := stateOnlyCarrierClaimRetirements(
		current.assessment.ReservationReconciliation().CarrierAbsences(),
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	_, globalAdoptions, err := stateOnlyCarrierClaimAdoptions(
		current.assessment.CurrentState,
		current.assessment.ReservationReconciliation().CarrierAdoptions(),
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	orderClasses, err := admittedOrderClassFacts(current)
	if err != nil {
		return applyScheduleInput{}, err
	}
	providerRoutes, err := applyRouteScheduleFacts(
		"apply/provider/route",
		current.assessment.CurrentState,
		providerActions,
		current.context.Lockfile,
		current.context.Paths.ManifestRoot,
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	finalRelations, err := finalRelationActions(current, postProviderState)
	if err != nil {
		return applyScheduleInput{}, err
	}
	finalRoutes, err := applyRouteScheduleFacts(
		"apply/final/route",
		postProviderState,
		finalRelations,
		current.context.Lockfile,
		current.context.Paths.ManifestRoot,
	)
	if err != nil {
		return applyScheduleInput{}, err
	}
	if current.pathRelease != nil {
		for _, routes := range [][]applyRouteScheduleFact{providerRoutes, finalRoutes} {
			for _, route := range routes {
				if route.preflight.rejected() {
					return applyScheduleInput{}, route.preflight.attemptError()
				}
			}
		}
	}
	carrierRemovals, err := commandCarrierScheduleFacts(current)
	if err != nil {
		return applyScheduleInput{}, err
	}
	orders := applyOrderScheduleFacts(orderClasses)
	delegates := applyDelegateScheduleFacts(
		current.assessment.ReservationReconciliation().Delegates(),
	)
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
		providerRoutes:          providerRoutes,
		coreChanged:             executeGates != 0,
		core:                    effectSegment,
		hasGlobalRetirement:     len(globalRetirements) != 0,
		carrierRemovals:         carrierRemovals,
		finalRoutes:             finalRoutes,
		orderClasses:            orders,
		mayReclassifyOrder: relationOrderMayReclassifyBeforeExecution(
			providerActions,
			finalRelations,
			current.assessment.Reconciliation.CarrierAbsences(),
		),
		delegates:         delegates,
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
	works := routeWorks(currentState, actions)
	result := make([]applyRouteScheduleFact, 0, len(actions))
	for index := range actions {
		preflight := applyRoutePreflight{}
		if works[index].InvokesHost {
			command, err := executehostroute.BuildCommand(executehostroute.BuildInput{
				Action:   actions[index],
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
			action:    actions[index],
			work:      works[index],
			preflight: preflight,
		})
	}
	return result, nil
}

func applyOrderScheduleFacts(classes []admittedOrderClass) []applyOrderScheduleFact {
	result := make([]applyOrderScheduleFact, 0, len(classes))
	for index, class := range classes {
		result = append(result, applyOrderScheduleFact{
			ref:              applyOrdinalScheduleReference("apply/relation-order", index),
			classID:          class.classID,
			requiresMutation: class.requiresMutation,
		})
	}
	return result
}

func applyDelegateScheduleFacts(
	actions []reconcile.DelegateAction,
) []applyDelegateScheduleFact {
	works := delegateWorks(actions)
	result := make([]applyDelegateScheduleFact, 0, len(actions))
	for index := range actions {
		result = append(result, applyDelegateScheduleFact{
			ref:    applyOrdinalScheduleReference("apply/delegate", index),
			action: actions[index],
			work:   works[index],
		})
	}
	return result
}

// Schedule references identify structural positions only; operation fingerprints
// and authority checks retain semantic plan identity.
func applyOrdinalScheduleReference(prefix string, index int) string {
	return fmt.Sprintf("%s/%06d", prefix, index)
}
