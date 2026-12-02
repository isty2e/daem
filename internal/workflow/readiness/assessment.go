package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	mcpeffective "github.com/isty2e/daem/internal/assurance/observe/mcp/effective"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type Assessment struct {
	SelectedContributions  []SelectedContribution
	SkillRepairs           []reconcileprojection.SkillRepairPlacement
	StatePath              string
	CurrentState           durable.Snapshot
	GlobalCarrierClaims    durablecarrier.GlobalCarrierClaims
	ManagedPathEvidence    []observe.ManagedPathEvidence
	AggregateEvidence      []observe.AggregateEvidence
	AggregateFailures      []observe.AggregateObservationFailure
	AggregatePreconditions []observe.AggregatePreconditionEvidence
	MCPProjections         []mcpobserve.LockedProjectionObservation
	MCPEffective           []mcpeffective.Observation
	MCPProviders           []MCPProviderPrerequisite
	Reconciliation         reconcile.Result
	RelationObservations   relationobserve.Batch
	SequenceEdits          []selecteddoc.SelectedDocumentEdit
	Owner                  stateauthority.Authority
	OwnerReference         pathauthority.Reference
	Ownership              []observe.OwnershipObservation
	OrdinaryCodexHome      pathauthority.Reference
	SelectedTargets        reconcile.SelectedTargets
	NativeSources          []lockobserve.NativeSourceObservation
	NativeApproval         []journalobservation.ApprovalEvidence
	nativeRegistry         ownership.Registry
	forecastProviders      []MCPProviderPrerequisite
}

// NativeObservedDocuments exposes only comparison facts from the already
// qualified native read, not closed roots or a publishable Registry candidate.
func (assessment Assessment) NativeObservedDocuments(scope ownership.DocumentScope) (ownership.DocumentRegistryView, error) {
	return assessment.nativeRegistry.Documents(scope)
}

// Input contains canonical inputs for shared non-mutating apply/status
// assessment.
type Input struct {
	Readbacks               *liveobserve.Readbacks
	Context                 reconcile.OperationContext
	Paths                   daempaths.Paths
	Resolver                liveobserve.DestinationResolver
	Environment             desired.Environment
	Lockfile                lock.File
	Selection               targetselection.Selection
	SourceEpoch             *lockobserve.SourceEpoch
	PersistenceEpoch        *PersistenceEpoch
	RelationObservations    *relationobserve.Batch
	ManageUnmanagedMatches  bool
	Codecs                  aggregate.CodecCatalog
	HookContributionEncoder commandhook.ContributionEncoder
	MCPContributionEncoder  lockrefine.MCPContributionEncoder
	Native                  *NativeAssessmentInput
	NativeReplacement       topologyprojection.ReplacementSelection
}

// Assess sequences fresh observations and persistence reads, then delegates
// pure decisions to plan without rendering payload bytes or mutating the host.
func Assess(ctx context.Context, input Input) (Assessment, error) {
	if file, ok := input.NativeReplacement.(topologyprojection.FileReplacementSelection); ok && file.Declaration().Kind() != entity.KindAgentConfig {
		return assessOwnedPathReplacement(ctx, input, file)
	}
	if skill, ok := input.NativeReplacement.(topologyprojection.SkillReplacementSelection); ok {
		return assessOwnedPathReplacement(ctx, input, skill)
	}
	if handler, ok := input.NativeReplacement.(topologyprojection.HookReplacementSelection); ok {
		return assessHookReplacement(ctx, input, handler)
	}
	if binding, ok := input.NativeReplacement.(topologyprojection.MCPReplacementSelection); ok {
		return assessMCPReplacement(ctx, input, binding)
	}
	if input.NativeReplacement != nil {
		return assessNativeReplacement(ctx, input)
	}
	if input.Lockfile.ContainsAgentConfig() && input.Native == nil {
		return Assessment{}, fmt.Errorf("native configuration assessment requires its containing observation operation")
	}
	selectedTargets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, fmt.Errorf("normalize selected targets: %w", err)
	}
	sourceEpoch := input.SourceEpoch
	if sourceEpoch == nil {
		resolved, err := lockobserve.ResolveSourceEpoch(
			ctx,
			input.Paths,
			input.Environment,
			input.Lockfile,
			input.Selection,
		)
		if err != nil {
			return Assessment{}, fmt.Errorf("inspect lockfile freshness: %w", err)
		}
		sourceEpoch = &resolved
	}
	lockObservations, err := sourceEpoch.Observations(ctx)
	if err != nil {
		return Assessment{}, fmt.Errorf("inspect lockfile freshness: %w", err)
	}
	persistenceEpoch := input.PersistenceEpoch
	if persistenceEpoch == nil {
		loaded, err := loadPersistenceEpoch(ctx, input.Paths)
		if err != nil {
			return Assessment{}, err
		}
		persistenceEpoch = &loaded
	}
	currentState, globalCarrierClaims, err := persistenceEpoch.facts()
	if err != nil {
		return Assessment{}, err
	}
	if currentState.ContainsAgentConfig() && input.Native == nil {
		return Assessment{}, fmt.Errorf("native configuration history requires its containing observation operation")
	}

	native, err := prepareNativeAssessmentSources(ctx, input, currentState, *sourceEpoch)
	if err != nil {
		return Assessment{}, NativeAssessmentError(err)
	}
	assessment, err := buildAssessment(
		ctx,
		input.Paths,
		input.Resolver,
		input.Environment,
		input.Lockfile,
		input.Selection,
		selectedTargets,
		lockObservations.ExactSupplies(),
		currentState,
		globalCarrierClaims,
		input.ManageUnmanagedMatches,
		input.Codecs,
		input.HookContributionEncoder,
		input.MCPContributionEncoder,
		input.Context,
		input.RelationObservations,
		input.Readbacks,
		persistenceEpoch.physicalBudget,
		native,
	)
	if err != nil {
		return Assessment{}, err
	}
	if _, err := prepareNativeAssessmentSources(ctx, input, currentState, *sourceEpoch); err != nil {
		return Assessment{}, NativeAssessmentError(err)
	}
	return assessment, nil
}

func buildAssessment(
	ctx context.Context,
	paths daempaths.Paths,
	resolver liveobserve.DestinationResolver,
	environment desired.Environment,
	locked lock.File,
	selection targetselection.Selection,
	selectedTargets reconcile.SelectedTargets,
	supplyObservations []observe.ExactSupplyObservation,
	currentState durable.Snapshot,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
	manageUnmanagedMatches bool,
	codecs aggregate.CodecCatalog,
	hookEncoder commandhook.ContributionEncoder,
	mcpEncoder lockrefine.MCPContributionEncoder,
	operationContext reconcile.OperationContext,
	providedRelationObservations *relationobserve.Batch,
	readbacks *liveobserve.Readbacks,
	physicalBudget *physicalwork.Budget,
	native ...nativeAssessmentSources,
) (Assessment, error) {
	allCarrierClaims := append(
		currentState.ManagedCarrierClaims(),
		globalCarrierClaims.Claims()...,
	)

	states := currentState.ManagedPaths()
	var narrowings []reconcile.NativeNarrowingAction
	var wholeAdoptions []reconcileprojection.NativeWholeAdoptionPlan
	if len(native) != 0 && native[0].preparation != nil {
		states = native[0].preparation.RemainingManagedPaths()
		narrowings = native[0].preparation.Narrowings()
		wholeAdoptions = native[0].preparation.WholeAdoptions()
	}
	managedInputs, err := buildManagedPathPlanningInputs(locked, states, selection)
	if err != nil {
		return Assessment{}, err
	}
	for i := range managedInputs.requests {
		managedInputs.requests[i].Readbacks = readbacks
	}
	aggregateInputs, err := buildManagedAggregatePlanningInputs(
		ctx,
		resolver,
		environment,
		locked.Locked,
		currentState,
		selection,
		hookEncoder,
		mcpEncoder,
		codecs,
		physicalBudget,
		native...,
	)
	if err != nil {
		return Assessment{}, err
	}
	selectedMCPContracts, err := selectedMCPProjectionContracts(locked, selection)
	if err != nil {
		return Assessment{}, err
	}
	mcpContracts, err := observationCoveredMCPProjectionContracts(
		selectedMCPContracts,
		aggregateInputs.evidence,
		aggregateInputs.failures,
	)
	if err != nil {
		return Assessment{}, err
	}
	managedInputs.attachVerifiedTreeEvidence(locked, supplyObservations)
	managedEvidence, err := observeManagedPaths(ctx, resolver, managedInputs.requests, native...)
	if err != nil {
		return Assessment{}, fmt.Errorf("observe managed paths: %w", err)
	}
	var ownershipResult ownershipobserve.Result
	if len(native) != 0 && native[0].input != nil && native[0].input.Documents != nil {
		ownershipResult, err = nativeOwnershipObservations(ctx, paths, liveDestinationResolver(resolver), managedInputs, aggregateInputs, currentState, selection, native[0].input)
	} else {
		ownershipResult, err = buildOwnershipObservations(
			ctx,
			paths,
			liveDestinationResolver(resolver),
			managedInputs.ownership,
			aggregateInputs.ownershipProjections(),
			currentState,
			selection,
		)
	}
	if err != nil {
		return Assessment{}, err
	}
	var placementBudget rootedpath.PhysicalTraversalBudget
	if physicalBudget != nil {
		placementBudget = physicalBudget
	}
	qualifiedOwnership, ordinaryCodexHome, err := qualifyOrdinaryCodexPlacement(ctx, paths, currentState, ownershipResult.Observations, placementBudget)
	if err != nil {
		return Assessment{}, err
	}
	ownershipResult.Observations = qualifiedOwnership

	configReader, err := assessmentConfigReader(native, aggregateInputs.codexReads)
	if err != nil {
		return Assessment{}, err
	}
	mcpEffective, err := observeProviderEffectiveMCP(
		ctx,
		paths,
		resolver,
		mcpContracts,
		currentState,
		selection,
		codecs,
		configReader,
	)
	if err != nil {
		return Assessment{}, err
	}
	var declaredCodex []desiredextension.Extension
	for _, declaration := range environment.Extensions() {
		if declaration.Target() == target.TargetCodex && selection.Includes(target.TargetCodex) {
			declaredCodex = append(declaredCodex, declaration)
		}
	}
	codexContracts, err := lockrefine.Extensions(declaredCodex)
	if err != nil {
		return Assessment{}, fmt.Errorf("normalize declared Codex extensions: %w", err)
	}
	carrierIntents, err := reconcilehostroute.NewCarrierIntents(locked, codexContracts)
	if err != nil {
		return Assessment{}, fmt.Errorf("plan current carrier intent: %w", err)
	}

	observedClaims := append(currentState.ManagedCarrierClaims(), globalCarrierClaims.ClaimsForOwner(ownershipResult.Owner)...)
	carrierObservation := relationhost.Input{
		Paths:                paths,
		ManagedCarrierClaims: observedClaims,
		Contracts:            carrierIntents.ObservableContracts(),
		Selection:            selection,
		ReadFile:             configReader,
	}
	if physicalBudget != nil {
		carrierObservation.PathBudget = physicalBudget
	}
	relationObservations, err := resolveCarrierObservations(ctx, carrierObservation, providedRelationObservations)
	if err != nil {
		return Assessment{}, fmt.Errorf("inspect carrier relation inventory: %w", err)
	}
	providerObservations, err := observeMCPProviders(ctx, paths, locked, mcpContracts)
	if err != nil {
		return Assessment{}, fmt.Errorf("observe MCP provider versions: %w", err)
	}
	extensionOrderFacts, err := observeExtensionOrderFacts(paths, locked, selectedTargets, native...)
	if err != nil {
		return Assessment{}, fmt.Errorf("plan extension order: %w", err)
	}

	var nativeSources []lockobserve.NativeSourceObservation
	if len(native) != 0 {
		nativeSources = native[0].sources
	}
	assessment, err := assembleAssessment(assessmentPlanInput{
		paths:                  paths,
		environment:            environment,
		locked:                 locked,
		carrierIntents:         carrierIntents,
		selection:              selection,
		selectedTargets:        selectedTargets,
		supplyObservations:     supplyObservations,
		currentState:           currentState,
		globalCarrierClaims:    globalCarrierClaims,
		allCarrierClaims:       allCarrierClaims,
		manageUnmanagedMatches: manageUnmanagedMatches,
		codecs:                 codecs,
		operationContext:       operationContext,
		managedInputs:          managedInputs,
		aggregateInputs:        aggregateInputs,
		managedEvidence:        managedEvidence,
		owner:                  ownershipResult.Owner,
		ownerReference:         ownershipResult.OwnerReference,
		ownershipObservations:  ownershipResult.Observations,
		mcpEffective:           mcpEffective,
		relationObservations:   relationObservations,
		providerObservations:   providerObservations,
		extensionOrderFacts:    extensionOrderFacts,
		mcpContracts:           mcpContracts,
		nativeSources:          nativeSources,
		nativeNarrowings:       narrowings,
		nativeWholeAdoptions:   wholeAdoptions,
	})
	if err != nil {
		return Assessment{}, err
	}
	assessment.OrdinaryCodexHome = ordinaryCodexHome
	var retiring []durablecarrier.ManagedCarrierClaim
	handoff, hasHandoff := assessment.Reconciliation.CarrierHandoff()
	var handoffs reconcile.CarrierHandoffs
	if len(native) != 0 && native[0].input != nil {
		assessment.nativeRegistry = native[0].input.Registry
		retiring = assessment.Reconciliation.CarrierRetirementClaims()
	}
	if hasHandoff {
		handoffs = handoff.Handoffs()
		retiring = assessment.Reconciliation.CarrierRetirementClaims()
	}
	for _, fact := range extensionOrderFacts {
		if fact.observeErr == nil {
			var events relationobserve.OrderHandoffs
			if hasHandoff {
				events, err = handoffs.OrderHandoffs(fact.selectedTarget, fact.capability.Scope())
				if err != nil {
					return Assessment{}, err
				}
			}
			edits, err := fact.observation.SelectedHandoffEdits(retiring, events)
			if err != nil {
				return Assessment{}, err
			}
			assessment.SequenceEdits = append(assessment.SequenceEdits, edits...)
		}
	}
	edits, err := observeClasslessRetirementEdits(paths, locked, retiring, handoffs)
	if err != nil {
		return Assessment{}, err
	}
	assessment.SequenceEdits = append(assessment.SequenceEdits, edits...)
	return assessment, nil
}

func blockedProjectionDependencies(
	managedPaths []reconcile.ManagedPathDecision,
	aggregates []reconcile.AggregateDecision,
) []reconcilehostroute.DelegateBlockedDependency {
	blocks := make([]reconcilehostroute.DelegateBlockedDependency, 0)
	seen := make(map[reconcilehostroute.DelegateBlockedDependency]struct{})
	appendBlock := func(subject topology.SubjectID) {
		block := reconcilehostroute.DelegateBlockedDependency{
			Kind:    reconcile.DelegateDependencyProjection,
			Subject: subject,
		}
		if _, exists := seen[block]; exists {
			return
		}
		seen[block] = struct{}{}
		blocks = append(blocks, block)
	}
	for _, decision := range managedPaths {
		if decision.IsBlocked() {
			appendBlock(decision.Subject())
		}
	}
	for _, decision := range aggregates {
		for _, subject := range decision.BlockedSubjects() {
			appendBlock(subject)
		}
	}
	return blocks
}
