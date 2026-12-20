package nativeconfig

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"

	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	journal "github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	nativehostpath "github.com/isty2e/daem/internal/output/hostpath/native"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type documentReadPurpose uint8

const (
	requiredRead documentReadPurpose = iota
	inspectOutputs
	assessApply
)

func (purpose documentReadPurpose) allowsLocalFailure(address aggregate.DocumentAddress) bool {
	return purpose == inspectOutputs || purpose == assessApply && configuration.LocalApplyReadFailure(address)
}

type DocumentObservationInput struct {
	Paths            daempaths.Paths
	Environment      desired.Environment
	Lockfile         lock.File
	Selection        targetselection.Selection
	PersistenceEpoch *readiness.PersistenceEpoch
}

// ObserveDocuments retains only native document evidence, without resolving
// unrelated sources, reconciliation or mutation authority.
func ObserveDocuments(ctx context.Context, input DocumentObservationInput) (*DocumentObservation, error) {
	if ctx == nil {
		return nil, fmt.Errorf("native document observation context is required")
	}
	operation := &DocumentObservation{}
	_, err := observeRetainedDocumentInputs(ctx, readiness.Input{Paths: input.Paths, Environment: input.Environment, Lockfile: input.Lockfile, Selection: input.Selection, PersistenceEpoch: input.PersistenceEpoch}, requiredRead, operation)
	if err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

// ObserveInventoryDocuments uses the selected uses only, even when the lock
// still names documents or aliases that are no longer requested.
func ObserveInventoryDocuments(ctx context.Context, paths daempaths.Paths, epoch *readiness.PersistenceEpoch, selected readiness.InventoryDocuments) (*DocumentObservation, error) {
	if ctx == nil || epoch == nil {
		return nil, fmt.Errorf("inventory requires context and persistence")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	operation := &DocumentObservation{}
	if len(selected.Native) == 0 {
		return operation, nil
	}
	aliases, err := relatedDocumentAliases(selected.Native, selected.Ordinary, false)
	if err != nil {
		return nil, err
	}
	if _, err := observeDocumentAddresses(ctx, paths, epoch, slices.Clone(selected.Native), aliases, false, inspectOutputs, operation); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

// ObserveSelectedDocuments retains explicit native addresses using the same
// roots and complete persistence epoch as ordinary observation, without reading
// unrelated declared documents. It grants no ownership or mutation authority.
func ObserveSelectedDocuments(ctx context.Context, paths daempaths.Paths, epoch *readiness.PersistenceEpoch, addresses []aggregate.DocumentAddress) (*DocumentObservation, error) {
	if ctx == nil || epoch == nil || len(addresses) == 0 {
		return nil, fmt.Errorf("selected native observation requires context, persistence and addresses")
	}
	operation := &DocumentObservation{}
	if _, err := observeDocumentAddresses(ctx, paths, epoch, slices.Clone(addresses), nil, false, requiredRead, operation); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

func observeRetainedDocumentInputs(ctx context.Context, input readiness.Input, purpose documentReadPurpose, operation *DocumentObservation) (result *readiness.NativeAssessmentInput, resultErr error) {
	if input.PersistenceEpoch == nil {
		return nil, fmt.Errorf("native observation requires its selected persistence epoch")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}

	aliases := make(map[aggregate.DocumentAddress]struct{})
	add := func(address aggregate.DocumentAddress) {
		if input.Selection.Includes(address.Target()) {
			aliases[address] = struct{}{}
		}
	}
	for _, config := range input.Environment.ManagedAgentConfigs() {
		if !input.Selection.Includes(config.Target()) {
			continue
		}
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
			Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax(),
		})
		if err != nil {
			return nil, err
		}
		address, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
		if err != nil {
			return nil, err
		}
		add(address)
	}
	for _, contract := range input.Lockfile.Locked.Subjects() {
		if input.NativeReplacement != nil && contract.EntityID() != input.NativeReplacement.Declaration() {
			continue
		}
		if placement, native := contract.AgentConfigPlacement(); native && input.Selection.Includes(placement.Target()) {
			address, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
			if err != nil {
				return nil, err
			}
			add(address)
		}
	}
	for _, state := range before.ManagedPaths() {
		if input.NativeReplacement != nil {
			id, present := topologyprojection.EntityID(state.Subject())
			if !present || id != input.NativeReplacement.Declaration() {
				continue
			}
		}
		if aggregate.IsAgentConfigDocumentSubject(state.Subject()) && slices.ContainsFunc(state.ConsumerTargets(), input.Selection.Includes) {
			if len(state.ConsumerTargets()) != 1 {
				return nil, fmt.Errorf("native whole history requires one canonical consumer")
			}
			address, err := aggregate.NewDocumentAddress(state.ConsumerTargets()[0], state.Scope(), state.Destination())
			if err != nil {
				return nil, err
			}
			add(address)
		}
	}
	if input.NativeReplacement == nil {
		for _, state := range before.ManagedAggregates() {
			if _, native := aggregate.AgentConfigSyntaxForCodec(state.Contribution().CodecContractID()); native {
				add(state.Contribution().Contract().Address().Document())
			}
		}
	}
	if len(aliases) == 0 && !input.Lockfile.ContainsAgentConfig() && !before.ContainsAgentConfig() {
		return nil, nil
	}
	addresses := make([]aggregate.DocumentAddress, 0, len(aliases))
	for alias := range aliases {
		addresses = append(addresses, alias)
	}
	candidates, err := ordinaryDocumentAliasCandidates(input, before, addresses)
	if err != nil {
		return nil, err
	}
	return observeDocumentAddresses(ctx, input.Paths, input.PersistenceEpoch, addresses, candidates, input.NativeReplacement != nil, purpose, operation)
}

func observeDocumentAddresses(ctx context.Context, paths daempaths.Paths, epoch *readiness.PersistenceEpoch, addresses, candidates []aggregate.DocumentAddress, replacement bool, purpose documentReadPurpose, operation *DocumentObservation) (result *readiness.NativeAssessmentInput, resultErr error) {
	locations, err := nativehostpath.CaptureLocationsForPaths(paths)
	if err != nil {
		return nil, err
	}
	protection, err := SelectProtectionRoots(locations)
	if err != nil {
		return nil, err
	}
	before, err := epoch.Snapshot()
	if err != nil {
		return nil, err
	}
	budget, err := epoch.PhysicalBudget()
	if err != nil {
		return nil, err
	}
	var roots journalnamespace.Roots
	var retained []io.Closer
	defer func() {
		if resultErr == nil && operation != nil {
			operation.roots = retained
			return
		}
		for _, root := range retained {
			resultErr = errors.Join(resultErr, root.Close())
		}
		if resultErr != nil {
			result = nil
		}
	}()
	slices.SortFunc(addresses, func(left, right aggregate.DocumentAddress) int {
		return strings.Compare(string(left.Target())+"\x00"+string(left.Scope())+"\x00"+left.AggregateRoot().String(), string(right.Target())+"\x00"+string(right.Scope())+"\x00"+right.AggregateRoot().String())
	})
	manifestRoot, err := rootedpath.CaptureCanonicalRootBounded(paths.ManifestRoot, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return nil, err
	}
	retained = append(retained, manifestRoot)
	manifestReference, err := configuration.ProjectRootReference()
	if err != nil {
		return nil, err
	}
	roots, err = roots.With(manifestReference, journalnamespace.RootSelection{SelectedPath: paths.ManifestRoot, Root: manifestRoot})
	if err != nil {
		return nil, err
	}
	missingRoots := make(map[output.RootReference]bool)
	var unlocated []aggregate.DocumentAddress
	for _, alias := range addresses {
		binding, err := configuration.RootBindingForAlias(configuration.AliasInput{Target: alias.Target(), Scope: alias.Scope(), Destination: alias.AggregateRoot()})
		if err != nil {
			return nil, err
		}
		reference := binding.RootReference()
		if missingRoots[reference] {
			unlocated = append(unlocated, alias)
			continue
		}
		if _, supplied := roots.Selection(reference); supplied {
			continue
		}
		point, err := configuration.NativeRootIsPoint(reference)
		if err != nil {
			return nil, err
		}
		var selection journalnamespace.RootSelection
		if point {
			candidates, candidateErr := locations.PointCandidates(reference)
			if candidateErr != nil {
				return nil, candidateErr
			}
			selection, err = journalnamespace.CaptureEndpointRoot(ctx, candidates, budget)
		} else {
			location, locationErr := locations.Resolve(reference)
			if locationErr != nil {
				if purpose == inspectOutputs && location.Source() != "" {
					missingRoots[reference] = true
					unlocated = append(unlocated, alias)
					continue
				}
				return nil, locationErr
			}
			selection, err = journalnamespace.CaptureRootSelector(ctx, location.Path(), budget)
		}
		if err != nil {
			if purpose == inspectOutputs && ctx.Err() == nil && journalnamespace.AddressUnavailable(err) {
				missingRoots[reference] = true
				unlocated = append(unlocated, alias)
				continue
			}
			return nil, fmt.Errorf("observe selected native root %q without creating it: %w", reference.Identity(), err)
		}
		retained = append(retained, selection)
		roots, err = roots.With(reference, selection)
		if err != nil {
			return nil, err
		}
	}
	stateAuthority, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(paths.StatefilePath, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return nil, err
	}
	owner, err := stateauthority.New(stateAuthority.Exact(), paths.ManifestPath)
	if err != nil {
		return nil, err
	}
	resolver := physicalhostpath.NewResolver(paths)
	observeCandidates := journalnamespace.ObserveOrdinaryDocumentAliases
	if replacement {
		observeCandidates = journalnamespace.ObserveReplacementAliasCandidates
	}
	ordinaryAliases, err := observeCandidates(ctx, candidates, resolver.Resolve, budget)
	if err != nil {
		return nil, err
	}
	reader, err := ownershipstore.NewRecoveryReader(paths.OwnershipRegistryPath)
	if err != nil {
		return nil, err
	}
	local := make(map[aggregate.DocumentAddress]bool)
	for _, address := range addresses {
		local[address] = purpose.allowsLocalFailure(address)
	}
	for address := range ordinaryAliases {
		local[address] = purpose.allowsLocalFailure(address)
	}
	registry := &observedRegistry{RegistryReader: reader, epoch: epoch}
	documents, err := journal.ObserveNativeDocuments(ctx, journalobservation.Input{
		Owner: owner, Before: before, Aliases: addresses, OrdinaryAliases: ordinaryAliases, Roots: roots,
		Protection: protection,
		Filesystem: storagecommit.Adapter{}, Registry: registry, Limits: DocumentLimits(), Budget: budget,
		ReportReadFailures:      local,
		ReportPlacementFailures: purpose == inspectOutputs,
		UnresolvedRoots:         unlocated,
	})
	if err != nil {
		return nil, err
	}
	native := &readiness.NativeAssessmentInput{
		Documents: &documents, Registry: registry.actual, Owner: owner, Budget: budget,
		OwnerReference: stateAuthority.Reference(),
	}
	if err := checkInstalledClaudeHookProfile(paths.ClaudeHookSettings, before, addresses, native); err != nil {
		return nil, readiness.NativeAssessmentError(err)
	}
	if operation != nil {
		operation.native = native
	}
	return native, nil
}

// SelectProtectionRoots supplies read-only selectors independently of the
// documents and writer roots selected by this operation.
func SelectProtectionRoots(locations nativehostpath.Locations) (journalnamespace.ReservationSelectors, error) {
	policies, err := configuration.NativeExclusionPolicies()
	if err != nil {
		return journalnamespace.ReservationSelectors{}, err
	}
	contracts, err := configuration.NativeRootContracts()
	if err != nil {
		return journalnamespace.ReservationSelectors{}, err
	}
	references := make(map[output.RootReference]struct{})
	for _, policy := range policies {
		facets, err := policy.Facets()
		if err != nil {
			return journalnamespace.ReservationSelectors{}, err
		}
		for _, contract := range contracts {
			if contract.Host() == policy.Target() {
				references[contract.Reference()] = struct{}{}
			}
		}
		for _, facet := range facets {
			if facet.RequiresObservation() {
				references[facet.Reference()] = struct{}{}
			}
		}
	}
	ordered := slices.Collect(maps.Keys(references))
	slices.SortFunc(ordered, output.RootReference.Compare)
	var selected []journalnamespace.ReservationSelector
	for _, reference := range ordered {
		location, err := locations.ResolveProtection(reference)
		if err != nil {
			unavailable, selectionErr := journalnamespace.UnavailableReservationSelector(reference, location.Source(), err)
			if selectionErr != nil {
				return journalnamespace.ReservationSelectors{}, selectionErr
			}
			selected = append(selected, unavailable)
			continue
		}
		if location.Absent() {
			absent, err := journalnamespace.AbsentReservationSelector(reference, location.Source())
			if err != nil {
				return journalnamespace.ReservationSelectors{}, err
			}
			selected = append(selected, absent)
			continue
		}
		selector, err := journalnamespace.NewReservationSelector(reference, location.Path())
		if err != nil {
			return journalnamespace.ReservationSelectors{}, err
		}
		selected = append(selected, selector.DescribedBy(location.Source()))
	}
	return journalnamespace.NewReservationSelectors(selected)
}

type observedRegistry struct {
	ownershipmutation.RegistryReader
	epoch  *readiness.PersistenceEpoch
	actual ownership.Registry
}

func (reader *observedRegistry) LoadForClaimRemovals(ctx context.Context, claims []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	return reader.capture(reader.RegistryReader.LoadForClaimRemovals(ctx, claims, depth, budget))
}

func (reader *observedRegistry) LoadForDocuments(ctx context.Context, owner stateauthority.Authority, missing []pathauthority.Provisional, removals []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	qualified, ok := reader.RegistryReader.(ownershipmutation.DocumentRegistryReader)
	if !ok {
		return ownership.Registry{}, fmt.Errorf("selected Registry reader cannot qualify missing native history")
	}
	return reader.capture(qualified.LoadForDocuments(ctx, owner, missing, removals, depth, budget))
}

func (reader *observedRegistry) capture(registry ownership.Registry, err error) (ownership.Registry, error) {
	if err != nil {
		return ownership.Registry{}, err
	}
	reader.actual, err = reader.epoch.RemainingOwnership(registry)
	return reader.actual, err
}
