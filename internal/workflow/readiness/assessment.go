package readiness

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type Assessment struct {
	Inspection             InspectionComparisons
	Preview                CopyPreviews
	StatePath              string
	CurrentState           durable.Snapshot
	GlobalCarrierClaims    durablecarrier.GlobalCarrierClaims
	ManagedPathEvidence    []observe.ManagedPathEvidence
	AggregateEvidence      []observe.AggregateEvidence
	AggregatePreconditions []observe.AggregatePreconditionEvidence
	MCPProjections         []mcpobserve.LockedProjectionObservation
	Reconciliation         reconcile.Result
	RelationObservations   relationobserve.Batch
	Orders                 []OrderWork
	Owner                  stateauthority.Authority
	OwnerReference         pathauthority.Reference
	Ownership              []observe.OwnershipObservation
	Settings               setting.Control
	OrdinaryCodexHome      pathauthority.Reference
	SelectedTargets        reconcile.SelectedTargets
	NativeSources          []lockobserve.NativeSourceObservation
	WholeSources           []lock.LockedSubjectContract
	Documents              setting.DocumentCohort
	Sequences              DocumentSequences
	Preservation           setting.Preservation
	NativeApproval         []journalobservation.ApprovalEvidence
	NativeUnavailable      []*journalnamespace.UnavailableDocument
	nativeFailures         map[aggregate.DocumentAddress]error
	removalSources         keyMemberships
	ApprovalRegistry       ownershipobserve.RegistryEvidence
	hooks                  topologyhook.Model
	installedHookUses      reconcile.HookAssetUses
	desiredHookUses        reconcile.HookAssetUses
}

// OrdinaryClaimChecks supplies registration prerequisites from the same
// assessment as the prepared effects. Ownership is the approval encoding.
func (assessment Assessment) OrdinaryClaimChecks() observe.ClaimChecks {
	return assessment.Settings.Physical.Facts.ClaimChecks
}

func (assessment Assessment) RequireNativeBaseline(documents []aggregate.DocumentAddress) error {
	for _, alias := range documents {
		if err := assessment.nativeFailures[alias]; err != nil {
			return err
		}
	}
	return nil
}

func scriptInventory(state durable.Snapshot) reconcile.ScriptInventory {
	var inventory reconcile.ScriptInventory
	for _, path := range state.ManagedPaths() {
		if path.IsHookAsset() {
			inventory.Files = append(inventory.Files, path)
		}
	}
	for _, row := range state.ManagedAggregates() {
		if _, hook := aggregate.HookPlacementForCodec(row.Contribution().CodecContractID()); hook {
			inventory.Handlers = append(inventory.Handlers, row.Subject())
		}
	}
	return inventory
}

func (assessment Assessment) ScriptChanges(allowDeferral bool) []reconcile.HookAssetChange {
	return assessment.Reconciliation.ScriptChanges(scriptInventory(assessment.CurrentState), assessment.installedHookUses, assessment.desiredHookUses, allowDeferral)
}

func (assessment Assessment) RemainingScriptChanges(selection reconcile.SelectedProjections) []reconcile.HookAssetChange {
	return assessment.Reconciliation.RemainingScriptChanges(scriptInventory(assessment.CurrentState), assessment.installedHookUses, assessment.desiredHookUses, true, selection)
}

func (assessment Assessment) HookAssetSettlements() reconcile.HookAssetSettlements {
	return assessment.Reconciliation.HookAssetSettlements(assessment.installedHookUses)
}

func (assessment Assessment) OutputConflicts(
	approved reconcile.HookAssetSettlements,
	selection reconcile.SelectedProjections,
) []reconcile.OutputConflict {
	pending := approved.Pending(selection, assessment.CurrentState.ManagedPaths())
	return assessment.Reconciliation.OutputConflicts(
		assessment.hooks, assessment.installedHookUses, pending, assessment.ManagedPathEvidence,
	)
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
	SelectedProjections     reconcile.SelectedProjections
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

func reconciliationTargets(selection targetselection.Selection) (reconcile.SelectedTargets, error) {
	if selection.Unfiltered() {
		return reconcile.SelectWholeScope(selection.Targets())
	}
	return reconcile.NewSelectedTargets(selection.Targets())
}

// Assess sequences fresh observations and persistence reads, then delegates
// pure decisions to plan without rendering payload bytes or mutating the host.
func Assess(ctx context.Context, input Input) (Assessment, error) {
	if input.NativeReplacement != nil {
		return assessNativeReplacement(ctx, input)
	}
	if input.Lockfile.ContainsAgentConfig() && input.Native == nil {
		return Assessment{}, fmt.Errorf("native configuration assessment requires its containing observation operation")
	}
	selectedTargets, err := reconciliationTargets(input.Selection)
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
	checkSources := sourceEpoch.Observations
	if input.Context == reconcile.ContextInspect {
		checkSources = sourceEpoch.InspectionObservations
	}
	lockObservations, err := checkSources(ctx)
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

	supplies := lockObservations.ExactSupplies()
	inspection, err := inspectNativeSources(ctx, input, *sourceEpoch, currentState, supplies)
	if err != nil {
		return Assessment{}, err
	}
	native, err := prepareNativeAssessmentSources(ctx, input, currentState, *sourceEpoch, inspection)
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
		supplies,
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
		input.SelectedProjections,
		persistenceEpoch.releasing,
		native,
	)
	if err != nil {
		return Assessment{}, err
	}
	if _, err := verifyNativeSources(ctx, input, currentState, *sourceEpoch, inspection); err != nil {
		return Assessment{}, NativeAssessmentError(err)
	}
	if native.removals != nil {
		assessment.removalSources = native.removals.observed
		if !assessment.Reconciliation.HasErrors() {
			if err := assessment.RecheckKeyRemovals(ctx); err != nil {
				return Assessment{}, NativeAssessmentError(err)
			}
		}
	}
	if input.Native != nil && input.Context != reconcile.ContextInspect {
		if err := assessment.bindNativeDocuments(ctx, input.Native, native.configurations); err != nil {
			return Assessment{}, NativeAssessmentError(err)
		}
	}
	if err := assessment.bindNativeEvidence(input.Native); err != nil {
		return Assessment{}, err
	}
	switch {
	case input.Context == reconcile.ContextInspect && input.Readbacks != nil:
		sources := normalizedPathSources(input.Lockfile.Locked, sourceEpoch, supplies)
		assessment.Inspection, err = assessment.inspectionComparisons(ctx, sources, input.Native, input.Readbacks)
	case input.Context == reconcile.ContextDryRun && !assessment.Reconciliation.HasErrors():
		sources := normalizedPathSources(input.Lockfile.Locked, sourceEpoch, supplies)
		assessment.Preview, err = assessment.copyPreviews(ctx, sources)
	}
	if err != nil {
		return Assessment{}, err
	}
	return assessment, nil
}

// Bind read adapters only to the observations from this source epoch. Skill
// verification can replay a materialization that is already closed here.
func normalizedPathSources(locked lock.LockedSection, epoch *lockobserve.SourceEpoch, supplies []observe.ExactSupplyObservation) pathSources {
	sources := make(pathSources)
	for _, supply := range supplies {
		if supply.Stale() {
			continue
		}
		contract, found := locked.Subject(supply.Subject())
		if !found {
			continue
		}
		id := contract.EntityID()
		if members := supply.TreeMembers(); members.Known() {
			files, omitted := epoch.MemberDigests.Files(supply.Subject().String())
			sources[id] = pathSource{tree: &MemberEvidence{Members: members, Files: files, Omitted: omitted}}
			continue
		}
		if placement, native := contract.AgentConfigPlacement(); native && placement.UsesKeyOwnership() {
			continue
		}
		identity, exact := contract.ExactSupply()
		resolution, err := epoch.FileResolution(id)
		if exact && err == nil && identity.Equal(resolution.Identity()) {
			sources[id] = pathSource{file: &verifiedFile{view: resolution.View(), identity: identity}}
		}
	}
	return sources
}

// AssessmentReadPurpose is shared by the native and ordinary readers.
func AssessmentReadPurpose(operation reconcile.OperationContext) configuration.ReadPurpose {
	switch operation {
	case reconcile.ContextInspect:
		return configuration.InspectOutputs
	case reconcile.ContextDryRun, reconcile.ContextApply:
		return configuration.AssessApply
	default:
		return configuration.RequiredRead
	}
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
	projections reconcile.SelectedProjections,
	releasing *ownership.OwnOutputRelease,
	native ...nativeAssessmentSources,
) (Assessment, error) {
	allCarrierClaims := append(
		currentState.ManagedCarrierClaims(),
		globalCarrierClaims.Claims()...,
	)

	states := currentState.ManagedPaths()
	knownAssets, err := recordedHookAssets(states, resolver)
	if err != nil {
		return Assessment{}, err
	}
	addresses, err := knownAssets.includeRequests(locked.Locked)
	if err != nil {
		return Assessment{}, err
	}
	installedUses, err := knownAssets.installedUses(currentState.ManagedAggregates(), codecs)
	if err != nil {
		return Assessment{}, err
	}
	managedInputs, err := buildManagedPathPlanningInputs(locked, states, selection, installedUses, nil)
	if err != nil {
		return Assessment{}, err
	}
	for i := range managedInputs.requests {
		managedInputs.requests[i].Readbacks = readbacks
	}
	aggregateInputs, err := lowerManagedAggregates(resolver, environment, locked.Locked, currentState, selection, hookEncoder, mcpEncoder, projections, native...)
	if err != nil {
		return Assessment{}, err
	}
	// Check the incoming release remainder before native narrowing can remove records.
	if !environment.Unmanaged().Empty() {
		for _, state := range aggregateInputs.states {
			if selection.Includes(state.Contribution().Target()) && projections.Includes(state.Subject()) && excludedSetting(environment.Unmanaged(), state) {
				return Assessment{}, fmt.Errorf("management release required before reconciling %q", state.Subject())
			}
		}
	}
	managedInputs.attachVerifiedTreeEvidence(locked, supplyObservations)
	pathReads, err := preparePathObservations(ctx, managedInputs.requests, native...)
	if err != nil {
		return Assessment{}, fmt.Errorf("observe managed paths: %w", err)
	}
	var placementBudget rootedpath.PhysicalTraversalBudget
	if physicalBudget != nil {
		placementBudget = physicalBudget
	}
	home, unavailableHome, err := inspectOrdinaryHome(ctx, paths, currentState, placementBudget, &pathReads, aggregateInputs, selection, operationContext == reconcile.ContextInspect)
	if err != nil {
		return Assessment{}, err
	}
	placements := make(setting.Placements)
	var ownershipResult ownershipobserve.Result
	if len(native) != 0 && native[0].input != nil && native[0].input.Documents != nil {
		if err := native[0].checkPlacements(aggregateInputs.desired, currentState, operationContext == reconcile.ContextInspect, placements); err != nil {
			return Assessment{}, err
		}
		ownershipResult, err = nativeOwnershipObservations(ctx, paths, liveDestinationResolver(resolver), managedInputs, aggregateInputs, currentState, selection, native[0], operationContext == reconcile.ContextInspect, unavailableHome)
	} else {
		ownershipResult, err = buildOwnershipObservations(
			ctx,
			paths,
			liveDestinationResolver(resolver),
			managedInputs.ownership,
			aggregateInputs.ownershipProjections(),
			currentState,
			selection,
			releasing, operationContext == reconcile.ContextInspect, unavailableHome,
		)
	}
	if err != nil {
		return Assessment{}, err
	}
	if err := ownershipResult.ObserveRegistrations(ctx, paths, currentState, physicalBudget); err != nil {
		return Assessment{}, err
	}
	home.apply(&ownershipResult.ControlFacts)
	settings := setting.NewControl(ownershipResult.Owner, ownershipResult.ControlFacts)
	settings.Placements = placements
	if err := aggregateInputs.checkSeparation(ctx, paths, resolver, selectedTargets, projections, settings, operationContext == reconcile.ContextInspect); err != nil {
		return Assessment{}, err
	}
	var modes nativeModes
	if len(native) != 0 && currentState.ContainsAgentConfig() {
		modes, err = native[0].observeModes(ctx, currentState, selectedTargets, projections, locked.Locked, codecs)
		if err != nil {
			return Assessment{}, err
		}
	}
	expectations, err := managedPathExpectations(environment, locked.Locked)
	if err != nil {
		return Assessment{}, fmt.Errorf("derive managed path lock expectations: %w", err)
	}
	installations, err := (reconcileprojection.ManagedPathInput{
		Context: operationContext, Locked: locked.Locked, Expectations: expectations,
		SelectedTargets: selectedTargets, SelectedProjections: projections, SupplyObservations: supplyObservations,
		States: states, Evidence: slices.Collect(maps.Values(pathReads.retained)),
		ManageUnmanagedMatches: manageUnmanagedMatches, Settings: settings,
	}).Bind(modes.plan)
	if err != nil {
		return Assessment{}, fmt.Errorf("build managed path decisions: %w", err)
	}
	settings = installations.Settings
	narrowings, err := modes.renderNarrowings(ctx, settings)
	if err != nil {
		return Assessment{}, err
	}
	ownershipResult.Observations = modes.ordinaryObservations(settings, ownershipResult.Observations)

	if err := aggregateInputs.observeForPlanning(ctx, resolver, locked.Locked, selectedTargets, codecs, physicalBudget, AssessmentReadPurpose(operationContext), projections, settings, native...); err != nil {
		return Assessment{}, err
	}
	managedEvidence, err := pathReads.observe(ctx, ownershipResult.ResolvedPath, operationContext == reconcile.ContextInspect)
	if err != nil {
		return Assessment{}, fmt.Errorf("observe managed paths: %w", err)
	}
	desiredUses, proposals, err := knownAssets.proposedUses(aggregateInputs, codecs, addresses, projections)
	aggregateInputs.hookProposals = proposals
	if err != nil {
		return Assessment{}, err
	}
	selectedMCPContracts, err := selectedMCPProjectionContracts(locked, selection)
	if err != nil {
		return Assessment{}, err
	}
	selectedMCPContracts = slices.DeleteFunc(selectedMCPContracts, func(contract lock.LockedSubjectContract) bool {
		return !projections.Includes(contract.SubjectID())
	})
	mcpContracts, err := observationCoveredMCPProjectionContracts(
		selectedMCPContracts, aggregateInputs.aggregateDocumentObservations,
	)
	if err != nil {
		return Assessment{}, err
	}
	if projections.Restricted() && len(mcpContracts) != len(selectedMCPContracts) {
		return Assessment{}, fmt.Errorf("selected MCP setting lacks matching observation evidence")
	}

	planInput := assessmentPlanInput{
		paths: paths, environment: environment, locked: locked,
		selectedTargets: selectedTargets, selectedProjections: projections,
		expectations: expectations, currentState: currentState,
		globalCarrierClaims: globalCarrierClaims, allCarrierClaims: allCarrierClaims,
		manageUnmanagedMatches: manageUnmanagedMatches, codecs: codecs,
		operationContext: operationContext,
		installations:    installations, aggregateInputs: aggregateInputs, managedEvidence: managedEvidence,
		installedHookUses: installedUses, desiredHookUses: desiredUses,
		owner: ownershipResult.Owner, ownerReference: ownershipResult.OwnerReference,
		ownershipObservations: ownershipResult.Observations,
		nativeNarrowings:      narrowings,
	}
	if len(native) != 0 {
		planInput.nativeSources = native[0].sources
		planInput.keyRemovals = native[0].removals
	}
	configReader, err := assessmentConfigReader(native, aggregateInputs.sharedReads)
	if err != nil {
		return Assessment{}, err
	}
	attachObservations := func(assessment *Assessment) {
		assessment.OrdinaryCodexHome = home.qualified
		assessment.Settings = settings
		assessment.ApprovalRegistry = ownershipResult.ApprovalRegistry
		if len(native) != 0 {
			assessment.nativeFailures = native[0].ownership.BaselineFailures()
		}
	}
	if projections.Restricted() {
		assessment, err := assembleAssessment(ctx, planInput)
		if err != nil {
			return Assessment{}, err
		}
		attachObservations(&assessment)
		return assessment, nil
	}

	var declared []desiredextension.Extension
	for _, declaration := range environment.ManagedExtensions() {
		if !selection.Includes(declaration.Target()) {
			continue
		}
		planning, err := profile.CarrierPlanningFor(declaration.CarrierKey())
		if err != nil {
			return Assessment{}, err
		}
		if planning.Intent == profile.DeclaredIntent {
			declared = append(declared, declaration)
		}
	}
	expected, err := lockrefine.Extensions(declared)
	if err != nil {
		return Assessment{}, fmt.Errorf("normalize declared extensions: %w", err)
	}
	declarations, err := reconcilehostroute.BindCarrierDeclarations(locked, expected)
	if err != nil {
		return Assessment{}, err
	}
	carrierIntents, observable, err := reconcilehostroute.NewCarrierIntents(locked.Locked.Subjects(), declarations)
	if err != nil {
		return Assessment{}, fmt.Errorf("plan current carrier intent: %w", err)
	}

	observedClaims := append(currentState.ManagedCarrierClaims(), globalCarrierClaims.ClaimsForOwner(ownershipResult.Owner)...)
	carrierObservation := relationhost.Input{
		Paths:                paths,
		ManagedCarrierClaims: observedClaims,
		Contracts:            observable,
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
	extensionOrderFacts, err := observeExtensionOrderFacts(paths, locked, selectedTargets, native...)
	if err != nil {
		return Assessment{}, fmt.Errorf("plan extension order: %w", err)
	}

	planInput.carrierIntents = carrierIntents

	planInput.relationObservations = relationObservations
	planInput.extensionOrderFacts = extensionOrderFacts
	planInput.mcpContracts = mcpContracts
	assessment, err := assembleAssessment(ctx, planInput)
	if err != nil {
		return Assessment{}, err
	}
	attachObservations(&assessment)
	var retiring []durablecarrier.ManagedCarrierClaim
	handoff, hasHandoff := assessment.Reconciliation.CarrierHandoff()
	var handoffs reconcile.CarrierHandoffs
	if len(native) != 0 && native[0].input != nil {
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
			assessment.Orders = append(assessment.Orders, OrderWork{Binding: fact.binding, Edits: edits})
		}
	}
	retirements, err := observeClasslessRetirements(paths, locked, retiring, handoffs)
	if err != nil {
		return Assessment{}, err
	}
	assessment.Orders = append(assessment.Orders, retirements...)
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
