package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/desired"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

// OutputInventoryInput contains the persisted declaration and observation
// capabilities needed to classify selected output occupancy. It deliberately
// omits source, relation, order, and delegate observation.
type OutputInventoryInput struct {
	Paths                   daempaths.Paths
	Resolver                liveobserve.DestinationResolver
	Environment             desired.Environment
	Lockfile                lock.File
	Selection               targetselection.Selection
	Codecs                  aggregate.CodecCatalog
	HookContributionEncoder commandhook.ContributionEncoder
	MCPContributionEncoder  lockrefine.MCPContributionEncoder
	PersistenceEpoch        *PersistenceEpoch
}

// OutputInventoryAssessment is the narrow read-only projection evidence needed
// by list outputs. Its decisions carry no execution authority.
type OutputInventoryAssessment struct {
	CurrentState          durable.Snapshot
	Selection             targetselection.Selection
	ManagedPaths          []reconcile.ManagedPathDecision
	Aggregates            []setting.AggregateFinding
	HookAssetLockRequired bool

	installedHookUses reconcile.HookAssetUses
}

func (assessment OutputInventoryAssessment) RecordedScript(state durable.ManagedPathState) (reconcile.ScriptSnapshot, bool) {
	if _, ok := assessment.installedHookUses[state.Subject()]; !ok {
		return reconcile.ScriptSnapshot{}, false
	}
	return assessment.installedHookUses.Snapshot(state), true
}

// RecordedPathConsumers includes recorded hook references to the path
// without treating proposed hook changes as installed uses.
func (assessment OutputInventoryAssessment) RecordedPathConsumers(state durable.ManagedPathState) []target.Target {
	return assessment.installedHookUses.ObservationTargets(state)
}

// OutputInventorySelection retains both the current records and the eligible
// requests from the epoch used to select the host documents.
type OutputInventorySelection struct {
	input     OutputInventoryInput
	plan      outputInventoryPlanInput
	Documents InventoryDocuments
}

func PrepareOutputInventory(input OutputInventoryInput) (OutputInventorySelection, error) {
	if input.PersistenceEpoch == nil {
		return OutputInventorySelection{}, fmt.Errorf("output inventory requires a persistence epoch")
	}
	currentState, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return OutputInventorySelection{}, err
	}
	selectedTargets, err := reconciliationTargets(input.Selection)
	if err != nil {
		return OutputInventorySelection{}, fmt.Errorf("normalize selected targets: %w", err)
	}

	states := currentState.ManagedPaths()
	recordedAssets, err := recordedHookAssets(states, input.Resolver)
	if err != nil {
		return OutputInventorySelection{}, err
	}
	installedUses, err := recordedAssets.installedUses(currentState.ManagedAggregates(), input.Codecs)
	if err != nil {
		return OutputInventorySelection{}, err
	}

	plan := outputInventoryPlanInput{
		environment:       input.Environment,
		locked:            input.Lockfile,
		selection:         input.Selection,
		selectedTargets:   selectedTargets,
		currentState:      currentState,
		installedHookUses: installedUses,
		codecs:            input.Codecs,
	}
	paths, err := input.selectInventoryPaths(&plan)
	if err != nil {
		return OutputInventorySelection{}, fmt.Errorf("select inventory paths: %w", err)
	}
	documents, err := input.selectInventoryAggregates(paths, &plan)
	if err != nil {
		return OutputInventorySelection{}, fmt.Errorf("select inventory settings: %w", err)
	}
	return OutputInventorySelection{input: input, plan: plan, Documents: documents}, nil
}

func (selected OutputInventorySelection) Assess(ctx context.Context, observed *NativeAssessmentInput) (OutputInventoryAssessment, error) {
	input, plan := selected.input, selected.plan
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return OutputInventoryAssessment{}, err
	}
	var native []nativeAssessmentSources
	if observed != nil {
		if err := observed.validatePersistenceEpoch(ctx, input.PersistenceEpoch, plan.currentState); err != nil {
			return OutputInventoryAssessment{}, err
		}
		projection, err := observed.Documents.Evidence().InspectOwnership(ctx)
		if err != nil {
			return OutputInventoryAssessment{}, err
		}
		native = []nativeAssessmentSources{{input: observed, ownership: projection}}
	}

	paths, err := preparePathObservations(ctx, plan.managedInputs.requests, native...)
	if err != nil {
		return OutputInventoryAssessment{}, err
	}

	home, unavailableHome, err := inspectOrdinaryHome(ctx, input.Paths, plan.currentState, budget, &paths, plan.aggregateInputs, plan.selection, true)
	if err != nil {
		return OutputInventoryAssessment{}, err
	}
	var ownershipResult ownershipobserve.Result
	if observed != nil {
		ownershipResult, err = nativeOwnershipObservations(ctx, input.Paths, liveDestinationResolver(input.Resolver), plan.managedInputs, plan.aggregateInputs, plan.currentState, plan.selection, native[0], true, unavailableHome)
	} else {
		ownershipResult, err = buildOwnershipObservations(
			ctx,
			input.Paths,
			liveDestinationResolver(input.Resolver),
			plan.managedInputs.ownership,
			plan.aggregateInputs.ownershipProjections(),
			plan.currentState,
			plan.selection,
			nil, true, unavailableHome,
		)
	}
	if err != nil {
		return OutputInventoryAssessment{}, err
	}

	plan.aggregateInputs.aggregateDocumentObservations, err = observeAggregateSelections(ctx, input.Resolver, plan.inventory.Selections(), input.Codecs, documentReads{budget: budget, purpose: configuration.InspectOutputs, facts: ownershipResult.ControlFacts}, native...)
	if err != nil {
		return OutputInventoryAssessment{}, err
	}
	managedEvidence, err := paths.observe(ctx, ownershipResult.ResolvedPath, false)
	if err != nil {
		return OutputInventoryAssessment{}, fmt.Errorf("observe output inventory paths: %w", err)
	}
	ownershipResult.ControlFacts.StateMissing = input.PersistenceEpoch.MissingState().Path() != ""
	if err := ownershipResult.ObserveRegistrations(ctx, input.Paths, plan.currentState, budget); err != nil {
		return OutputInventoryAssessment{}, err
	}
	home.apply(&ownershipResult.ControlFacts)
	plan.managedEvidence = managedEvidence
	plan.settings = setting.NewControl(ownershipResult.Owner, ownershipResult.ControlFacts)
	return planOutputInventory(plan)
}

// SelectOutputInventoryTargets uses only declared, locked and retained targets.
func SelectOutputInventoryTargets(environment desired.Environment, locked lock.File, state durable.Snapshot, values []string) (targetselection.Selection, error) {
	return targetselection.ForAvailableTargets(orderedTargets(projectionTargetSet(environment, locked, state)), values)
}
