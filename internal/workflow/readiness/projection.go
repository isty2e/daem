package readiness

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

func planInstallations(input assessmentPlanInput, aggregates []reconcile.AggregateDecision) ([]reconcile.ManagedPathDecision, error) {
	expectations, constraints, err := ordinaryPathExpectations(input.environment, input.locked.Locked, reconcileprojection.ManagedPathReleaseInput{
		Context: input.operationContext,
		Paths:   input.currentState.ManagedPaths(), SelectedTargets: input.selectedTargets, SelectedProjections: input.selectedProjections,
		Control: input.settings.Physical,
	})
	if err != nil {
		return nil, fmt.Errorf("derive managed path lock expectations: %w", err)
	}
	managedPaths, err := reconcileprojection.BuildManagedPathDecisions(reconcileprojection.ManagedPathInput{
		Context:             input.operationContext,
		Locked:              input.locked.Locked,
		Expectations:        expectations,
		Constraints:         constraints,
		SelectedTargets:     input.selectedTargets,
		SelectedProjections: input.selectedProjections,
		SupplyObservations:  input.supplyObservations,
		States:              input.managedInputs.states, Evidence: input.managedEvidence,
		ManageUnmanagedMatches: input.manageUnmanagedMatches,
		InstalledHookUses:      input.installedHookUses,
		Scripts:                reconcile.NewScriptPhase(input.aggregateInputs.hooks, input.installedHookUses, input.desiredHookUses, aggregates, input.selectedTargets, input.selectedProjections),
		ExcludedScripts:        excludedScripts(input.environment),
		Settings:               input.settings,
	})
	if err != nil {
		return nil, fmt.Errorf("build managed path decisions: %w", err)
	}
	return managedPaths, nil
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
