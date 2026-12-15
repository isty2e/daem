package lock

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// KeyMembership can rule out an overlap, never supply a new projection.
// The index distinguishes atomic paths from their structural parents.
type KeyMembership struct {
	atomic map[output.KeyPath]bool
	view   *acquisition.Resolution
	err    error
}

func (membership KeyMembership) requireObserved() error {
	if membership.err != nil {
		return membership.err
	}
	if membership.atomic == nil {
		return fmt.Errorf("key membership was not observed")
	}
	return nil
}

// CheckExactAbsence checks the recorded use, even if its recipe moved.
func (membership KeyMembership) CheckExactAbsence(key output.KeyPath) error {
	if err := membership.requireObserved(); err != nil {
		return err
	}
	if membership.atomic[key] {
		return ErrNativeSourceStale
	}
	return nil
}

// CheckAbsence also rules out an ancestor or descendant at the same document.
func (membership KeyMembership) CheckAbsence(key output.KeyPath) error {
	if err := membership.requireObserved(); err != nil {
		return err
	}
	if _, covered := membership.atomic[key]; covered {
		return ErrNativeSourceStale
	}
	for parent, ok := key.Parent(); ok; parent, ok = parent.Parent() {
		if membership.atomic[parent] {
			return ErrNativeSourceStale
		}
	}
	return nil
}

func (membership KeyMembership) Verify(ctx context.Context) error {
	if err := membership.requireObserved(); err != nil {
		return err
	}
	if membership.view != nil {
		return membership.view.View().Verify(ctx, membership.view.Identity())
	}
	return ctx.Err()
}

func (membership KeyMembership) index(key output.KeyPath) {
	membership.atomic[key] = true
	for parent, ok := key.Parent(); ok; parent, ok = parent.Parent() {
		if _, indexed := membership.atomic[parent]; indexed {
			break
		}
		membership.atomic[parent] = false
	}
}

// ChecksKeyRemovals distinguishes ordinary reconciliation from exact
// reads for replacement, refresh and single-setting handoff.
func (epoch SourceEpoch) ChecksKeyRemovals() bool {
	return epoch.scope.reconciling
}

// ObserveKeyMembership extends one reconciliation's reads when a live
// removal needs evidence, including from an otherwise unselected recipe.
func (epoch SourceEpoch) ObserveKeyMembership(ctx context.Context, ids []entity.ID) (map[entity.ID]KeyMembership, error) {
	if !epoch.initialized || !epoch.scope.reconciling {
		return nil, fmt.Errorf("key removal needs a reconciliation source epoch")
	}
	results := make(map[entity.ID]KeyMembership, len(ids))
	var batch sourceObservationBatch
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidate, ok := epoch.keyRecipes[id]
		if !ok || !candidate.matchesDeclaration() {
			results[id] = KeyMembership{err: ErrNativeSourceStale}
			continue
		}
		locked, _ := candidate.locked.ExactSupply()
		if candidate.hasDiscovery && !candidate.resource.Source().IsWorkingAt(locked.ResolvedRef()) {
			membership := KeyMembership{atomic: make(map[output.KeyPath]bool, len(candidate.keys))}
			for subject := range candidate.keys {
				_, key, ok := topologyprojection.AgentConfigKeyIdentity(subject)
				if !ok {
					return nil, fmt.Errorf("invalid locked configuration key")
				}
				membership.index(key)
			}
			results[id] = membership
		} else if _, acquired := epoch.byEntity[id]; !acquired {
			if err := batch.add(id, candidate.resource.Source(), candidate.locked); err != nil {
				return nil, err
			}
		}
	}
	var additional map[entity.ID]sourceObservationFact
	if len(batch.requests) != 0 {
		var err error
		additional, err = batch.resolve(ctx, epoch.resolver)
		if err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		if _, done := results[id]; done {
			continue
		}
		fact, acquired := epoch.byEntity[id]
		if !acquired {
			fact = additional[id]
		}
		results[id] = epoch.keyRecipes[id].membership(ctx, fact)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return results, nil
}

func (candidate nativeDocumentObservationCandidate) membership(ctx context.Context, fact sourceObservationFact) KeyMembership {
	if fact.err != nil {
		return KeyMembership{err: fact.err}
	}
	if fact.source != candidate.resource.Source() || fact.resolution.Identity().Kind() != artifact.ArtifactKindFile {
		return KeyMembership{err: fmt.Errorf("key membership requires the requested file source")}
	}
	items, current, err := candidate.readKeys(ctx, fact.resolution, candidate.hasDiscovery)
	if err != nil {
		return KeyMembership{err: err}
	}
	if current && !candidate.hasDiscovery {
		current, err = candidate.matchesKeyProjections(ctx, items, SourceScope{}, false)
		if err != nil {
			return KeyMembership{err: err}
		}
	}
	if !current {
		return KeyMembership{err: ErrNativeSourceStale}
	}
	membership := KeyMembership{atomic: make(map[output.KeyPath]bool, len(items)), view: &fact.resolution}
	for _, item := range items {
		membership.index(item.Contribution().Address().KeyPath())
	}
	return membership
}
