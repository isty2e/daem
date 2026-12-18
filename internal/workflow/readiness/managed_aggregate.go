package readiness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

type managedAggregatePlanningInputs struct {
	resolvedAssets          map[topology.SubjectID]string
	hookProposals           map[topology.SubjectID]reconcile.HookProposal
	expected                []lock.LockedSubjectContract
	desired                 []aggregate.SubjectContribution
	states                  []durable.ManagedAggregateState
	hooks                   topologyhook.Model
	hookAssetConstraints    []reconcileprojection.AggregateSubjectConstraint
	nativeSourceConstraints []reconcileprojection.AggregateSubjectConstraint
	aggregateDocumentObservations
}

func (input managedAggregatePlanningInputs) ownershipProjections() []aggregate.ProjectionAddress {
	byAddress := make(map[aggregate.ProjectionAddress]struct{}, len(input.desired)+len(input.states))
	for _, desired := range input.desired {
		byAddress[desired.Contribution().Address()] = struct{}{}
	}
	for _, state := range input.states {
		byAddress[state.Contribution().Address()] = struct{}{}
	}
	result := make([]aggregate.ProjectionAddress, 0, len(byAddress))
	for address := range byAddress {
		result = append(result, address)
	}
	sort.Slice(result, func(left int, right int) bool {
		return aggregateProjectionKey(result[left]) < aggregateProjectionKey(result[right])
	})
	return result
}

type aggregateDocumentObservations struct {
	evidence      []observe.AggregateEvidence
	failures      []observe.AggregateObservationFailure
	preconditions []observe.AggregatePreconditionEvidence
	codexReads    map[string]configRead
	retainedPiMCP map[aggregate.ProjectionAddress]aggregate.ProjectionContract
}

func lowerManagedAggregates(
	resolver liveobserve.DestinationResolver,
	environment desired.Environment,
	locked lock.LockedSection,
	currentState durable.Snapshot,
	selection targetselection.Selection,
	hookEncoder commandhook.ContributionEncoder,
	mcpEncoder lockrefine.MCPContributionEncoder,
	projections reconcile.SelectedProjections,
	native ...nativeAssessmentSources,
) (managedAggregatePlanningInputs, error) {
	hooks, err := environment.ManagedHooks()
	if err != nil {
		return managedAggregatePlanningInputs{}, err
	}
	assets := environment.ManagedHookAssets()
	lowered, err := topologyhook.Lower(assets, hooks)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("lower Hook topology: %w", err)
	}
	expected, err := lockrefine.HookContributions(
		hooks,
		lowered,
		hookEncoder,
	)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("lower expected Hook contributions: %w", err)
	}
	mcpExpected, err := lockrefine.ManagedMCPSubjects(environment, mcpEncoder)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("lower expected MCP contributions: %w", err)
	}
	expected = append(expected, mcpExpected...)
	expectedAssetPaths, err := lockrefine.ExpectedHookAssetPaths(assets, lowered, locked)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("lower expected HookAsset paths: %w", err)
	}
	assetPaths, err := resolvedHookAssetPaths(resolver, locked, lowered, selection, expectedAssetPaths)
	if err != nil {
		return managedAggregatePlanningInputs{}, err
	}
	hookAssetConstraints, err := assetPaths.constraints(lowered, selection, projections)
	if err != nil {
		return managedAggregatePlanningInputs{}, err
	}
	desiredContributions, err := commandhook.ContributionsWithAvailablePaths(
		hooks,
		lowered,
		assetPaths.available,
		hookEncoder,
	)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("refine desired Hook contributions: %w", err)
	}
	mcpDesired, err := aggregateContributionsFromContracts(mcpExpected)
	if err != nil {
		return managedAggregatePlanningInputs{}, fmt.Errorf("refine desired MCP contributions: %w", err)
	}
	desiredContributions = append(desiredContributions, mcpDesired...)
	var nativeSourceConstraints []reconcileprojection.AggregateSubjectConstraint
	if len(native) != 0 {
		frozen := native[0].inspection.keys
		nativeSourceConstraints = native[0].inspection.constraints
		contributions, err := aggregateContributionsFromContracts(frozen)
		if err != nil {
			return managedAggregatePlanningInputs{}, err
		}
		expected = append(expected, frozen...)
		desiredContributions = append(desiredContributions, contributions...)
		for _, source := range native[0].sources {
			placement, _ := source.SourceContract().AgentConfigPlacement()
			if placement.Ownership() != agentconfig.OwnershipKeys {
				continue
			}
			narrowed := false
			if native[0].preparation != nil {
				for _, action := range native[0].preparation.Narrowings() {
					if action.SourceContract().EntityID() == source.SourceContract().EntityID() {
						narrowed = true
						break
					}
				}
			}
			if narrowed {
				continue
			}
			contracts := source.Projections()
			contributions, err := aggregateContributionsFromContracts(contracts)
			if err != nil {
				return managedAggregatePlanningInputs{}, err
			}
			expected = append(expected, contracts...)
			desiredContributions = append(desiredContributions, contributions...)
		}
	}
	return managedAggregatePlanningInputs{
		expected: expected, desired: desiredContributions, states: currentState.ManagedAggregates(), hooks: lowered, resolvedAssets: assetPaths.available,
		hookAssetConstraints:    hookAssetConstraints,
		nativeSourceConstraints: nativeSourceConstraints,
	}, nil
}

func (inputs *managedAggregatePlanningInputs) observeForPlanning(
	ctx context.Context, resolver liveobserve.DestinationResolver, selection targetselection.Selection,
	codecs aggregate.CodecCatalog, physicalBudget *physicalwork.Budget, projections reconcile.SelectedProjections,
	native ...nativeAssessmentSources,
) error {
	if len(native) != 0 && native[0].preparation != nil {
		inputs.states = native[0].preparation.RemainingManagedAggregates()
	}
	var pathBudget rootedpath.PhysicalTraversalBudget
	if physicalBudget != nil {
		pathBudget = physicalBudget
	}
	observedDesired, observedStates := inputs.desired, inputs.states
	if projections.LimitsEffects() {
		observedDesired = nil
		for _, item := range inputs.desired {
			if projections.Includes(item.SubjectID()) {
				observedDesired = append(observedDesired, item)
			}
		}
		observedStates = nil
		for _, state := range inputs.states {
			if projections.Includes(state.Subject()) {
				observedStates = append(observedStates, state)
			}
		}
	}
	observations, err := observeAggregateDocuments(
		ctx,
		resolver,
		observedDesired,
		observedStates,
		selection,
		codecs,
		pathBudget,
		native...,
	)
	if err != nil {
		return err
	}
	inputs.aggregateDocumentObservations = observations
	return nil
}

func aggregateContributionsFromContracts(
	contracts []lock.LockedSubjectContract,
) ([]aggregate.SubjectContribution, error) {
	result := make([]aggregate.SubjectContribution, 0, len(contracts))
	for index, contract := range contracts {
		contribution, present, err := contract.ManagedAggregateContribution()
		if err != nil {
			return nil, fmt.Errorf("aggregate contract[%d]: %w", index, err)
		}
		if !present {
			return nil, fmt.Errorf("aggregate contract[%d] has no aggregate realization", index)
		}
		result = append(result, contribution)
	}
	return result, nil
}

type hookAssetPathSelection struct {
	available map[topology.SubjectID]string
	blocked   map[topology.SubjectID]reconcile.ActionReason
}

func resolvedHookAssetPaths(
	resolver liveobserve.DestinationResolver,
	locked lock.LockedSection,
	lowered topologyhook.Model,
	selection targetselection.Selection,
	expectedPaths []lock.LockedSubjectContract,
) (hookAssetPathSelection, error) {
	expected := make(map[topology.SubjectID]lock.LockedSubjectContract, len(expectedPaths))
	for _, contract := range expectedPaths {
		expected[contract.SubjectID()] = contract
	}

	result := hookAssetPathSelection{
		available: make(map[topology.SubjectID]string, len(expected)),
		blocked:   make(map[topology.SubjectID]reconcile.ActionReason),
	}
	for _, asset := range lowered.AssetProjections() {
		subject := asset.SubjectID()
		if !selection.IncludesAny(lowered.ConsumerTargetsOf(subject)) {
			continue
		}
		wanted, hasSupply := expected[subject]
		actual, lockedPath := locked.Subject(subject)
		if !hasSupply || !lockedPath {
			result.blocked[subject] = reconcile.ReasonMissingLock
			continue
		}
		if !actual.Equal(wanted) {
			result.blocked[subject] = reconcile.ReasonStaleLock
			continue
		}

		realization, _ := wanted.Realization()
		projection, _ := realization.ManagedPathProjection()
		physical, err := resolver(projection.Destination())
		if err != nil {
			return hookAssetPathSelection{}, fmt.Errorf("resolve HookAsset %q path: %w", asset.EntityID().Name(), err)
		}
		result.available[subject] = physical
	}
	return result, nil
}

func (paths hookAssetPathSelection) constraints(
	lowered topologyhook.Model,
	selection targetselection.Selection,
	projections reconcile.SelectedProjections,
) ([]reconcileprojection.AggregateSubjectConstraint, error) {
	if len(paths.blocked) == 0 {
		return nil, nil
	}
	var constraints []reconcileprojection.AggregateSubjectConstraint
	for _, hook := range lowered.Projections() {
		if !selection.Includes(hook.Target()) || !projections.Includes(hook.SubjectID()) {
			continue
		}
		for _, asset := range lowered.AssetSubjectsOf(hook.SubjectID()) {
			reason, blocked := paths.blocked[asset]
			if !blocked {
				continue
			}
			constraint, err := reconcileprojection.NewAggregateSubjectConstraint(
				hook.SubjectID(), reason, fmt.Sprintf("hook asset path for %q needs a matching lock", asset.Key()),
			)
			if err != nil {
				return nil, err
			}
			constraints = append(constraints, constraint)
			break
		}
	}
	return constraints, nil
}

func observeAggregateDocuments(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	desiredContributions []aggregate.SubjectContribution,
	states []durable.ManagedAggregateState,
	selection targetselection.Selection,
	codecs aggregate.CodecCatalog,
	codexPathBudget rootedpath.PhysicalTraversalBudget,
	native ...nativeAssessmentSources,
) (aggregateDocumentObservations, error) {
	contractsByDocument := make(map[aggregate.DocumentCodecKey]map[aggregate.ProjectionAddress]aggregate.ProjectionContract)
	contractsByAddress := make(map[aggregate.ProjectionAddress]aggregate.ProjectionContract)
	retained := reconcileprojection.PiMCPRetentions(desiredContributions, states, reconcile.SelectedProjections{})
	addContract := func(contract aggregate.ProjectionContract) error {
		address := contract.Address()
		if !selection.Includes(address.Document().Target()) {
			return nil
		}
		if previous, duplicate := contractsByAddress[address]; duplicate && !previous.Equal(contract) {
			if aggregate.IsPiMCPUpgrade(contract, previous) {
				return nil
			}

			return fmt.Errorf("aggregate document contains contract drift at %q", address.KeyPath().String())
		}

		document := contract.DocumentCodecKey()
		contracts := contractsByDocument[document]
		if contracts == nil {
			contracts = make(map[aggregate.ProjectionAddress]aggregate.ProjectionContract)
			contractsByDocument[document] = contracts
		}
		contractsByAddress[address] = contract.Clone()
		contracts[address] = contract.Clone()
		return nil
	}
	for _, item := range desiredContributions {
		contract := item.Contribution().Contract()
		if prior, ok := retained[contract.Address()]; ok {
			contract = prior
		}
		if err := addContract(contract); err != nil {
			return aggregateDocumentObservations{}, err
		}
	}
	for _, state := range states {
		if err := addContract(state.Contribution().Contract()); err != nil {
			return aggregateDocumentObservations{}, err
		}
	}
	managedSubjects := make(map[topology.SubjectID]struct{}, len(states))
	for _, state := range states {
		if !selection.Includes(state.Contribution().Target()) {
			continue
		}
		if _, duplicate := managedSubjects[state.Subject()]; duplicate {
			return aggregateDocumentObservations{}, fmt.Errorf(
				"duplicate managed aggregate state for subject %q",
				state.Subject(),
			)
		}
		managedSubjects[state.Subject()] = struct{}{}
	}
	documents := make([]aggregate.DocumentCodecKey, 0, len(contractsByDocument))
	for document := range contractsByDocument {
		documents = append(documents, document)
	}
	sort.Slice(documents, func(left int, right int) bool {
		return documents[left].Compare(documents[right]) < 0
	})
	selections := make([]aggregate.Selection, 0, len(documents))
	for _, address := range documents {
		contracts := make([]aggregate.ProjectionContract, 0, len(contractsByDocument[address]))
		for _, contract := range contractsByDocument[address] {
			contracts = append(contracts, contract)
		}
		selected, err := aggregate.NewSelection(contracts)
		if err != nil {
			return aggregateDocumentObservations{}, err
		}
		selections = append(selections, selected)
	}
	result, err := observeAggregateSelections(ctx, resolver, selections, codecs, codexPathBudget, native...)
	result.retainedPiMCP = retained
	return result, err
}

func observeAggregateSelections(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	selections []aggregate.Selection,
	codecs aggregate.CodecCatalog,
	codexPathBudget rootedpath.PhysicalTraversalBudget,
	native ...nativeAssessmentSources,
) (aggregateDocumentObservations, error) {
	result := aggregateDocumentObservations{
		evidence:      make([]observe.AggregateEvidence, 0, len(selections)),
		failures:      make([]observe.AggregateObservationFailure, 0),
		preconditions: make([]observe.AggregatePreconditionEvidence, 0),
		codexReads:    make(map[string]configRead),
	}
	readHookConfig := result.codexHookConfigReader(codexPathBudget, native)
	// All views of a document share its image or its read failure.
	reads := make(map[aggregate.DocumentAddress]configRead)
observeSelection:
	for _, selected := range selections {
		address := selected.DocumentCodecKey()
		retained, retainedMode, hasRetained := retainedNativeDocument(native, address.DocumentAddress())
		if len(native) != 0 {
			if unavailable, present := nativeDocumentUnavailable(native[0].input, address.DocumentAddress()); present {
				if _, nativeCodec := aggregate.AgentConfigSyntaxForCodec(selected.CodecContractID()); !nativeCodec {
					if err := requireOrdinaryNativeSourceAgreement(ctx, liveDestinationResolver(resolver), native, address.DocumentAddress()); err != nil {
						return aggregateDocumentObservations{}, err
					}
				}
				failed, err := observe.NewUnavailableAggregateObservation(selected, unavailable.Reason())
				if err != nil {
					return aggregateDocumentObservations{}, err
				}
				result.failures = append(result.failures, failed)
				continue
			}
		}
		codec, ok := codecs.Lookup(selected.CodecContractID())
		if !ok {
			return aggregateDocumentObservations{}, fmt.Errorf("aggregate codec %q is not admitted", selected.CodecContractID())
		}
		var preconditions []aggregate.OperationPrecondition
		var admitted bool
		var err error
		if _, native := aggregate.AgentConfigSyntaxForCodec(selected.CodecContractID()); native {
			if !hasRetained {
				return aggregateDocumentObservations{}, fmt.Errorf("native aggregate requires its selected document observation")
			}
			_, err = profile.NewNativeAggregateOperationContract(codecs, selected)
			admitted = err == nil
		} else {
			preconditions, admitted, err = aggregate.OperationPreconditionsForSelection(selected)
		}
		if err != nil {
			return aggregateDocumentObservations{}, err
		}
		if !admitted {
			return aggregateDocumentObservations{}, fmt.Errorf(
				"aggregate codec %q has no operation-precondition profile",
				selected.CodecContractID(),
			)
		}
		if _, nativeCodec := aggregate.AgentConfigSyntaxForCodec(selected.CodecContractID()); !nativeCodec && hasRetained {
			if err := requireOrdinaryNativeSourceAgreement(ctx, liveDestinationResolver(resolver), native, address.DocumentAddress()); err != nil {
				return aggregateDocumentObservations{}, err
			}
		}
		for _, precondition := range preconditions {
			var satisfied bool
			if len(native) != 0 {
				if unavailable, present := nativeDocumentUnavailable(native[0].input, precondition.DocumentAddress()); present {
					if err := requireOrdinaryNativeSourceAgreement(ctx, liveDestinationResolver(resolver), native, precondition.DocumentAddress()); err != nil {
						return aggregateDocumentObservations{}, err
					}
					failed, err := observe.NewUnavailableAggregatePrerequisite(selected, observe.UnavailableDocumentPrerequisite{
						Destination: precondition.DocumentAddress().AggregateRoot(), Reason: unavailable.Reason(),
					})
					if err != nil {
						return aggregateDocumentObservations{}, err
					}
					result.failures = append(result.failures, failed)
					continue observeSelection
				}
			}
			preconditionDocument, _, retainedPrecondition := retainedNativeDocument(native, precondition.DocumentAddress())
			if retainedPrecondition {
				if err := requireOrdinaryNativeSourceAgreement(ctx, liveDestinationResolver(resolver), native, precondition.DocumentAddress()); err != nil {
					return aggregateDocumentObservations{}, err
				}
				satisfied = preconditionDocument.Exists() != (precondition.Kind() == aggregate.OperationPreconditionDocumentAbsent)
			} else {
				satisfied, err = observeAggregatePrecondition(ctx, resolver, precondition)
				if err != nil {
					return aggregateDocumentObservations{}, err
				}
			}
			observed, err := observe.NewAggregatePreconditionEvidence(address, precondition, satisfied)
			if err != nil {
				return aggregateDocumentObservations{}, err
			}
			result.preconditions = append(result.preconditions, observed)
		}
		logical := address.DocumentAddress().AggregateRoot()
		if err := liveobserve.ValidateAggregateReadPreconditions(ctx, logical, resolver, readHookConfig); err != nil {
			var unavailable observe.UnavailableDocumentPrerequisite
			if !errors.As(err, &unavailable) {
				return aggregateDocumentObservations{}, err
			}
			failed, err := observe.NewUnavailableAggregatePrerequisite(selected, unavailable)
			if err != nil {
				return aggregateDocumentObservations{}, err
			}
			result.failures = append(result.failures, failed)
			continue
		}
		document := retained
		var mode os.FileMode
		if hasRetained {
			if retainedMode != nil {
				mode = retainedMode.FileMode()
			}
		} else {
			read, present := reads[address.DocumentAddress()]
			if !present {
				physical, err := resolver(logical)
				if err != nil {
					return aggregateDocumentObservations{}, fmt.Errorf("resolve aggregate document %q: %w", logical, err)
				}
				if address.DocumentAddress().Target() == target.TargetCodex {
					read, err = result.readCodexAggregateDocument(ctx, physical, codec.MaximumDocumentBytes(), codexPathBudget, nil)
				} else {
					read, err = readAggregateDocument(ctx, physical, codec.MaximumDocumentBytes())
				}
				if err != nil {
					if errors.Is(err, filesnapshot.ErrNotRegular) || errors.Is(err, filesnapshot.ErrSymlink) {
						return aggregateDocumentObservations{}, &observe.AggregateDocumentTypeError{Address: address.DocumentAddress()}
					}
					return aggregateDocumentObservations{}, fmt.Errorf("read aggregate document %q: %w", logical, err)
				}
				reads[address.DocumentAddress()] = read
			} else if read.document.ContentSize() > codec.MaximumDocumentBytes() {
				return aggregateDocumentObservations{}, filesnapshot.ErrLimitExceeded
			}
			if read.unavailable != "" {
				failed, err := observe.NewUnavailableAggregateObservation(selected, read.unavailable)
				if err != nil {
					return aggregateDocumentObservations{}, err
				}
				result.failures = append(result.failures, failed)
				continue
			}
			document, mode = read.document, read.mode
		}
		snapshot, failure := codec.Read(document, selected)
		if failure != nil {
			failed, err := observe.NewAggregateObservationFailure(document, selected, mode, failure)
			if err != nil {
				return aggregateDocumentObservations{}, err
			}
			result.failures = append(result.failures, failed)
			continue
		}
		observed, err := observe.NewAggregateEvidence(document, snapshot, mode)
		if err != nil {
			return aggregateDocumentObservations{}, err
		}
		result.evidence = append(result.evidence, observed)
	}
	return result, nil
}

func aggregateDocumentKey(address aggregate.DocumentAddress) string {
	return string(address.Target()) + "\x00" + string(address.Scope()) + "\x00" + address.AggregateRoot().String()
}

func aggregateProjectionKey(address aggregate.ProjectionAddress) string {
	return aggregateDocumentKey(address.Document()) + "\x00" +
		address.PlacementID() + "\x00" +
		string(address.MergeUnit()) + "\x00" +
		address.KeyPath().String()
}
