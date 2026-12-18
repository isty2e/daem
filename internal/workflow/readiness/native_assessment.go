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
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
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
	input       *NativeAssessmentInput
	sources     []lockobserve.NativeSourceObservation
	removals    *keyRemovalChecks
	preparation *NativeSourcePreparation
	inspection  nativeSourceInspection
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
	return input.Documents.Evidence().ValidatePlanningContext(ctx, input.Owner, input.Registry, input.Budget)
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
	for _, namespace := range input.Documents.Evidence().Namespaces() {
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
	facts := nativeAssessmentSources{input: input.Native, sources: sources, inspection: inspection}
	if epoch.ChecksKeyRemovals() && before.ContainsAgentConfig() {
		facts.removals = &keyRemovalChecks{epoch: epoch, host: input.Native, observed: make(keyMemberships)}
	}
	if input.Native != nil && input.Native.Documents != nil {
		if err := requireNativeSourcePermissions(facts.sources, input.Native.Documents, before); err != nil {
			return nativeAssessmentSources{}, err
		}
	}
	if input.Native != nil && input.Native.Documents != nil {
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
	}
	return facts, nil
}

// ErrSelectedOwnershipTransition rejects an ownership change outside the authority of a named apply request.
var ErrSelectedOwnershipTransition = errors.New("--only cannot change document ownership mode; preview a full apply")

func rejectSelectedOwnershipTransitions(projections reconcile.SelectedProjections, prepared NativeSourcePreparation) error {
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

func nativeOwnershipObservations(ctx context.Context, paths daempaths.Paths, resolver liveDestinationResolver, managed managedPathPlanningInputs, aggregates managedAggregatePlanningInputs, before durable.Snapshot, selection targetselection.Selection, native *NativeAssessmentInput) (ownershipobserve.Result, error) {
	if err := requireNativeAggregatePermissions(aggregates.desired, native.Documents); err != nil {
		return ownershipobserve.Result{}, err
	}
	projection, err := native.Documents.Evidence().Ownership(ctx)
	if err != nil {
		return ownershipobserve.Result{}, err
	}
	var ordinaryProjections []aggregate.ProjectionAddress
	var nativeProjections []aggregate.ProjectionAddress
	for _, address := range aggregates.ownershipProjections() {
		if !selection.Includes(address.Document().Target()) {
			continue
		}
		if _, unavailable := nativeDocumentUnavailable(native, address.Document()); unavailable {
			continue
		}
		if _, _, retained := native.Documents.Evidence().Document(address.Document()); retained {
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
		if native.wholeFileUnavailable(request.Subject, request.Destination) {
			continue
		}
		selected, err := native.wholeFileAlias(request.Subject, request.Destination)
		if err != nil {
			return ownershipobserve.Result{}, err
		}
		alias := selected.Address()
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
	return ordinary, nil
}

func collectNativeOwnership(ctx context.Context, projection journalobservation.OwnershipProjection, alias aggregate.DocumentAddress, footprint output.Footprint, result *ownershipobserve.Result) error {
	if alias.Scope() == target.ScopeProject {
		return projection.Project(ctx, alias, footprint, &result.ProjectClaims)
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

func nativeSourceDocumentUnavailable(documents *journalpublication.NativeDocumentObservationBatch, source lock.LockedSubjectContract) bool {
	placement, present := source.AgentConfigPlacement()
	if !present {
		return false
	}
	address, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return false
	}
	_, unavailable := documents.Evidence().UnavailableDocument(address)
	return unavailable
}
