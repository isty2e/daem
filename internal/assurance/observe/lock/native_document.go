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
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/nativefragment"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	"github.com/isty2e/daem/internal/supply/source/directfile"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
)

type nativeDocumentObservationCandidate struct {
	policy       desired.UnmanagedSet
	resource     agentconfig.Config
	locked       lock.LockedSubjectContract
	placement    configuration.Placement
	limits       configdocument.Limits
	keys         map[topology.SubjectID]lock.LockedSubjectContract
	hasDiscovery bool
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
	candidates, err := nativeDocumentLockObservationCandidates(ctx, environment, locked, selection, limits)
	if err != nil {
		return SourceEpoch{}, err
	}
	return resolveSourceEpochCandidates(ctx, resolver, environment, locked, selection, candidates, scope)
}

func nativeDocumentLockObservationCandidates(ctx context.Context, environment desired.Environment, locked lock.File, selection targetselection.Selection, limits configdocument.Limits) ([]nativeDocumentObservationCandidate, error) {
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
	resources := environment.AgentConfigs()
	candidates := make([]nativeDocumentObservationCandidate, 0, len(resources))
	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		contract, present := locked.Locked.ExactSupplySubject(resource.ID())
		if !present {
			continue
		}
		lockedPlacement, placed := contract.AgentConfigPlacement()
		if !placed {
			return nil, fmt.Errorf("native source has no locked placement")
		}
		if !selection.Includes(lockedPlacement.Target()) {
			continue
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
			hasDiscovery: locked.Locked.DiscoveryDigest() != "",
		})
	}
	return candidates, nil
}

func (epoch SourceEpoch) nativeDocumentLockObservations(ctx context.Context) ([]observe.ExactSupplyObservation, error) {
	observations := make([]observe.ExactSupplyObservation, 0, len(epoch.nativeDocuments))
	for _, candidate := range epoch.nativeDocuments {
		matched, err := candidate.matches(ctx, epoch, nil)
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

func (candidate nativeDocumentObservationCandidate) matches(ctx context.Context, epoch SourceEpoch, key *topology.SubjectID) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("native source observation context is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	resolution, err := epoch.sourceResolution(candidate.resource.ID(), candidate.resource.Source())
	if err != nil {
		return false, fmt.Errorf("native document %q source: %w", candidate.resource.ID(), err)
	}
	identity := resolution.Identity()
	if identity.Kind() != artifact.ArtifactKindFile {
		return false, fmt.Errorf("native document %q: expected a file source", candidate.resource.ID())
	}
	lockedIdentity, hasIdentity := candidate.locked.ExactSupply()
	lockedPlacement, hasPlacement := candidate.locked.AgentConfigPlacement()
	if !hasIdentity || !hasPlacement || lockedPlacement != candidate.placement {
		return false, nil
	}
	changes := lockedIdentity.Changes(identity)
	// Only a validated discovery set can distinguish a new sibling from
	// an omitted lock row. Legacy and immutable inputs keep exact checks.
	if key != nil && candidate.hasDiscovery && candidate.placement.UsesKeyOwnership() && candidate.resource.Source().IsWorkingAt(lockedIdentity.ResolvedRef()) {
		changes.ContentHash = false
	} else {
		key = nil
	}
	if changes != (artifact.ExactIdentityChanges{}) {
		return false, nil
	}
	if candidate.placement.UsesKeyOwnership() {
		matched, err := candidate.matchesKeyProjections(ctx, resolution, key)
		if err != nil {
			return false, fmt.Errorf("native keys %q verify source: %w", candidate.resource.ID(), err)
		}
		return matched, nil
	}
	if err := resolution.View().Verify(ctx, identity); err != nil {
		return false, fmt.Errorf("native document %q verify source: %w", candidate.resource.ID(), err)
	}
	return true, nil
}

func (candidate nativeDocumentObservationCandidate) matchesKeyProjections(ctx context.Context, resolution acquisition.Resolution, key *topology.SubjectID) (bool, error) {
	content, err := directfile.ReadExact(ctx, resolution.View(), resolution.Identity())
	if err != nil {
		return false, err
	}
	items, err := nativefragment.ManagedAgentConfigKeyContributions(ctx, candidate.resource, content.Bytes(), candidate.limits, candidate.policy)
	if err != nil {
		return false, err
	}
	if key == nil && len(items) != len(candidate.keys) {
		return false, nil
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if key != nil && item.SubjectID() != *key {
			continue
		}
		expected, err := lock.NewAgentConfigKeySubjectContract(candidate.resource.ID(), item.SubjectID(), item.Contribution(), candidate.placement)
		if err != nil {
			return false, err
		}
		actual, present := candidate.keys[item.SubjectID()]
		if !present || !actual.Equal(expected) {
			return false, nil
		}
		if key != nil {
			return true, ctx.Err()
		}
	}
	return key == nil, ctx.Err()
}
