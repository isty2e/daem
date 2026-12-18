package readiness

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"

	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"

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
	ownership   journalobservation.OwnershipProjection
	input       *NativeAssessmentInput
	sources     []lockobserve.NativeSourceObservation
	removals    *keyRemovalChecks
	preparation *NativeSourcePreparation
	inspection  nativeSourceInspection
	jointPlan   bool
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

func prepareNativeAssessmentSources(ctx context.Context, input Input, before durable.Snapshot, epoch lockobserve.SourceEpoch, inspection nativeSourceInspection) (nativeAssessmentSources, error) {
	sources, err := epoch.NativeSources(ctx, inspection.verifiable(input.Environment.ManagedAgentConfigs()), input.Selection)
	if err != nil {
		return nativeAssessmentSources{}, err
	}
	if len(sources) != 0 && (input.Native == nil || input.Native.Documents == nil) {
		return nativeAssessmentSources{}, fmt.Errorf("native source requires its selected document observation")
	}
	facts := nativeAssessmentSources{input: input.Native, sources: sources, inspection: inspection, jointPlan: !input.SelectedProjections.Restricted()}
	if epoch.ChecksKeyRemovals() && before.ContainsAgentConfig() {
		facts.removals = &keyRemovalChecks{epoch: epoch, host: input.Native, observed: make(keyMemberships)}
	}
	if input.Native != nil && input.Native.Documents != nil {
		if err := requireNativeSourcePermissions(facts.sources, input.Native.Documents, before); err != nil {
			return nativeAssessmentSources{}, err
		}
		if err := input.Native.validatePersistenceEpoch(ctx, input.PersistenceEpoch, before); err != nil {
			return nativeAssessmentSources{}, err
		}
	}

	requireDocument := func(address aggregate.DocumentAddress) error {
		if _, unavailable := nativeDocumentUnavailable(facts.input, address); unavailable {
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

	for _, source := range facts.sources {
		if len(source.Projections()) == 0 {
			continue
		}
		placement, _ := source.SourceContract().AgentConfigPlacement()
		address, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
		if err != nil {
			return nativeAssessmentSources{}, err
		}
		if err := requireDocument(address); err != nil {
			return nativeAssessmentSources{}, err
		}
	}
	if input.Native != nil && input.Native.Documents != nil {
		prepared, err := PrepareNativeSources(ctx, NativeSourcePreparationInput{
			Environment: input.Environment, Selection: input.Selection, SourceEpoch: epoch,
			inspection:          inspection,
			SelectedProjections: input.SelectedProjections,
			Documents:           *input.Native.Documents,
			Codecs:              input.Codecs, ManageUnmanagedMatches: input.ManageUnmanagedMatches,
		})
		if err != nil {
			return nativeAssessmentSources{}, err
		}
		facts.preparation = &prepared
		facts.ownership = prepared.ownership
	}
	return facts, nil
}

// ErrSelectedOwnershipTransition rejects an ownership change outside the authority of a named apply request.
var ErrSelectedOwnershipTransition = errors.New("--only cannot change document ownership mode; preview a full apply")

func rejectSelectedOwnershipTransitions(projections reconcile.SelectedProjections, prepared NativeSourcePreparation) error {
	if slices.ContainsFunc(prepared.held, projections.Includes) {
		return ErrSelectedOwnershipTransition
	}
	for _, transition := range prepared.Narrowings() {
		if projections.Includes(transition.Baseline().Subject()) {
			return ErrSelectedOwnershipTransition
		}
		for _, item := range transition.DesiredContributions() {
			if projections.Includes(item.SubjectID()) {
				return ErrSelectedOwnershipTransition
			}
		}
	}
	for _, transition := range prepared.WholeAdoptions() {
		if projections.Includes(transition.Decision().Subject()) {
			return ErrSelectedOwnershipTransition
		}
		if slices.ContainsFunc(transition.RetiredSubjects(), projections.Includes) {
			return ErrSelectedOwnershipTransition
		}
	}
	return nil
}

func nativeOwnershipObservations(ctx context.Context, paths daempaths.Paths, resolver liveDestinationResolver, managed managedPathPlanningInputs, aggregates managedAggregatePlanningInputs, before durable.Snapshot, selection targetselection.Selection, facts nativeAssessmentSources) (ownershipobserve.Result, error) {
	native, projection := facts.input, facts.ownership
	var ordinaryProjections []aggregate.ProjectionAddress
	var nativeProjections []aggregate.ProjectionAddress
	for _, address := range aggregates.ownershipProjections() {
		if !selection.Includes(address.Document().Target()) {
			continue
		}
		_, unavailable := nativeDocumentUnavailable(native, address.Document())
		if _, _, retained := native.Documents.Evidence().Document(address.Document()); retained || unavailable {
			nativeProjections = append(nativeProjections, address)
		} else {
			ordinaryProjections = append(ordinaryProjections, address)
		}
	}
	var ordinaryStates []durable.ManagedAggregateState
	for _, state := range before.ManagedAggregates() {
		address := state.Contribution().Contract().Address().Document()
		if _, unavailable := nativeDocumentUnavailable(native, address); unavailable {
			continue
		}
		if _, _, retained := native.Documents.Evidence().Document(address); !retained {
			ordinaryStates = append(ordinaryStates, state)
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
		if !slices.Contains(nativePaths, alias) {
			nativePaths = append(nativePaths, alias)
		}
	}
	for _, state := range before.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(state.Subject()) {
			ordinaryPathStates = append(ordinaryPathStates, state)
		}
	}
	ordinary, err := ownershipobserve.Build(ownershipobserve.Input{
		Paths: paths, Resolver: ownershipobserve.DestinationResolver(resolver),
		ManagedPaths: ordinaryPaths, Aggregates: ordinaryProjections,
		StatePaths: ordinaryPathStates, StateAggregates: ordinaryStates,
		Selection: selection, Registry: native.Registry,
	})
	if err != nil {
		return ownershipobserve.Result{}, err
	}
	if !ordinary.Owner.Equal(native.Owner) {
		return ownershipobserve.Result{}, fmt.Errorf("state authority changed during native assessment")
	}
	if facts.preparation != nil {
		for _, subject := range facts.preparation.held {
			ordinary.SettingClaims.HoldConversion(subject)
		}
	}
	departures := make(journalobservation.ProjectDepartures)
	requested := make(map[topology.SubjectID]output.Destination)
	if facts.jointPlan {
		for _, source := range facts.sources {
			placement, _ := source.SourceContract().AgentConfigPlacement()
			for _, contract := range source.Projections() {
				requested[contract.SubjectID()] = placement.Destination()
			}
		}
	}
	for _, state := range before.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(state.Subject()) {
			continue
		}
		for _, consumer := range state.ConsumerTargets() {
			address, err := aggregate.NewDocumentAddress(consumer, state.Scope(), state.Destination())
			if err != nil {
				return ownershipobserve.Result{}, err
			}
			ordinary.SettingClaims.NoteConfiguration(address, output.WholePathFootprint(), state.Subject())
			if facts.jointPlan && state.Scope() == target.ScopeProject && selection.Includes(consumer) && requested[state.Subject()] != state.Destination() {
				departures.Add(address, output.WholePathFootprint())
			}
		}
	}
	for _, state := range before.ManagedAggregates() {
		if id, _, key := topologyprojection.AgentConfigKeyIdentity(state.Subject()); key {
			address := state.Contribution().Address()
			declaration, err := aggregate.AgentConfigDocumentSubject(id, address.Document().Target(), address.Document().Scope())
			if err != nil {
				return ownershipobserve.Result{}, err
			}
			ordinary.SettingClaims.NoteConfiguration(address.Document(), address.Footprint(), declaration)
			if facts.jointPlan && address.Document().Scope() == target.ScopeProject && selection.Includes(address.Document().Target()) && requested[state.Subject()] != address.Document().AggregateRoot() {
				departures.Add(address.Document(), address.Footprint())
			}
		}
	}
	for _, alias := range nativePaths {
		if err := projection.Setting(ctx, alias, output.WholePathFootprint(), departures, &ordinary.SettingClaims); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	for _, address := range nativeProjections {
		if err := projection.Setting(ctx, address.Document(), address.Footprint(), departures, &ordinary.SettingClaims); err != nil {
			return ownershipobserve.Result{}, err
		}
	}

	// Inventory and unverified sources retain the previous and requested
	// shapes together. Executable conversions consume the prior shape instead.
	for _, request := range managed.requests {
		id, config := topologyprojection.EntityID(request.Subject)
		if !config || !aggregate.IsAgentConfigDocumentSubject(request.Subject) ||
			facts.preparation != nil && !facts.inspection.blocked[id] && !ordinary.SettingClaims.ConversionHeld(request.Subject) {
			continue
		}
		alias, err := native.wholeFileAddress(request.Subject, request.Destination)
		if err != nil {
			return ownershipobserve.Result{}, err
		}
		ordinary.SettingClaims.CompareRequest(alias, output.WholePathFootprint(), request.Subject, request.Subject)
	}
	for _, item := range aggregates.desired {
		subject := item.SubjectID()
		id, _, key := topologyprojection.AgentConfigKeyIdentity(subject)
		if !key || facts.preparation != nil && !facts.inspection.blocked[id] && !ordinary.SettingClaims.ConversionHeld(subject) {
			continue
		}
		address := item.Contribution().Address()
		declaration, err := aggregate.AgentConfigDocumentSubject(id, address.Document().Target(), address.Document().Scope())
		if err != nil {
			return ownershipobserve.Result{}, err
		}
		ordinary.SettingClaims.CompareRequest(address.Document(), address.Footprint(), subject, declaration)
	}

	for _, alias := range nativePaths {
		if err := collectNativeGlobal(ctx, projection, alias, output.WholePathFootprint(), &ordinary); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	for _, address := range nativeProjections {
		if err := collectNativeGlobal(ctx, projection, address.Document(), address.Footprint(), &ordinary); err != nil {
			return ownershipobserve.Result{}, err
		}
	}
	return ordinary, nil
}

func collectNativeOwnership(ctx context.Context, projection journalobservation.OwnershipProjection, alias aggregate.DocumentAddress, footprint output.Footprint, result *ownershipobserve.Result) error {
	if err := projection.Setting(ctx, alias, footprint, nil, &result.SettingClaims); err != nil {
		return err
	}
	return collectNativeGlobal(ctx, projection, alias, footprint, result)
}

func collectNativeGlobal(ctx context.Context, projection journalobservation.OwnershipProjection, alias aggregate.DocumentAddress, footprint output.Footprint, result *ownershipobserve.Result) error {
	if alias.Scope() == target.ScopeProject || !result.SettingClaims.CoveredRequest(alias, footprint).IsZero() {
		return nil
	}
	observed, err := projection.Global(ctx, alias, footprint)
	if err != nil {
		return err
	}
	result.Observations = append(result.Observations, observed)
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
