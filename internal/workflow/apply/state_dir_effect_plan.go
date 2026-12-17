package apply

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	hostsurfacecatalog "github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type applyStateDirEffectPlan struct {
	demand           operationplan.Demand
	statefile        statefileEffectPlan
	schedule         applyForwardEffectSchedule
	needsSourceCache bool
}

func stateDirEffectPlanFor(
	current commandPlan,
) (applyStateDirEffectPlan, error) {
	applyInput, err := applyEffectInput(current)
	if err != nil {
		return applyStateDirEffectPlan{}, err
	}
	envelope, executeGates, err := applyEnvelopeFor(current, applyInput)
	if err != nil {
		return applyStateDirEffectPlan{}, err
	}
	schedule, err := compileApplyForwardEffectScheduleWithEnvelope(
		current,
		applyInput,
		envelope,
		executeGates,
	)
	if err != nil {
		return applyStateDirEffectPlan{}, err
	}
	effects := applyInput.ManagedPathEffects
	if current.nativePlan != nil {
		effects = current.nativePlan.state.ManagedPathEffects()
	}

	plan := applyPlanFromDemand(envelope.Demand())
	plan.needsSourceCache = slices.ContainsFunc(effects, func(effect effectpreparation.ManagedPathEffect) bool {
		if !effect.RequiresPayload() {
			return false
		}
		id, ok := topologyprojection.EntityID(effect.Subject())
		return ok && current.context.SourceEpoch.UsesSourceCache(id)
	})
	plan.schedule = schedule
	return plan, nil
}

func applyEffectInput(
	current commandPlan,
) (execute.ApplyInput, error) {
	if current.nativePlan != nil {
		input, err := nativeApplyInputFor(current)
		return input.ApplyInput, err
	}
	baseline, registry, err := handoffPlanningBaseline(current)
	if err != nil {
		return execute.ApplyInput{}, err
	}
	managedEffects, err := effectpreparation.ManagedPathEffects(
		current.assessment.Reconciliation.ManagedPaths(),
	)
	if err != nil {
		return execute.ApplyInput{}, err
	}
	aggregateEffects, err := effectpreparation.AggregateEffects(
		current.assessment.Reconciliation.Aggregates(),
	)
	if err != nil {
		return execute.ApplyInput{}, err
	}
	projectRetirements, _, err := stateOnlyCarrierClaimRetirements(
		current.assessment.ReservationReconciliation().CarrierAbsences(),
	)
	if err != nil {
		return execute.ApplyInput{}, err
	}
	projectAdoptions, _, err := stateOnlyCarrierClaimAdoptions(
		current.assessment.CurrentState,
		current.assessment.ReservationReconciliation().CarrierAdoptions(),
	)
	if err != nil {
		return execute.ApplyInput{}, err
	}
	return execute.ApplyInput{
		Paths:                       executePaths(current.context.Paths, current.assessment.StatePath),
		OrdinaryCodexHome:           current.assessment.OrdinaryCodexHome,
		ManagedPathEffects:          managedEffects,
		AggregateEffects:            aggregateEffects,
		NativeNarrowings:            current.assessment.Reconciliation.NativeNarrowings(),
		CurrentState:                baseline,
		GlobalCarrierClaims:         registry,
		RetiredProjectCarrierClaims: projectRetirements,
		AdoptedProjectCarrierClaims: projectAdoptions,
		ConfirmedRelationActions:    current.assessment.ReservationReconciliation().Relations(),
		Owner:                       current.assessment.Owner,
		Ownership:                   current.assessment.Ownership,
	}, nil
}

func applyEnvelopeFor(
	current commandPlan,
	applyInput execute.ApplyInput,
) (operationplan.Envelope, int, error) {
	executeGates, err := maximumCommandForwardValidationCount(current, applyInput)
	if err != nil {
		return operationplan.Envelope{}, 0, err
	}
	prefixGates := 0
	postRouteGates := 0
	postDelegateGates := 0
	if current.nativePlan != nil && current.nativePlan.opaque {
		input, err := nativeApplyInputFor(current)
		if err != nil {
			return operationplan.Envelope{}, 0, err
		}
		shape, late, err := nativeInvocationSuffixes(current, input)
		if err != nil {
			return operationplan.Envelope{}, 0, err
		}
		postRouteGates = shape.ForwardValidationCount()
		postDelegateGates = late.ForwardValidationCount()
		input.Preparation = current.nativePlan.prefix
		prefixGates, err = nativeoperation.MaximumNativeForwardEffectValidationCount(input)
		if err != nil {
			return operationplan.Envelope{}, 0, err
		}
		executeGates = 0
	}
	work, err := applyEnvelopeWorkFor(current, applyInput.CurrentState)
	if err != nil {
		return operationplan.Envelope{}, 0, err
	}
	work.ExecuteGates = executeGates
	work.PrefixExecuteGates = prefixGates
	work.PostRouteExecuteGates = postRouteGates
	work.PostDelegateExecuteGates = postDelegateGates
	envelope, err := operationplan.CompileApply(work)
	if err != nil {
		return operationplan.Envelope{}, 0, err
	}
	return envelope, executeGates, nil
}

func applyEnvelopeWorkFor(
	current commandPlan,
	baseline durable.Snapshot,
) (operationplan.ApplyWork, error) {
	orderClasses, err := admittedOrderClasses(current)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	_, globalRetirements, err := stateOnlyCarrierClaimRetirements(
		current.assessment.ReservationReconciliation().CarrierAbsences(),
	)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	_, globalAdoptions, err := stateOnlyCarrierClaimAdoptions(
		current.assessment.CurrentState,
		current.assessment.ReservationReconciliation().CarrierAdoptions(),
	)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	finalRelations, err := finalRelationActions(current, baseline)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	carrierFacts, err := commandCarrierScheduleFacts(current)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	retirements := handoffReservationActions(current)
	prefix, err := applyCarrierScheduleFactsForOwner(retirements, projectCarrierRetirementContinuation)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	_, globals, err := stateOnlyCarrierClaimRetirements(retirements)
	if err != nil {
		return operationplan.ApplyWork{}, err
	}
	return operationplan.ApplyWork{
		PrerequisiteRemovals:         carrierScheduleWorks(prefix),
		PrerequisiteGlobalRetirement: len(globals) != 0,
		FinalRoutes: routeWorks(
			baseline,
			finalRelations,
		),
		CarrierRemovals:         carrierScheduleWorks(carrierFacts),
		GlobalCarrierRetirement: len(globalRetirements) != 0,
		GlobalCarrierAdoption:   len(globalAdoptions) != 0,
		OrderClasses:            orderClasses,
		Delegates:               delegateWorks(current.assessment.Reconciliation.Delegates()),
		StatefilePath:           current.assessment.StatePath,
	}, nil
}

func applyPlanFromDemand(demand operationplan.Demand) applyStateDirEffectPlan {
	return applyStateDirEffectPlan{
		demand: demand,
		statefile: statefileEffectPlan{
			validations: demand.DescendantValidations(),
			fileCommits: demand.DescendantFileCommits(),
		},
	}
}

func statefileEffectPlanFor(
	current durable.Snapshot,
	reconciliation reconcile.Result,
) (statefileEffectPlan, error) {
	envelope, err := operationplan.CompileApply(operationplan.ApplyWork{
		FinalRoutes:     routeWorks(current, reconciliation.Relations()),
		CarrierRemovals: carrierWorks(reconciliation.CarrierAbsences()),
		Delegates:       delegateWorks(reconciliation.Delegates()),
	})
	if err != nil {
		return statefileEffectPlan{}, err
	}
	return statefilePlanFromDemand(envelope.Demand()), nil
}

func hostRouteStatefileEffectPlan(
	current durable.Snapshot,
	actions []reconcile.RelationAction,
) (statefileEffectPlan, error) {
	return hostRouteStatefileEffectPlanForWorks(routeWorks(current, actions))
}

func hostRouteStatefileEffectPlanForWorks(
	works []operationplan.RouteWork,
) (statefileEffectPlan, error) {
	envelope, err := operationplan.CompileApply(operationplan.ApplyWork{
		FinalRoutes: works,
	})
	if err != nil {
		return statefileEffectPlan{}, err
	}
	return statefilePlanFromDemand(envelope.Demand()), nil
}

func carrierRemovalStatefileEffectPlanForWorks(
	works []operationplan.CarrierWork,
) (statefileEffectPlan, error) {
	envelope, err := operationplan.CompileApply(operationplan.ApplyWork{
		CarrierRemovals: works,
	})
	if err != nil {
		return statefileEffectPlan{}, err
	}
	return statefilePlanFromDemand(envelope.Demand()), nil
}

func delegateStatefileEffectPlan(
	actions []reconcile.DelegateAction,
) (statefileEffectPlan, error) {
	envelope, err := operationplan.CompileApply(operationplan.ApplyWork{
		Delegates: delegateWorks(actions),
	})
	if err != nil {
		return statefileEffectPlan{}, err
	}
	return statefilePlanFromDemand(envelope.Demand()), nil
}

func statefilePlanFromDemand(demand operationplan.Demand) statefileEffectPlan {
	return statefileEffectPlan{
		validations: demand.DescendantValidations(),
		fileCommits: demand.DescendantFileCommits(),
	}
}

func finalRelationActions(
	planned commandPlan,
	current durable.Snapshot,
) ([]reconcile.RelationAction, error) {
	converged, _, err := effectpreparation.ConvergeCommittedGlobalCarrierInstalls(
		current,
		planned.assessment.GlobalCarrierClaims,
		planned.assessment.ReservationReconciliation().Relations(),
	)
	if err != nil {
		return nil, fmt.Errorf("derive final relation state: %w", err)
	}
	result := make([]reconcile.RelationAction, 0)
	for _, action := range planned.assessment.ReservationReconciliation().Relations() {
		if isGlobalCarrierPromotionCandidate(current, action) {
			// Ordinary core consumes committed-claim completions. Native plans
			// keep them as explicit final registry and statefile work.
			if planned.nativePlan != nil || isGlobalCarrierPromotionCandidate(converged, action) {
				result = append(result, action)
			}
			continue
		}
		result = append(result, action)
	}
	return result, nil
}

func routeWorks(
	current durable.Snapshot,
	actions []reconcile.RelationAction,
) []operationplan.RouteWork {
	works := make([]operationplan.RouteWork, 0, len(actions))
	for _, action := range actions {
		works = append(works, operationplan.RouteWork{
			PinChange:   action.Kind() == reconcile.ActionChangePin,
			InvokesHost: action.InvokesHostRoute(),
			Global:      action.CarrierIdentity().ClaimStore() == durablecarrier.ClaimStoreGlobalRegistry,
			Promotion:   isGlobalCarrierPromotionCandidate(current, action),
		})
	}
	return works
}

func carrierWorks(actions []carrierabsence.Action) []operationplan.CarrierWork {
	works := make([]operationplan.CarrierWork, 0, len(actions))
	for _, action := range actions {
		works = append(works, operationplan.CarrierWork{
			InvokesHost:     action.InvokesHostRoute(),
			MutatesDirect:   action.MutatesDirectProjection(),
			VerifiesPending: action.VerifiesPendingRemoval(),
		})
	}
	return works
}

func delegateWorks(actions []reconcile.DelegateAction) []operationplan.DelegateWork {
	works := make([]operationplan.DelegateWork, 0, len(actions))
	for _, action := range actions {
		works = append(works, operationplan.DelegateWork{
			SchedulesAttempt: action.SchedulesAttempt(),
			Blocked:          action.Disposition() == reconcile.DelegateBlocked,
		})
	}
	return works
}

type admittedOrderClass struct {
	target           target.Target
	scope            target.Scope
	classID          string
	fingerprint      string
	requiresMutation bool
}

func admittedOrderClasses(current commandPlan) ([]operationplan.OrderClassWork, error) {
	classes, err := admittedOrderClassFacts(current)
	if err != nil {
		return nil, err
	}
	works := make([]operationplan.OrderClassWork, 0, len(classes))
	for _, class := range classes {
		works = append(works, operationplan.OrderClassWork{
			RequiresMutation: class.requiresMutation,
		})
	}
	return works, nil
}

func admittedOrderClassFacts(current commandPlan) ([]admittedOrderClass, error) {
	decisions := current.assessment.ReservationReconciliation().RelationOrders()
	classes := make(map[string][]reconcile.RelationOrderDecision)
	for _, decision := range decisions {
		key := string(decision.ClassID())
		classes[key] = append(classes[key], decision)
	}
	selected := make(map[string]struct{})
	for _, selectedTarget := range current.context.Selection.Targets() {
		selected[string(selectedTarget)] = struct{}{}
	}
	result := make([]admittedOrderClass, 0, len(classes))
	for _, constraint := range current.context.Lockfile.Locked.OrderConstraints() {
		classID := string(constraint.ClassID())
		classDecisions, planned := classes[classID]
		if !planned {
			continue
		}
		selectedTarget, capability, admitted := hostsurfacecatalog.Product().ExtensionOrderCapabilityForClass(
			constraint.ClassID(),
		)
		if !admitted {
			return nil, fmt.Errorf(
				"locked extension order class %q has no unique profile owner",
				constraint.ClassID(),
			)
		}
		if _, ok := selected[string(selectedTarget)]; !ok {
			continue
		}
		nativeSequences := make(map[relationOrderSequenceKey]bool)
		if current.nativePlan != nil {
			for _, order := range current.nativePlan.state.SequenceEdits() {
				nativeSequences[selectedOrderSequenceKey(order)] = true
			}
			for _, order := range current.nativePlan.orders {
				nativeSequences[selectedOrderSequenceKey(order)] = true
			}
		}
		requiresMutation := false
		for _, decision := range classDecisions {
			key := relationOrderSequenceKey{decision.ClassID(), decision.SequenceID()}
			requiresMutation = requiresMutation || decision.RequiresMutation() && !nativeSequences[key]
		}
		result = append(result, admittedOrderClass{
			target:           selectedTarget,
			scope:            capability.Scope(),
			classID:          classID,
			fingerprint:      constraint.Fingerprint(),
			requiresMutation: requiresMutation,
		})
	}
	if len(result) != len(classes) {
		return nil, fmt.Errorf(
			"planned extension order matched %d locked classes, want %d",
			len(result),
			len(classes),
		)
	}
	return result, nil
}

func orderClassWorks(decisions []reconcile.RelationOrderDecision) []operationplan.OrderClassWork {
	classes := make(map[string][]reconcile.RelationOrderDecision)
	for _, decision := range decisions {
		key := string(decision.ClassID())
		classes[key] = append(classes[key], decision)
	}
	works := make([]operationplan.OrderClassWork, 0, len(classes))
	for _, classDecisions := range classes {
		works = append(works, operationplan.OrderClassWork{
			RequiresMutation: relationOrderMutationRequired(classDecisions),
		})
	}
	return works
}

func relationOrderValidationCount(
	decisions []reconcile.RelationOrderDecision,
	mayChangeBeforeExecution bool,
) (int, error) {
	work := operationplan.ApplyWork{OrderClasses: orderClassWorks(decisions)}
	if mayChangeBeforeExecution {
		work.CarrierRemovals = []operationplan.CarrierWork{{VerifiesPending: true}}
	}
	envelope, err := operationplan.CompileApply(work)
	if err != nil {
		return 0, err
	}
	for _, obligation := range envelope.Obligations() {
		if obligation.Kind() == operationplan.ObligationRelationOrderClass {
			return obligation.Count(), nil
		}
	}
	return 0, nil
}

func relationOrderMayReclassifyBeforeExecution(
	finalRelations []reconcile.RelationAction,
	carrierAbsences []carrierabsence.Action,
) bool {
	return operationplan.ApplyWork{
		FinalRoutes:     routeWorks(durable.Snapshot{}, finalRelations),
		CarrierRemovals: carrierWorks(carrierAbsences),
	}.MayReclassifyRelationOrder()
}
