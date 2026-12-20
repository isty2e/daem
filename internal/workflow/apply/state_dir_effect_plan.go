package apply

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/execute"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type applyStateDirEffectPlan struct {
	demand           operationplan.Demand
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
	schedule, err := compileApplyForwardEffectSchedule(current, applyInput)
	if err != nil {
		return applyStateDirEffectPlan{}, err
	}
	demand, err := schedule.full.StatefileDemand(current.assessment.StatePath)
	if err != nil {
		return applyStateDirEffectPlan{}, err
	}
	effects := applyInput.ManagedPathEffects
	if current.nativePlan != nil {
		effects = current.nativePlan.state.ManagedPathEffects()
	}

	plan := applyStateDirEffectPlan{demand: demand, schedule: schedule}
	plan.needsSourceCache = slices.ContainsFunc(effects, func(effect effectpreparation.ManagedPathEffect) bool {
		if !effect.RequiresPayload() {
			return false
		}
		id, ok := topologyprojection.EntityID(effect.Subject())
		return ok && current.context.SourceEpoch.UsesSourceCache(id)
	})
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
		ClaimChecks:                 current.assessment.OrdinaryClaimChecks(),
	}, nil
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

func admittedOrderClassFacts(current commandPlan) ([]admittedOrderClass, error) {
	classes, err := assessedOrderClasses(current.assessment.Orders, current.assessment.ReservationReconciliation().RelationOrders())
	if err != nil {
		return nil, err
	}
	nativeSequences := make(map[relationOrderSequenceKey]bool)
	if current.nativePlan != nil {
		for _, order := range current.nativePlan.orders {
			nativeSequences[selectedOrderSequenceKey(order)] = true
		}
	}
	result := make([]admittedOrderClass, 0, len(classes))
	for _, class := range classes {
		admission := class.binding.Admission()
		requiresMutation := false
		for _, decision := range class.decisions {
			key := relationOrderSequenceKey{decision.ClassID(), decision.SequenceID()}
			requiresMutation = requiresMutation || decision.RequiresMutation() && !nativeSequences[key]
		}
		result = append(result, admittedOrderClass{
			target: admission.Target(), scope: admission.Capability().Scope(),
			classID:          string(class.constraint.ClassID()),
			fingerprint:      class.constraint.Fingerprint(),
			requiresMutation: requiresMutation,
		})
	}
	return result, nil
}

func relationOrderMayReclassifyBeforeExecution(
	finalRelations []reconcile.RelationAction,
	carrierAbsences []carrierabsence.Action,
) bool {
	return slices.ContainsFunc(finalRelations, reconcile.RelationAction.InvokesHostRoute) ||
		slices.ContainsFunc(carrierAbsences, func(action carrierabsence.Action) bool {
			return action.InvokesHostRoute() || action.MutatesDirectProjection() || action.VerifiesPendingRemoval()
		})
}
