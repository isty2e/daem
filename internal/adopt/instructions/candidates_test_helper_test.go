package instructions

import (
	"context"
	"path/filepath"

	"github.com/isty2e/daem/internal/adopt"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
)

func collectCandidates(
	ctx context.Context,
	sourceDirectory adopt.SourceDirectory,
	selected target.Target,
	scope target.Scope,
) ([]adopt.Source, []adopt.Skipped, error) {
	paths, err := daempaths.Resolve(filepath.Join(".", "daem.toml"))
	if err != nil {
		return nil, nil, err
	}
	resolve := physicalhostpath.NewResolver(paths).ForBudget(physicalwork.NewPathBudget()).Resolve
	collector := adopt.NewSkippedCollector()
	var sources []adopt.Source
	err = collector.Collect(func(skipped adopt.SkipEmitter) error {
		var err error
		sources, err = Candidates(ctx, sourceDirectory, selected, scope, resolve, skipped.WithRoute(selected, scope))
		return err
	})
	return sources, collector.Skipped(), err
}
