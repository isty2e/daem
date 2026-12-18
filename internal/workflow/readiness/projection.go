package readiness

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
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
	owner                  stateauthority.Authority
	ownership              []observe.OwnershipObservation
	projectClaims          observe.ProjectClaims
	codecs                 aggregate.CodecCatalog
	nativeNarrowings       []reconcile.NativeNarrowingAction
	nativeWholeAdoptions   []reconcileprojection.NativeWholeAdoptionPlan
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
		Owner: input.owner, Ownership: input.ownership,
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
		Owner:                  input.owner, Ownership: input.ownership,
		ProjectClaims:                input.projectClaims,
		AbsentAgentConfigRetirements: absentAgentConfigRetirements(input.environment, input.managedPathStates, input.selectedTargets),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build managed path decisions: %w", err)
	}
	for _, adoption := range input.nativeWholeAdoptions {
		if err := adoption.Validate(); err != nil {
			return nil, nil, err
		}
		found := false
		for index, decision := range managedPaths {
			if decision.Subject() == adoption.Decision().Subject() {
				managedPaths[index], found = adoption.Decision(), true
				break
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("native whole adoption has no corresponding managed path decision")
		}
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
	aggregateLocked := input.locked
	if len(input.nativeNarrowings) != 0 {
		consumed := make(map[topology.SubjectID]struct{})
		for _, action := range input.nativeNarrowings {
			for _, item := range action.DesiredContributions() {
				consumed[item.SubjectID()] = struct{}{}
			}
		}
		var remaining []lock.LockedSubjectContract
		for _, subject := range input.locked.Subjects() {
			if _, found := consumed[subject.SubjectID()]; !found {
				remaining = append(remaining, subject)
			}
		}
		var err error
		aggregateLocked, err = lock.NewLockedSection(remaining, input.locked.OrderConstraints())
		if err != nil {
			return nil, err
		}
	}
	constraints := append([]reconcileprojection.AggregateSubjectConstraint(nil), input.aggregateConstraints...)
	for _, adoption := range input.nativeWholeAdoptions {
		decision := adoption.Decision()
		if !decision.IsBlocked() {
			continue
		}
		wholeOwner, entityBacked := topologyprojection.EntityID(decision.Subject())
		for _, state := range input.aggregateStates {
			keyOwner, _, native := topologyprojection.AgentConfigKeyIdentity(state.Subject())
			if !entityBacked || !native || keyOwner != wholeOwner {
				continue
			}
			constraint, err := reconcileprojection.NewAggregateSubjectConstraint(state.Subject(), decision.Reason(), decision.Detail())
			if err != nil {
				return nil, err
			}
			constraints = append(constraints, constraint)
		}
	}
	aggregates, err := reconcileprojection.BuildAggregateDecisions(reconcileprojection.AggregateInput{
		Locked: aggregateLocked, Expected: input.aggregateExpected, Desired: input.aggregateDesired,
		Constraints: constraints,
		States:      input.aggregateStates, Evidence: input.aggregateEvidence,
		ObservationFailures:    input.aggregateFailures,
		PreconditionEvidence:   input.aggregatePreconditions,
		SelectedTargets:        input.selectedTargets,
		SelectedProjections:    input.selectedProjections,
		ManageUnmanagedMatches: input.manageUnmanagedMatches,
		Owner:                  input.owner,
		Ownership:              input.ownership,
		ProjectClaims:          input.projectClaims,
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

func absentAgentConfigRetirements(environment desired.Environment, paths []durable.ManagedPathState, selected reconcile.SelectedTargets) map[topology.SubjectID]reconcile.ActionReason {
	configs := environment.AgentConfigs()
	declared := make(map[entity.ID]agentconfig.Config, len(configs))
	for _, config := range configs {
		declared[config.ID()] = config
	}

	retirements := make(map[topology.SubjectID]reconcile.ActionReason)
	for _, path := range paths {
		subject := path.Subject()
		id, entityBacked := topologyprojection.EntityID(subject)
		if !entityBacked || id.Kind() != entity.KindAgentConfig {
			continue
		}
		config, present := declared[id]
		if !present {
			retirements[subject] = reconcile.ReasonRemovedFromManifest
			continue
		}
		consumers := path.ConsumerTargets()
		if config.Ownership() == agentconfig.OwnershipDocument && selected.Contains(config.Target()) &&
			len(consumers) == 1 && consumers[0] != config.Target() {
			retirements[subject] = reconcile.ReasonStateStale
		}
	}
	return retirements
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
