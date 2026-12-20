package readiness

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

// NativeAssessmentInput borrows observation-only facts for this assessment.
// The caller keeps the batch's selected roots and pending allocation alive.
type NativeAssessmentInput struct {
	Documents      *journalpublication.NativeDocumentObservationBatch
	Registry       ownership.Registry
	Owner          stateauthority.Authority
	OwnerReference pathauthority.Reference
	Budget         *physicalwork.Budget
}

type nativeAssessmentSources struct {
	ownership      journalobservation.OwnershipProjection
	input          *NativeAssessmentInput
	sources        []lockobserve.NativeSourceObservation
	removals       *keyRemovalChecks
	configurations []nativeConfiguration
	requests       []setting.ModeRequest
	inspection     nativeSourceInspection
}

func (input NativeAssessmentInput) validatePersistenceEpoch(ctx context.Context, epoch *PersistenceEpoch, before durable.Snapshot) error {
	if epoch == nil || input.Documents == nil {
		return fmt.Errorf("native observation requires its selected persistence epoch and document batch")
	}
	budget, err := epoch.PhysicalBudget()
	if err != nil {
		return err
	}
	if budget != input.Budget || !input.Documents.Evidence().BeforeState().Equal(before) {
		return fmt.Errorf("native observation differs from its complete persistence epoch or pending allocation")
	}
	return input.Documents.Evidence().ValidateAssessmentContext(ctx, input.Owner, input.Registry, input.Budget)
}

// NativeAssessmentError reports the reconciliation reason without losing the ownership error.
func NativeAssessmentError(err error) error {
	if errors.Is(err, ownership.ErrClaimMissing) {
		return fmt.Errorf("%s: %w", reconcile.ReasonOwnershipClaimMissing, err)
	}
	return err
}

var errOrdinaryNativeSourceMismatch = errors.New("source differs from its retained native namespace")

func requireOrdinaryNativeSourceAgreement(ctx context.Context, resolver liveDestinationResolver, sources []nativeAssessmentSources, address aggregate.DocumentAddress) error {
	logical := address.AggregateRoot()
	if len(sources) == 0 || sources[0].input == nil || sources[0].input.Documents == nil {
		return fmt.Errorf("ordinary document %q has no retained native namespace", logical)
	}
	input := sources[0].input
	for _, namespace := range input.Documents.Evidence().Locations() {
		if !slices.Contains(namespace.Addresses(), address) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		path, err := resolver(logical)
		if err != nil {
			return fmt.Errorf("resolve ordinary document %q: %w", logical, err)
		}
		referent, err := rootedpath.ResolveFutureReferentPathBounded(path, physicalwork.MaximumPhysicalPathDepth, input.Budget)
		if err != nil {
			return fmt.Errorf("resolve ordinary document referent %q: %w", logical, err)
		}
		observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(referent, physicalwork.MaximumPhysicalPathDepth, input.Budget)
		if err != nil {
			return fmt.Errorf("observe ordinary document source %q: %w", logical, err)
		}
		if !observed.Equal(namespace.Observation()) {
			return fmt.Errorf("ordinary document %q: %w", logical, errOrdinaryNativeSourceMismatch)
		}
		return ctx.Err()
	}
	return fmt.Errorf("ordinary document %q has no retained native namespace", logical)
}

// verifyNativeSources also runs at the end of assessment. A fresh source
// check can invalidate the assessment, never replace its ownership facts.
func verifyNativeSources(ctx context.Context, input Input, before durable.Snapshot, epoch lockobserve.SourceEpoch, inspection nativeSourceInspection) ([]lockobserve.NativeSourceObservation, error) {
	sources, err := epoch.NativeSources(ctx, inspection.verifiable(input.Environment.ManagedAgentConfigs()), input.Selection)
	if err != nil {
		return nil, err
	}
	if input.Native == nil || input.Native.Documents == nil {
		if len(sources) != 0 {
			return nil, fmt.Errorf("native source requires its selected document observation")
		}
		return nil, nil
	}
	if input.Context != reconcile.ContextInspect {
		if err := requireNativeSourcePermissions(sources, input.Native.Documents, before); err != nil {
			return nil, err
		}
	}
	if err := input.Native.validatePersistenceEpoch(ctx, input.PersistenceEpoch, before); err != nil {
		return nil, err
	}
	if err := input.Native.Budget.RequireCapturePending(); err != nil {
		return nil, err
	}
	return sources, nil
}

func prepareNativeAssessmentSources(ctx context.Context, input Input, before durable.Snapshot, epoch lockobserve.SourceEpoch, inspection nativeSourceInspection) (nativeAssessmentSources, error) {
	sources, err := verifyNativeSources(ctx, input, before, epoch, inspection)
	if err != nil {
		return nativeAssessmentSources{}, err
	}
	facts := nativeAssessmentSources{input: input.Native, sources: sources, inspection: inspection}

	requireDocument := func(address aggregate.DocumentAddress) error {
		if _, unavailable := nativeDocumentUnavailable(facts.input, address); unavailable || facts.input != nil && facts.input.Documents != nil && facts.input.Documents.Evidence().Unlocated(address) {
			return nil
		}
		if _, _, present := retainedNativeDocument([]nativeAssessmentSources{facts}, address); !present {
			return fmt.Errorf("native aggregate requires its retained rooted document observation")
		}
		return nil
	}
	for _, state := range before.ManagedAggregates() {
		if _, native := aggregate.AgentConfigSyntaxForCodec(state.Contribution().CodecContractID()); native && input.Selection.Includes(state.Contribution().Target()) {
			if err := requireDocument(state.Contribution().Contract().Address().Document()); err != nil {
				return nativeAssessmentSources{}, err
			}
		}
	}

	facts.configurations, err = nativeConfigurations(sources, inspection)
	if err != nil {
		return nativeAssessmentSources{}, err
	}
	if before.ContainsAgentConfig() {
		facts.requests, err = modeRequests(input.Environment.ManagedAgentConfigs(), facts.configurations)
		if err != nil {
			return nativeAssessmentSources{}, err
		}
		if epoch.ChecksKeyRemovals() {
			facts.removals, err = bindKeyRemovals(input, epoch, facts.requests, before.ManagedAggregates())
			if err != nil {
				return nativeAssessmentSources{}, err
			}
		}
	}
	for _, config := range facts.configurations {
		if config.failure.Reason != "" || !config.request.Whole && len(config.keys) == 0 {
			continue
		}
		if err := requireDocument(config.request.Document); err != nil {
			return nativeAssessmentSources{}, err
		}
	}
	if input.Native != nil && input.Native.Documents != nil {
		facts.ownership, err = input.Native.Documents.Evidence().InspectOwnership(ctx)
		if err != nil {
			return nativeAssessmentSources{}, err
		}
	}
	return facts, nil
}

func nativeOwnershipObservations(ctx context.Context, paths daempaths.Paths, resolver liveDestinationResolver, managed managedPathPlanningInputs, aggregates managedAggregatePlanningInputs, before durable.Snapshot, selection targetselection.Selection, facts nativeAssessmentSources, inspect bool, unavailableHome output.RootRole) (ownershipobserve.Result, error) {
	native, projection := facts.input, facts.ownership
	batch := native.Documents.Evidence()
	var ordinaryProjections []aggregate.ProjectionAddress
	var nativeProjections []aggregate.ProjectionAddress
	for _, address := range aggregates.ownershipProjections() {
		if !selection.Includes(address.Document().Target()) || batch.Unlocated(address.Document()) {
			continue
		}
		_, unavailable := nativeDocumentUnavailable(native, address.Document())
		if _, _, retained := native.Documents.Evidence().Document(address.Document()); retained || unavailable {
			nativeProjections = append(nativeProjections, address)
		} else {
			ordinaryProjections = append(ordinaryProjections, address)
		}
	}
	var retainedKeys []aggregate.ProjectionAddress
	var ordinaryStates []aggregate.ProjectionAddress
	for _, state := range before.ManagedAggregates() {
		key := state.Contribution().Address()
		address := key.Document()
		if batch.Unlocated(address) {
			continue
		}
		_, unavailable := nativeDocumentUnavailable(native, address)
		if _, _, retained := native.Documents.Evidence().Document(address); !retained && !unavailable {
			ordinaryStates = append(ordinaryStates, key)
		} else if selection.Includes(address.Target()) {
			retainedKeys = append(retainedKeys, key)
		}
	}
	var ordinaryPaths []ownershipobserve.ManagedPathInput
	var ordinaryPathStates []durable.ManagedPathState
	var nativePaths []aggregate.DocumentAddress
	for index, request := range managed.requests {
		if !aggregate.IsAgentConfigDocumentSubject(request.Subject) {
			ordinaryPaths = append(ordinaryPaths, managed.ownership[index])
			continue
		}
		alias, err := native.wholeFileAddress(request.Subject, request.Destination)
		if err != nil {
			return ownershipobserve.Result{}, err
		}
		if !batch.Unlocated(alias) && !slices.Contains(nativePaths, alias) {
			nativePaths = append(nativePaths, alias)
		}
	}
	for _, state := range before.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(state.Subject()) {
			ordinaryPathStates = append(ordinaryPathStates, state)
		}
	}
	ordinary, err := ownershipobserve.Build(ownershipobserve.Input{
		ReportLocationFailures: inspect, UnavailableHome: unavailableHome,
		Paths: paths, Resolver: ownershipobserve.DestinationResolver(resolver),
		ManagedPaths: ordinaryPaths, Aggregates: ordinaryProjections,
		StatePaths: ordinaryPathStates, RecordedAggregates: ordinaryStates,
		Selection: selection, Registry: native.Registry,
	})
	if err != nil {
		return ownershipobserve.Result{}, err
	}
	if !ordinary.Owner.Equal(native.Owner) {
		return ownershipobserve.Result{}, fmt.Errorf("state authority changed during native assessment")
	}
	for _, address := range batch.UnlocatedAddresses() {
		ordinary.ControlFacts.Entries[address] = observe.RoleEntry{}
	}
	for _, alias := range nativePaths {
		if err := collectNativeOwnership(ctx, projection, alias, output.WholePathFootprint(), &ordinary); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	for _, address := range nativeProjections {
		if err := collectNativeOwnership(ctx, projection, address.Document(), address.Footprint(), &ordinary); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	// A conversion can replace the old key effects, never their evidence.
	for _, key := range retainedKeys {
		if _, checked := ordinary.ControlFacts.CheckFor(observe.DocumentUnit(key.Document(), key.Footprint())); checked {
			continue
		}
		lookup, err := projection.Setting(ctx, key.Document(), key.Footprint())
		if err != nil {
			return ownershipobserve.Result{}, err
		}
		if _, err := ownershipobserve.ObserveSetting(&ordinary.ControlFacts, lookup); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	requested := make(map[aggregate.DocumentAddress]bool)
	for _, alias := range managed.inventoryWhole {
		requested[alias] = true
	}
	for _, config := range facts.configurations {
		requested[config.request.Document] = true
	}
	for _, proposal := range aggregates.desired {
		requested[proposal.Contribution().Address().Document()] = true
	}
	markHistorical := func(alias aggregate.DocumentAddress, unit output.Footprint) {
		history := ordinary.ControlFacts.History(alias, unit)
		if requested[alias] || !history.RegistrationRequired {
			return
		}
		if document, _, known := native.Documents.Evidence().Document(alias); known && !document.Exists() {
			history.AbsentRecordOnly = true
			ordinary.ControlFacts.Record(alias, unit, history)
		}
	}
	for _, alias := range nativePaths {
		markHistorical(alias, output.WholePathFootprint())
	}
	for _, key := range retainedKeys {
		markHistorical(key.Document(), key.Footprint())
	}
	return ordinary, nil
}

// SelectedOwnership compares the units of a capture or replacement against
// the full registration history without adding other targets to the operation.
func (input NativeAssessmentInput) SelectedOwnership(ctx context.Context, paths daempaths.Paths, projection journalobservation.OwnershipProjection, units []observe.ControlUnit) (ownershipobserve.Result, error) {
	result := ownershipobserve.Result{Owner: input.Owner, OwnerReference: input.OwnerReference, ApprovalRegistry: ownershipobserve.ForApproval(input.Registry)}
	for _, unit := range units {
		if result.ControlFacts.CheckedPlacement(unit) != (ownership.Placement{}) {
			continue
		}
		if err := collectNativeOwnership(ctx, projection, unit.Document(), unit.Footprint(), &result); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	if err := result.ObserveRegistrations(ctx, paths, input.Documents.Evidence().BeforeState(), input.Budget); err != nil {
		return ownershipobserve.Result{}, err
	}
	return result, nil
}

func collectNativeOwnership(ctx context.Context, projection journalobservation.OwnershipProjection, alias aggregate.DocumentAddress, footprint output.Footprint, result *ownershipobserve.Result) error {
	lookup, err := projection.Setting(ctx, alias, footprint)
	if err != nil {
		return err
	}
	observed, err := ownershipobserve.ObserveSetting(&result.ControlFacts, lookup)
	if err != nil {
		return err
	}
	if alias.Scope() == target.ScopeGlobal {
		result.Observations = append(result.Observations, observed)
	}
	return nil
}

func retainedNativeDocument(native []nativeAssessmentSources, address aggregate.DocumentAddress) (aggregate.Document, *recovery.PermissionMode, bool) {
	if len(native) == 0 || native[0].input == nil || native[0].input.Documents == nil {
		return aggregate.Document{}, nil, false
	}
	return native[0].input.Documents.Evidence().Document(address)
}

func nativeDocumentUnavailable(input *NativeAssessmentInput, address aggregate.DocumentAddress) (*journalnamespace.UnavailableDocument, bool) {
	if input == nil || input.Documents == nil {
		return nil, false
	}
	return input.Documents.Evidence().UnavailableDocument(address)
}
