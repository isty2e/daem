package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// assessNativeReplacement assembles only the selected key or file operation.
// Its complete persistence epoch is preserved for execution and recovery.
func assessNativeReplacement(ctx context.Context, input Input) (Assessment, error) {
	selection := input.NativeReplacement
	if err := selection.Validate(); err != nil {
		return Assessment{}, err
	}
	if input.PersistenceEpoch == nil || input.Native == nil || input.Native.Documents == nil || input.SourceEpoch == nil {
		return Assessment{}, fmt.Errorf("replacement requires retained native observation and persistence epochs")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return Assessment{}, err
	}
	keySelection, keyed := selection.(topologyprojection.AgentConfigKeySelection)
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return Assessment{}, err
	}
	if budget != input.Native.Budget || !before.Equal(input.Native.Documents.Evidence().BeforeState()) {
		return Assessment{}, fmt.Errorf("replacement observation differs from its complete persistence epoch")
	}
	if err := input.Native.Documents.Evidence().ValidatePlanningContext(ctx, input.Native.Owner, input.Native.Registry, budget); err != nil {
		return Assessment{}, err
	}

	var source lockobserve.NativeSourceObservation
	for _, config := range input.Environment.AgentConfigs() {
		if config.ID() != selection.Declaration() {
			continue
		}
		if keyed && config.Ownership() != agentconfig.OwnershipKeys {
			return Assessment{}, fmt.Errorf("replacement supports key ownership only")
		}
		if !keyed && config.Ownership() != agentconfig.OwnershipDocument {
			return Assessment{}, fmt.Errorf("whole-document replacement requires document ownership")
		}
		source, err = input.SourceEpoch.NativeSource(ctx, config)
		if err != nil {
			return Assessment{}, err
		}
	}
	if err := source.Validate(); err != nil {
		return Assessment{}, fmt.Errorf("replacement declaration is unavailable: %w", err)
	}
	if file, ok := selection.(topologyprojection.FileReplacementSelection); ok {
		return assessNativeFileReplacement(ctx, input, before, source, file)
	}
	if !keyed {
		return Assessment{}, fmt.Errorf("unsupported selected replacement")
	}
	for _, previous := range before.ManagedPaths() {
		if id, present := topologyprojection.EntityID(previous.Subject()); present && id == selection.Declaration() {
			return Assessment{}, fmt.Errorf("replacement cannot switch document ownership to key ownership; retire the previous ownership first")
		}
	}
	inputs := managedAggregatePlanningInputs{}
	selected := make(map[topology.SubjectID]struct{})
	selectors := keySelection.Selectors()
	matched := make([]bool, len(selectors))
	for _, contract := range source.Projections() {
		_, key, native := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID())
		if !native || !keySelection.Includes(key) {
			continue
		}
		for index, selector := range selectors {
			matched[index] = matched[index] || selector.Contains(key)
		}
		inputs.expected = append(inputs.expected, contract)
		selected[contract.SubjectID()] = struct{}{}
	}
	for _, present := range matched {
		if !present {
			return Assessment{}, fmt.Errorf("a replacement selector does not select a declared atomic key")
		}
	}
	if len(inputs.expected) == 0 {
		return Assessment{}, fmt.Errorf("replacement has no declared atomic keys to select")
	}
	if err := requireNativeProjectionPermissions(source.SourceContract(), inputs.expected, nativeClaimNamespaces(input.Native.Documents), recordedNativeFootprints(before)); err != nil {
		return Assessment{}, err
	}
	inputs.desired, err = aggregateContributionsFromContracts(inputs.expected)
	if err != nil {
		return Assessment{}, err
	}
	for _, previous := range before.ManagedAggregates() {
		id, _, native := topologyprojection.AgentConfigKeyIdentity(previous.Subject())
		if native && id == selection.Declaration() {
			expected := inputs.desired[0].Contribution().Contract()
			actual := previous.Contribution().Contract()
			if actual.Address().Document() != expected.Address().Document() || actual.CodecContractID() != expected.CodecContractID() {
				return Assessment{}, fmt.Errorf("replacement cannot change the recorded host, scope, document or grammar; retire the previous ownership first")
			}
		}
		if _, present := selected[previous.Subject()]; present {
			inputs.states = append(inputs.states, previous)
		}
	}
	targets, err := reconciliationTargets(input.Selection)
	if err != nil {
		return Assessment{}, err
	}
	replacement, err := reconcileprojection.BindKeyReplacement(reconcileprojection.DocumentBinding{
		Locked: input.Lockfile.Locked, Expected: inputs.expected, Desired: inputs.desired, States: inputs.states, SelectedTargets: targets,
	}, keySelection)
	if err != nil {
		return Assessment{}, err
	}
	facts := nativeAssessmentSources{input: input.Native, sources: []lockobserve.NativeSourceObservation{source}}
	observations, err := observeAggregateSelections(ctx, input.Resolver, replacement.Reads(), input.Codecs, documentReads{purpose: configuration.RequiredRead, budget: budget}, facts)
	if err != nil {
		return Assessment{}, err
	}
	projection, err := input.Native.Documents.Evidence().Ownership(ctx)
	if err != nil {
		return Assessment{}, err
	}
	var units []observe.ControlUnit
	for _, address := range inputs.ownershipProjections() {
		units = append(units, observe.DocumentUnit(address.Document(), address.Footprint()))
	}
	ownership, err := input.Native.SelectedOwnership(ctx, input.Paths, projection, units)
	if err != nil {
		return Assessment{}, err
	}
	decisions, err := replacement.Assess(reconcileprojection.DocumentEvidence{
		Evidence: observations.evidence, Failures: observations.failures, Preconditions: observations.preconditions,
		Settings: setting.NewControl(input.Native.Owner, ownership.ControlFacts), Codecs: input.Codecs,
	})
	if err != nil {
		return Assessment{}, err
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context, Aggregates: decisions})
	if err != nil {
		return Assessment{}, err
	}
	claims, err := input.PersistenceEpoch.CarrierClaims()
	if err != nil {
		return Assessment{}, err
	}
	return Assessment{
		StatePath: input.Paths.StatefilePath, CurrentState: before, GlobalCarrierClaims: claims,
		Reconciliation: result, AggregateEvidence: observations.evidence,
		Owner: input.Native.Owner, Ownership: ownership.Observations, SelectedTargets: targets,
		OwnerReference:   input.Native.OwnerReference,
		NativeSources:    []lockobserve.NativeSourceObservation{source},
		ApprovalRegistry: ownership.ApprovalRegistry,
	}.finishReplacement(ctx, input.Native, nil)
}

func (assessment Assessment) finishReplacement(ctx context.Context, native *NativeAssessmentInput, sources pathSources) (Assessment, error) {
	configs, err := nativeConfigurations(assessment.NativeSources, nativeSourceInspection{})
	if err != nil {
		return Assessment{}, err
	}
	if err := assessment.bindNativeDocuments(ctx, native, configs); err != nil {
		return Assessment{}, err
	}
	if err := assessment.bindNativeEvidence(native); err != nil {
		return Assessment{}, err
	}
	if sources != nil {
		assessment.Preview, err = assessment.copyPreviews(ctx, sources)
		if err != nil {
			return Assessment{}, err
		}
	}
	return assessment, nil
}
