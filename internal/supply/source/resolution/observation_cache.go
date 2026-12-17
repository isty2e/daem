package resolution

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourcecache "github.com/isty2e/daem/internal/supply/source/cache"
)

// ObservationCache backs successive source batches for one workspace. Callers
// must keep it open until all views returned by those batches have been read.
type ObservationCache struct {
	temporary string
}

// Temporary reports whether persistent reads would have created StateDir.
func (cache *ObservationCache) Temporary() bool {
	return cache != nil && cache.temporary != ""
}

func (cache *ObservationCache) Close() error {
	if !cache.Temporary() {
		return nil
	}
	dir := cache.temporary
	cache.temporary = ""
	return os.RemoveAll(dir)
}

type observationBatch struct {
	cache *ObservationCache
	paths daempaths.Paths
}

// NewObservationBatch uses a fresh resolution session. A nil cache selects
// the workspace cache directly for callers that already allow persistent reads.
func NewObservationBatch(paths daempaths.Paths, cache *ObservationCache) acquisition.BatchResolver {
	return observationBatch{cache: cache, paths: paths}
}

// UsesCache reports whether resolving the source can populate the source cache.
func UsesCache(spec source.Source) bool {
	return spec.Kind() == source.SourceKindGit || spec.Kind() == source.SourceKindS3
}

func (batch observationBatch) ResolveBatch(ctx context.Context, requests []acquisition.Request, options acquisition.BatchOptions) ([]acquisition.Result, error) {
	var cacheFailure func(context.Context) error
	if batch.cache != nil && slices.ContainsFunc(requests, func(request acquisition.Request) bool {
		return UsesCache(request.Source())
	}) {
		root, err := batch.cache.sourceRoot(batch.paths)
		if err != nil {
			// Refuse every cache operation before it can touch the workspace.
			// Local requests can still supply independent status rows.
			cacheFailure = func(context.Context) error { return err }
		} else {
			batch.paths.SourceCacheDir = root
		}
	}

	resolver, err := NewResolver(batch.paths)
	if err != nil {
		return nil, err
	}
	return resolver.WithCachePreparation(cacheFailure).ResolveBatch(ctx, requests, options)
}

func (cache *ObservationCache) sourceRoot(paths daempaths.Paths) (string, error) {
	if !cache.Temporary() {
		creates, err := sourcecache.CreatesDirectory(paths.SourceCacheDir, paths.StateDir)
		if err != nil {
			return "", err
		}
		if !creates {
			return paths.SourceCacheDir, nil
		}

		cache.temporary, err = os.MkdirTemp("", "daem-observe-")
		if err != nil {
			return "", fmt.Errorf("create temporary source cache: %w", err)
		}
	}
	return filepath.Join(cache.temporary, "sources"), nil
}
