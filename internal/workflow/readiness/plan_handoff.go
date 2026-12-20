package readiness

import (
	"context"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
)

type carrierPlanningFacts struct {
	relations []reconcile.RelationAction
	adoptions []carrieradoption.Action
	absences  []carrierabsence.Action
}

func (carrier carrierPlanningFacts) join(outputs reconcile.ResultInput, orders []reconcile.RelationOrderDecision) (reconcile.Result, error) {
	outputs.Relations = carrier.relations
	outputs.RelationOrders = orders
	outputs.CarrierAdoptions = carrier.adoptions
	outputs.CarrierAbsences = carrier.absences
	result, err := reconcile.NewResult(outputs)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("assemble complete reconciliation result: %w", err)
	}
	return result, nil
}

func buildCarrierEntryFacts(input assessmentPlanInput, claims []durablecarrier.ManagedCarrierClaim, pending []durablecarrier.PendingCarrierRemoval, observations relationobserve.Batch) (carrierPlanningFacts, error) {
	relations, err := reconcilehostroute.BuildRelationActions(reconcilehostroute.RelationInput{
		Intents: input.carrierIntents, SelectedTargets: input.selectedTargets, Observations: observations,
		CurrentOwner: input.owner, PendingInstalls: input.currentState.PendingCarrierInstalls(),
		PendingRemovals: pending, ManagedClaims: claims,
	})
	if err != nil {
		return carrierPlanningFacts{}, newRelationReconciliationError(err)
	}
	adoptions, err := reconcilehostroute.BuildCarrierAdoptionActions(reconcilehostroute.CarrierAdoptionInput{
		Intents: input.carrierIntents, SelectedTargets: input.selectedTargets, Observations: observations,
		CurrentOwner: input.owner, AllClaims: claims, ManageExisting: input.manageUnmanagedMatches, StoreAvailable: true,
		Relations: relations,
	})
	if err != nil {
		return carrierPlanningFacts{}, newRelationReconciliationError(err)
	}
	return carrierPlanningFacts{relations: relations, adoptions: adoptions}, nil
}

func buildCarrierPlanningFacts(input assessmentPlanInput, claims []durablecarrier.ManagedCarrierClaim, pending []durablecarrier.PendingCarrierRemoval, observations relationobserve.Batch) (carrierPlanningFacts, error) {
	facts, err := buildCarrierEntryFacts(input, claims, pending, observations)
	if err != nil {
		return carrierPlanningFacts{}, err
	}
	absences, err := reconcilehostroute.BuildCarrierAbsenceActions(reconcilehostroute.CarrierAbsenceInput{
		Intents: input.carrierIntents, SelectedTargets: input.selectedTargets, Observations: observations,
		CurrentOwner: input.owner, AllClaims: claims, PendingRemovals: pending,
	})
	if err != nil {
		return carrierPlanningFacts{}, fmt.Errorf("plan carrier retirements: %w", err)
	}
	facts.absences = absences
	return facts, nil
}

// assembleAssessment publishes only current facts. The after-plan has no
// Snapshot/Registry authority and is sealed as prospective before publication.
func assembleAssessment(ctx context.Context, input assessmentPlanInput) (Assessment, error) {
	if input.selectedProjections.Restricted() {
		outputs, err := planOutputs(ctx, input)
		if err != nil {
			return Assessment{}, err
		}
		current, err := reconcile.NewResult(outputs)
		if err != nil {
			return Assessment{}, err
		}
		return assessmentFromPlan(input, current)
	}

	actual, err := buildCarrierPlanningFacts(input, input.allCarrierClaims, input.currentState.PendingCarrierRemovals(), input.relationObservations)
	if err != nil {
		return Assessment{}, err
	}
	var handoffs reconcile.CarrierHandoffs
	if len(actual.relations) != 0 && len(actual.absences) != 0 {
		handoffs, err = reconcile.NewCarrierHandoffs(reconcile.CarrierHandoffsInput{
			CurrentOwner: input.owner, Claims: input.allCarrierClaims, PendingRemovals: input.currentState.PendingCarrierRemovals(),
			Acquisitions: actual.relations, Absences: actual.absences, Observations: input.relationObservations,
		})
		if err != nil {
			return Assessment{}, fmt.Errorf("plan carrier handoffs: %w", err)
		}
	}
	orders, err := planCarrierOrderDecisions(input, actual, actual, handoffs, false)
	if err != nil {
		return Assessment{}, err
	}
	outputs, err := planOutputs(ctx, input)
	if err != nil {
		return Assessment{}, err
	}
	current, err := actual.join(outputs, orders)
	if err != nil {
		return Assessment{}, err
	}
	if !handoffs.Empty() {
		projected, err := buildCarrierPlanningFacts(input, handoffs.ProspectiveClaims(), handoffs.ProspectivePendingRemovals(), handoffs.ProspectiveObservations())
		if err != nil {
			return Assessment{}, err
		}
		afterOrders, err := planCarrierOrderDecisions(input, projected, actual, handoffs, true)
		if err != nil {
			return Assessment{}, err
		}
		if err := ctx.Err(); err != nil {
			return Assessment{}, err
		}
		after, err := projected.join(outputs, afterOrders)
		if err != nil {
			return Assessment{}, err
		}
		expectation, err := reconcile.NewCarrierHandoffExpectation(handoffs, after)
		if err != nil {
			return Assessment{}, err
		}
		current, err = current.WithCarrierHandoff(expectation)
		if err != nil {
			return Assessment{}, err
		}
	}
	if current.IsProspective() {
		return Assessment{}, fmt.Errorf("current assessment cannot contain prospective reconciliation")
	}
	return assessmentFromPlan(input, current)
}

func assessmentFromPlan(input assessmentPlanInput, current reconcile.Result) (Assessment, error) {
	var mcpProjections []mcpobserve.LockedProjectionObservation
	if !input.selectedProjections.Restricted() && len(input.mcpContracts) != 0 {
		var err error
		mcpProjections, err = mcpobserve.ClassifyLockedProjections(mcpobserve.LockedProjectionBatchInput{
			Contracts:     input.mcpContracts,
			Managed:       input.currentState.ManagedAggregates(),
			Attempts:      input.currentState.DelegateAttempts(),
			Evidence:      input.aggregateInputs.evidence,
			Failures:      input.aggregateInputs.failures,
			Preconditions: input.aggregateInputs.preconditions,
			RetainedPiMCP: input.aggregateInputs.retainedPiMCP,
			Codecs:        input.codecs,
		})
		if err != nil {
			return Assessment{}, fmt.Errorf("inspect MCP projection status: %w", err)
		}
	}
	return Assessment{
		StatePath: input.paths.StatefilePath, CurrentState: input.currentState, GlobalCarrierClaims: input.globalCarrierClaims,
		ManagedPathEvidence: input.managedEvidence, AggregateEvidence: input.aggregateInputs.evidence,
		AggregatePreconditions: input.aggregateInputs.preconditions,
		MCPProjections:         mcpProjections,
		Reconciliation:         current, RelationObservations: input.relationObservations,
		Owner: input.owner, OwnerReference: input.ownerReference, Ownership: input.ownershipObservations,
		SelectedTargets: input.selectedTargets, NativeSources: input.nativeSources,
		hooks: input.aggregateInputs.hooks, installedHookUses: input.installedHookUses, desiredHookUses: input.desiredHookUses,
	}, nil
}

func planCarrierOrderDecisions(input assessmentPlanInput, planned, actual carrierPlanningFacts, handoffs reconcile.CarrierHandoffs, prospective bool) ([]reconcile.RelationOrderDecision, error) {
	var decisions []reconcile.RelationOrderDecision
	var retiring []durablecarrier.ManagedCarrierClaim
	for _, absence := range actual.absences {
		if absence.Decision() == carrierabsence.DecisionRemove || absence.Decision() == carrierabsence.DecisionVerifyPendingRemoval {
			retiring = append(retiring, absence.Claim())
		}
	}
	for _, fact := range input.extensionOrderFacts {
		events, err := handoffs.OrderHandoffs(fact.selectedTarget, fact.capability.Scope())
		if err != nil {
			return nil, err
		}
		if events.Empty() {
			ordinary, err := planExtensionOrderDecisions([]extensionOrderObservation{fact}, planned.relations, planned.absences)
			if err != nil {
				return nil, err
			}
			decisions = append(decisions, ordinary...)
			continue
		}
		if !prospective {
			continue
		}
		if fact.observeErr != nil {
			blocked, err := blockedOrderDecisions(fact.selectedTarget, fact.capability, fact.constraint, fact.observeErr)
			if err != nil {
				return nil, err
			}
			decisions = append(decisions, blocked...)
			continue
		}
		edits, err := fact.observation.SelectedHandoffEdits(retiring, events)
		if err != nil {
			return nil, fmt.Errorf("plan conditional carrier order: %w", err)
		}
		for _, edit := range edits {
			decision, present, err := DecideSelectedExtensionOrder(edit, fact.binding.Admission(), planned.relations)
			if err != nil {
				return nil, err
			}
			if present {
				decisions = append(decisions, decision)
			}
		}
	}
	return decisions, nil
}

func (assessment Assessment) ReservationReconciliation() reconcile.Result {
	if expectation, present := assessment.Reconciliation.CarrierHandoff(); present {
		return expectation.After()
	}
	return assessment.Reconciliation.Clone()
}
