package readiness

import (
	"fmt"
	"maps"
	"slices"

	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// installedHookAssetUses relates recorded commands to the paths that would
// retire. Desired references are already known from the declaration topology.
func installedHookAssetUses(
	result reconcile.Result,
	resolve liveobserve.DestinationResolver,
	matchRecordedAssets func(string, []string) ([]string, error),
) (map[topology.SubjectID][]topology.SubjectID, error) {
	retiring := make(map[target.Scope]map[string]topology.SubjectID)
	for _, decision := range result.ManagedPaths() {
		id, _ := topologyprojection.EntityID(decision.Subject())
		if id.Kind() != entity.KindHookAsset || !decision.RetiresLivePath() {
			continue
		}
		before, _ := decision.PreviousState()
		path, err := resolve(before.Destination())
		if err != nil {
			return nil, fmt.Errorf("resolve retiring HookAsset %q: %w", id.Name(), err)
		}
		paths := retiring[before.Scope()]
		if paths == nil {
			paths = make(map[string]topology.SubjectID)
			retiring[before.Scope()] = paths
		}
		paths[path] = decision.Subject()
	}
	if len(retiring) == 0 {
		return nil, nil
	}

	paths := make(map[target.Scope][]string, len(retiring))
	for scope, candidates := range retiring {
		paths[scope] = slices.Sorted(maps.Keys(candidates))
	}

	uses := make(map[topology.SubjectID][]topology.SubjectID)
	for _, decision := range result.Decisions() {
		hook, isAggregate := decision.Aggregate()
		if !isAggregate {
			continue
		}
		id, _ := topologyprojection.EntityID(hook.Subject())
		previous, present := hook.PreviousContribution()
		if id.Kind() != entity.KindHook || !present || len(paths[previous.Scope()]) == 0 {
			continue
		}
		matched, err := matchRecordedAssets(previous.CanonicalContribution(), paths[previous.Scope()])
		if err != nil {
			return nil, fmt.Errorf("read installed Hook %q command: %w", id.Name(), err)
		}
		for _, path := range matched {
			uses[hook.Subject()] = append(uses[hook.Subject()], retiring[previous.Scope()][path])
		}
	}
	return uses, nil
}
