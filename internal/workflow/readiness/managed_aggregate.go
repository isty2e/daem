package readiness

import (
	"context"
	"fmt"
	"iter"
	"os"
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/realization/aggregate"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

type managedAggregatePlanningInputs struct {
	documents               setting.Documents
	resolvedAssets          map[topology.SubjectID]string
	hookProposals           setting.HookProposals
	expected                []lock.LockedSubjectContract
	desired                 []aggregate.SubjectContribution
	states                  []durable.ManagedAggregateState
	hooks                   topologyhook.Model
	hookAssetConstraints    []setting.Constraint
	nativeSourceConstraints []setting.Constraint
	aggregateDocumentObservations
}

func (input managedAggregatePlanningInputs) placements() iter.Seq[aggregate.ProjectionAddress] {
	return func(yield func(aggregate.ProjectionAddress) bool) {
		for _, desired := range input.desired {
			if !yield(desired.Contribution().Address()) {
				return
			}
		}
		for _, state := range input.states {
			if !yield(state.Contribution().Address()) {
				return
			}
		}
	}
}

func (input managedAggregatePlanningInputs) ownershipProjections() []aggregate.ProjectionAddress {
	byAddress := make(map[aggregate.ProjectionAddress]struct{}, len(input.desired)+len(input.states))
	for address := range input.placements() {
		byAddress[address] = struct{}{}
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
	sharedReads   map[string]configRead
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
	var nativeSourceConstraints []setting.Constraint
	if len(native) != 0 {
		nativeSourceConstraints = native[0].inspection.constraints
		for _, config := range native[0].configurations {
			expected = append(expected, config.keys...)
			desiredContributions = append(desiredContributions, config.values...)
		}
	}
	return managedAggregatePlanningInputs{
		expected: expected, desired: desiredContributions, states: currentState.ManagedAggregates(), hooks: lowered, resolvedAssets: assetPaths.available,
		hookAssetConstraints:    hookAssetConstraints,
		nativeSourceConstraints: nativeSourceConstraints,
	}, nil
}

func (inputs *managedAggregatePlanningInputs) observeForPlanning(
	ctx context.Context, resolver liveobserve.DestinationResolver, locked lock.LockedSection, targets reconcile.SelectedTargets,
	codecs aggregate.CodecCatalog, physicalBudget *physicalwork.Budget, purpose configuration.ReadPurpose, projections reconcile.SelectedProjections, control setting.Control,
	native ...nativeAssessmentSources,
) error {
	source := reconcileprojection.DocumentBinding{
		Locked: locked, Expected: inputs.expected, Desired: inputs.desired, States: inputs.states,
		Constraints:     slices.Concat(inputs.hookAssetConstraints, inputs.nativeSourceConstraints),
		SelectedTargets: targets, SelectedProjections: projections, Settings: control, Codecs: codecs,
	}
	layout, err := source.Bind()
	if err != nil {
		return err
	}
	var budget rootedpath.PhysicalTraversalBudget
	if physicalBudget != nil {
		budget = physicalBudget
	}
	observations, err := observeAggregateSelections(ctx, resolver, layout.Reads(), codecs, documentReads{budget: budget, purpose: purpose, facts: control.Physical.Facts}, native...)
	if err != nil {
		return err
	}
	inputs.documents = layout
	observations.retainedPiMCP = layout.RetainedPiMCP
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
) ([]setting.Constraint, error) {
	if len(paths.blocked) == 0 {
		return nil, nil
	}
	var constraints []setting.Constraint
	for _, hook := range lowered.Projections() {
		if !selection.Includes(hook.Target()) || !projections.Includes(hook.SubjectID()) {
			continue
		}
		for _, asset := range lowered.AssetSubjectsOf(hook.SubjectID()) {
			reason, blocked := paths.blocked[asset]
			if !blocked {
				continue
			}
			constraint, err := setting.NewConstraint(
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
	selection targetselection.Selection,
	codecs aggregate.CodecCatalog,
	budget rootedpath.PhysicalTraversalBudget,
	native ...nativeAssessmentSources,
) (aggregateDocumentObservations, error) {
	targets, err := reconciliationTargets(selection)
	if err != nil {
		return aggregateDocumentObservations{}, err
	}
	expected := make(map[topology.SubjectID]aggregate.SubjectContribution)
	for _, item := range desiredContributions {
		if !selection.Includes(item.Contribution().Target()) {
			return aggregateDocumentObservations{}, fmt.Errorf("aggregate projection subject %q is outside target selection", item.SubjectID())
		}
		expected[item.SubjectID()] = item
	}
	layout, err := (setting.Participants{
		Expected: expected, Desired: desiredContributions, SelectedTargets: targets,
	}).GroupDocuments()
	if err != nil {
		return aggregateDocumentObservations{}, err
	}
	return observeAggregateSelections(ctx, resolver, layout.Reads(), codecs, documentReads{budget: budget, purpose: configuration.InspectOutputs}, native...)
}

type documentReads struct {
	budget  rootedpath.PhysicalTraversalBudget
	purpose configuration.ReadPurpose
	facts   observe.ControlFacts
}

func observeAggregateSelections(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	selections []aggregate.Selection,
	codecs aggregate.CodecCatalog,
	request documentReads,
	native ...nativeAssessmentSources,
) (aggregateDocumentObservations, error) {
	result := aggregateDocumentObservations{
		evidence:      make([]observe.AggregateEvidence, 0, len(selections)),
		failures:      make([]observe.AggregateObservationFailure, 0),
		preconditions: make([]observe.AggregatePreconditionEvidence, 0),
		sharedReads:   make(map[string]configRead),
	}
	readHookConfig := result.codexHookConfigReader(request.budget, native)
	// All views of a document share its image or its read failure.
	reads := make(map[aggregate.DocumentAddress]configRead)
observeSelection:
	for _, selected := range selections {
		address := selected.DocumentCodecKey()
		if request.facts.Unlocated(address.DocumentAddress()) {
			failed, err := observe.NewUnavailableAggregateObservation(selected, observe.DocumentAddressUnavailable)
			if err != nil {
				return aggregateDocumentObservations{}, err
			}
			result.failures = append(result.failures, failed)
			continue
		}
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
			unavailable, ok := err.(observe.UnavailableDocumentPrerequisite)
			if !ok {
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
				physical := request.facts.Entries[address.DocumentAddress()].Path
				if physical == "" {
					physical, err = resolver(logical)
				}
				if err != nil {
					return aggregateDocumentObservations{}, fmt.Errorf("resolve aggregate document %q: %w", logical, err)
				}
				read, err = result.readOrdinary(ctx, request, address.DocumentAddress(), physical, codec.MaximumDocumentBytes())
				if err != nil {
					if err == observe.DocumentReadWrongType || err == filesnapshot.ErrSymlink {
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
