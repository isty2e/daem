package readiness

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type hookAssetPaths struct {
	byPath map[string]topology.SubjectID
	paths  []string
}

// recordedHookAssets indexes known managed destinations independently of
// the current workspace spelling and the currently selected targets.
func recordedHookAssets(states []durable.ManagedPathState) map[target.Scope]hookAssetPaths {
	result := make(map[target.Scope]hookAssetPaths)
	for _, state := range states {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() != entity.KindHookAsset {
			continue
		}
		candidates := result[state.Scope()]
		if candidates.byPath == nil {
			candidates.byPath = make(map[string]topology.SubjectID)
		}
		candidates.byPath["/"+state.Destination().RelativePath()] = state.Subject()
		result[state.Scope()] = candidates
	}
	for scope, candidates := range result {
		candidates.paths = slices.Sorted(maps.Keys(candidates.byPath))
		result[scope] = candidates
	}
	return result
}

func hookAssetUses(
	assets map[target.Scope]hookAssetPaths,
	contributions []aggregate.SubjectContribution,
	codecs aggregate.CodecCatalog,
) (reconcile.HookAssetUses, error) {
	if len(assets) == 0 {
		return nil, nil
	}
	uses := make(reconcile.HookAssetUses)
	for _, candidates := range assets {
		for _, asset := range candidates.byPath {
			uses[asset] = nil
		}
	}
	for _, item := range contributions {
		id, _ := topologyprojection.EntityID(item.SubjectID())
		if id.Kind() != entity.KindHook {
			continue
		}
		contribution := item.Contribution()
		candidates := assets[contribution.Scope()]
		if len(candidates.paths) == 0 {
			continue
		}
		codec, _ := codecs.Lookup(contribution.CodecContractID())
		matcher, ok := codec.(interface {
			RecordedAssetPaths(string, []string) ([]string, error)
		})
		if !ok {
			return nil, fmt.Errorf("Hook codec %q cannot identify recorded asset paths", contribution.CodecContractID())
		}
		paths, err := matcher.RecordedAssetPaths(contribution.CanonicalContribution(), candidates.paths)
		if err != nil {
			return nil, fmt.Errorf("read managed Hook %q command: %w", id.Name(), err)
		}
		for _, path := range paths {
			asset := candidates.byPath[path]
			uses[asset] = append(uses[asset], reconcile.HookAssetUse{Hook: item.SubjectID(), Target: contribution.Target()})
		}
	}
	return uses, nil
}

func installedHookAssetUses(
	assets map[target.Scope]hookAssetPaths,
	states []durable.ManagedAggregateState,
	codecs aggregate.CodecCatalog,
) (reconcile.HookAssetUses, error) {
	if len(assets) == 0 {
		return nil, nil
	}
	var hooks []aggregate.SubjectContribution
	for _, state := range states {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() != entity.KindHook {
			continue
		}
		hook, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, hook)
	}
	return hookAssetUses(assets, hooks, codecs)
}
