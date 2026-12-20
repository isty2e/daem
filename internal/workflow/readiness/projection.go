package readiness

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

type projectionPlanningInput struct {
	hookProposals          map[topology.SubjectID]reconcile.HookProposal
	hooks                  topologyhook.Model
	operationContext       reconcile.OperationContext
	environment            desired.Environment
	locked                 lock.LockedSection
	selectedTargets        reconcile.SelectedTargets
	selectedProjections    reconcile.SelectedProjections
	supplyObservations     []observe.ExactSupplyObservation
	currentState           durable.Snapshot
	managedPathStates      []durable.ManagedPathState
	managedPathEvidence    []observe.ManagedPathEvidence
	installedHookUses      reconcile.HookAssetUses
	desiredHookUses        reconcile.HookAssetUses
	aggregateExpected      []lock.LockedSubjectContract
	aggregateDesired       []aggregate.SubjectContribution
	aggregateConstraints   []reconcileprojection.AggregateSubjectConstraint
	aggregateStates        []durable.ManagedAggregateState
	aggregateEvidence      []observe.AggregateEvidence
	aggregateFailures      []observe.AggregateObservationFailure
	aggregatePreconditions []observe.AggregatePreconditionEvidence
	manageUnmanagedMatches bool
	settings               setting.Control
	codecs                 aggregate.CodecCatalog
}

func buildProjectionDecisions(input projectionPlanningInput) (
	[]reconcile.ManagedPathDecision,
	[]reconcile.AggregateDecision,
	error,
) {
	aggregates, err := buildAggregateProjectionDecisions(input)
	if err != nil {
		return nil, nil, err
	}

	expectations, constraints, err := ordinaryPathExpectations(input.environment, input.locked, reconcileprojection.ManagedPathReleaseInput{
		Context: input.operationContext,
		Before:  input.currentState, SelectedTargets: input.selectedTargets, SelectedProjections: input.selectedProjections,
		Control: input.settings.Physical,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("derive managed path lock expectations: %w", err)
	}
	managedPaths, err := reconcileprojection.BuildManagedPathDecisions(reconcileprojection.ManagedPathInput{
		Context:             input.operationContext,
		Locked:              input.locked,
		Expectations:        expectations,
		Constraints:         constraints,
		SelectedTargets:     input.selectedTargets,
		SelectedProjections: input.selectedProjections,
		SupplyObservations:  input.supplyObservations,
		States:              input.managedPathStates, Evidence: input.managedPathEvidence,
		ManageUnmanagedMatches: input.manageUnmanagedMatches,
		InstalledHookUses:      input.installedHookUses,
		Scripts:                reconcile.NewScriptPhase(input.hooks, input.installedHookUses, input.desiredHookUses, aggregates, input.selectedTargets, input.selectedProjections),
		ExcludedScripts:        excludedScripts(input.environment),
		Settings:               input.settings,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build managed path decisions: %w", err)
	}
	return managedPaths, aggregates, nil
}

func excludedScripts(environment desired.Environment) map[topology.SubjectID]bool {
	excluded := make(map[topology.SubjectID]bool)
	for _, unit := range environment.Unmanaged().Units() {
		if unit.Resource().Kind() == entity.KindHookAsset {
			subject, _ := topologyhook.AssetSubjectID(unit.Resource(), unit.Scope())
			excluded[subject] = true
		}
	}
	return excluded
}

func buildAggregateProjectionDecisions(input projectionPlanningInput) ([]reconcile.AggregateDecision, error) {
	aggregates, err := reconcileprojection.BuildAggregateDecisions(reconcileprojection.AggregateInput{
		Locked: input.locked, Expected: input.aggregateExpected, Desired: input.aggregateDesired,
		Constraints: input.aggregateConstraints,
		States:      input.aggregateStates, Evidence: input.aggregateEvidence,
		ObservationFailures:    input.aggregateFailures,
		PreconditionEvidence:   input.aggregatePreconditions,
		SelectedTargets:        input.selectedTargets,
		SelectedProjections:    input.selectedProjections,
		ManageUnmanagedMatches: input.manageUnmanagedMatches,
		Settings:               input.settings,
		Codecs:                 input.codecs,
	})
	if err != nil {
		return nil, fmt.Errorf("build managed aggregate decisions: %w", err)
	}
	for i := range aggregates {
		aggregates[i] = aggregates[i].SettleHookInputs(input.hookProposals, input.currentState, input.selectedProjections)
	}
	return aggregates, nil
}

func managedPathExpectations(
	environment desired.Environment,
	locked lock.LockedSection,
) ([]reconcileprojection.ManagedPathExpectation, error) {
	contracts, err := lockrefine.ExpectedManagedPaths(environment, locked)
	if err != nil {
		return nil, err
	}
	return pathExpectationsFromContracts(contracts)
}

func pathExpectationsFromContracts(contracts []lock.LockedSubjectContract) ([]reconcileprojection.ManagedPathExpectation, error) {
	expectations := make([]reconcileprojection.ManagedPathExpectation, 0, len(contracts))
	for _, contract := range contracts {
		expectation, err := reconcileprojection.NewManagedPathExpectation(contract)
		if err != nil {
			return nil, fmt.Errorf("managed path expectation for %q: %w", contract.SubjectID(), err)
		}
		expectations = append(expectations, expectation)
	}
	return expectations, nil
}
