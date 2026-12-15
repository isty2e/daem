package lock

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/nativefragment"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	"github.com/isty2e/daem/internal/supply/source/directfile"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
)

type nativeDocumentObservationCandidate struct {
	policy           desired.UnmanagedSet
	resource         agentconfig.Config
	locked           lock.LockedSubjectContract
	placement        configuration.Placement
	limits           configdocument.Limits
	keys             map[topology.SubjectID]lock.LockedSubjectContract
	hasDiscovery     bool
	lockedExclusions desired.UnmanagedSet
}

// ResolveNativeDocumentSourceEpoch observes native and ordinary sources in one selected epoch.
// It grants no permission to execute the resulting observations.
func ResolveNativeDocumentSourceEpoch(ctx context.Context, paths daempaths.Paths, environment desired.Environment, locked lock.File, selection targetselection.Selection, limits configdocument.Limits) (SourceEpoch, error) {
	return resolveNativeDocumentSourceEpoch(ctx, sourceresolution.NewObservationBatch(paths, nil), environment, locked, selection, limits, SourceScope{})
}

func resolveNativeDocumentSourceEpoch(ctx context.Context, resolver acquisition.BatchResolver, environment desired.Environment, locked lock.File, selection targetselection.Selection, limits configdocument.Limits, scope SourceScope) (SourceEpoch, error) {
	if ctx == nil {
		return SourceEpoch{}, fmt.Errorf("native source observation context is required")
	}
	if err := ctx.Err(); err != nil {
		return SourceEpoch{}, err
	}
	if err := limits.Validate(); err != nil {
		return SourceEpoch{}, err
	}
	if err := environment.Validate(); err != nil {
		return SourceEpoch{}, err
	}
	if err := lock.Validate(locked); err != nil {
		return SourceEpoch{}, err
	}
	candidates, err := nativeDocumentLockObservationCandidates(ctx, environment, locked, limits)
	if err != nil {
		return SourceEpoch{}, err
	}
	return resolveSourceEpochCandidates(ctx, resolver, environment, locked, selection, candidates, scope)
}

func nativeDocumentLockObservationCandidates(ctx context.Context, environment desired.Environment, locked lock.File, limits configdocument.Limits) ([]nativeDocumentObservationCandidate, error) {
	keys := make(map[entity.ID]map[topology.SubjectID]lock.LockedSubjectContract)
	for _, contract := range locked.Locked.Subjects() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if contract.EntityID().Kind() != entity.KindAgentConfig {
			continue
		}
		if spec, realized := contract.Realization(); realized {
			if _, selected := spec.ManagedAggregateContribution(); selected {
				id := contract.EntityID()
				if keys[id] == nil {
					keys[id] = make(map[topology.SubjectID]lock.LockedSubjectContract)
				}
				keys[id][contract.SubjectID()] = contract
			}
		}
	}
	resources := environment.ManagedAgentConfigs()
	candidates := make([]nativeDocumentObservationCandidate, 0, len(resources))
	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		contract, present := locked.Locked.ExactSupplySubject(resource.ID())
		if !present {
			continue
		}
		_, placed := contract.AgentConfigPlacement()
		if !placed {
			return nil, fmt.Errorf("native source has no locked placement")
		}
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
			Target: resource.Target(), Scope: resource.Scope(), Path: resource.Path(), Ownership: resource.Ownership(), Syntax: resource.Syntax(),
		})
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, nativeDocumentObservationCandidate{
			policy: environment.Unmanaged(), resource: resource, locked: contract,
			placement: placement, limits: limits, keys: keys[resource.ID()],
			hasDiscovery:     locked.Locked.DiscoveryDigest() != "",
			lockedExclusions: locked.Locked.ExcludedKeys(),
		})
	}
	return candidates, nil
}

func (epoch SourceEpoch) nativeDocumentLockObservations(ctx context.Context) ([]observe.ExactSupplyObservation, error) {
	observations := make([]observe.ExactSupplyObservation, 0, len(epoch.nativeDocuments))
	for _, candidate := range epoch.nativeDocuments {
		if epoch.scope.reconciling && candidate.placement.UsesKeyOwnership() {
			// These projections are qualified separately by NativeSource.
			continue
		}
		matched, err := candidate.matches(ctx, epoch, SourceScope{})
		if err != nil {
			return nil, err
		}
		observation, err := observe.NewExactSupplyObservation(candidate.locked.SubjectID(), !matched)
		if err != nil {
			return nil, err
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

func (candidate nativeDocumentObservationCandidate) emptySelection(scope SourceScope) bool {
	return scope.reconciling && candidate.hasDiscovery && candidate.placement.UsesKeyOwnership() && len(candidate.keys) == 0
}

func (candidate nativeDocumentObservationCandidate) matchesDeclaration() bool {
	identity, supplied := candidate.locked.ExactSupply()
	placement, placed := candidate.locked.AgentConfigPlacement()
	if !supplied || !placed || placement != candidate.placement ||
		source.ValidateResolutionCorrelation(candidate.resource.Source(), identity.SourceID(), identity.ResolvedRef()) != nil {
		return false
	}
	return !candidate.hasDiscovery || !placement.UsesKeyOwnership() ||
		candidate.lockedExclusions.ForConfig(candidate.resource).Equal(candidate.policy.ForConfig(candidate.resource))
}

func (candidate nativeDocumentObservationCandidate) matches(ctx context.Context, epoch SourceEpoch, scope SourceScope) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("native source observation context is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !candidate.matchesDeclaration() {
		return false, nil
	}
	if candidate.emptySelection(scope) {
		return true, nil
	}

	resolution, err := epoch.sourceResolution(candidate.resource.ID(), candidate.resource.Source())
	if err != nil {
		return false, fmt.Errorf("native document %q source: %w", candidate.resource.ID(), err)
	}
	identity := resolution.Identity()
	if identity.Kind() != artifact.ArtifactKindFile {
		return false, fmt.Errorf("native document %q: expected a file source", candidate.resource.ID())
	}
	lockedIdentity, _ := candidate.locked.ExactSupply()
	if candidate.placement.UsesKeyOwnership() {
		// Only a validated working set can distinguish an independent
		// addition from an omitted lock row.
		selective := (scope.reconciling || scope.keys != nil) && candidate.hasDiscovery &&
			candidate.resource.Source().IsWorkingAt(lockedIdentity.ResolvedRef())
		items, current, err := candidate.readKeys(ctx, resolution, selective)
		if err != nil {
			return false, fmt.Errorf("native keys %q verify source: %w", candidate.resource.ID(), err)
		}
		if !current {
			return false, nil
		}
		return candidate.matchesKeyProjections(ctx, items, scope, selective)
	}
	if lockedIdentity.Changes(identity) != (artifact.ExactIdentityChanges{}) {
		return false, nil
	}
	if err := resolution.View().Verify(ctx, identity); err != nil {
		return false, fmt.Errorf("native document %q verify source: %w", candidate.resource.ID(), err)
	}
	return true, nil
}

func (candidate nativeDocumentObservationCandidate) readKeys(ctx context.Context, resolution acquisition.Resolution, selective bool) ([]aggregate.SubjectContribution, bool, error) {
	locked, _ := candidate.locked.ExactSupply()
	changes := locked.Changes(resolution.Identity())
	if selective {
		changes.ContentHash = false
	}
	if changes != (artifact.ExactIdentityChanges{}) {
		return nil, false, nil
	}
	content, err := directfile.ReadExact(ctx, resolution.View(), resolution.Identity())
	if err != nil {
		return nil, false, err
	}
	items, err := nativefragment.ManagedAgentConfigKeyContributions(ctx, candidate.resource, content.Bytes(), candidate.limits, candidate.policy)
	return items, err == nil, err
}

func (candidate nativeDocumentObservationCandidate) matchesKeyProjections(ctx context.Context, items []aggregate.SubjectContribution, scope SourceScope, selective bool) (bool, error) {
	if !selective && len(items) != len(candidate.keys) {
		return false, nil
	}
	// Keep the unmatched paths so inspection can distinguish a stale key
	// from a sibling that cannot be written while its document is blocked.
	unmatched := make(map[topology.SubjectID]struct{})
	if selective {
		for subject := range candidate.keys {
			if scope.includesKey(subject) {
				unmatched[subject] = struct{}{}
			}
		}
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		actual, locked := candidate.keys[item.SubjectID()]
		if selective && (!locked || !scope.includesKey(item.SubjectID())) {
			continue
		}
		expected, err := lock.NewAgentConfigKeySubjectContract(candidate.resource.ID(), item.SubjectID(), item.Contribution(), candidate.placement)
		if err != nil {
			return false, err
		}
		if locked && actual.Equal(expected) {
			delete(unmatched, item.SubjectID())
		} else if !selective {
			return false, nil
		}
	}
	if len(unmatched) != 0 {
		return false, NativeSourceStaleError{DeclarationID: candidate.resource.ID(), staleKeys: unmatched}
	}
	return true, ctx.Err()
}
