package generate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
)

// Input carries canonical desired facts and source-boundary options for one
// prospective lock generation.
type Input struct {
	Discovery              *lockbuild.DiscoveryRequest
	Paths                  daempaths.Paths
	Environment            desired.Environment
	UsePersistentCache     bool
	PreparePersistentCache func(context.Context) error
	MaxParallelSourceOps   int
	SourceEvents           acquisition.EventSink
	Events                 lockbuild.EventSink
	HookEncoder            commandhook.ContributionEncoder
	MCPEncoder             lockrefine.MCPContributionEncoder
	ExtensionOrderIdentity lockrefine.ExtensionOrderIdentityResolver
	NativeDocumentLimits   configdocument.Limits
}

// Result carries a generated canonical lock snapshot and its boundary
// serialization.
type Result struct {
	snapshot lock.File
	content  []byte
}

// Snapshot returns the generated canonical lock snapshot.
func (result Result) Snapshot() lock.File { return result.snapshot }

// Content returns a defensive copy of the serialized lockfile bytes that
// correspond to Snapshot.
func (result Result) Content() []byte {
	return append([]byte(nil), result.content...)
}

// Build resolves lockable desired resources into a canonical lock snapshot
// and lockfile bytes.
func Build(ctx context.Context, input Input) (Result, error) {
	if len(input.Environment.AgentConfigs()) != 0 {
		if err := input.NativeDocumentLimits.Validate(); err != nil {
			return Result{}, err
		}
	}
	if err := lockrefine.ValidateManagedPathIntent(input.Environment); err != nil {
		return Result{}, err
	}

	resolverPaths := input.Paths
	if !input.UsePersistentCache {
		tempCacheDir, err := os.MkdirTemp("", "daem-lock-")
		if err != nil {
			return Result{}, fmt.Errorf("create temporary source cache: %w", err)
		}
		defer os.RemoveAll(tempCacheDir)
		resolverPaths.SourceCacheDir = filepath.Join(tempCacheDir, "sources")
	}

	baseResolver, err := sourceresolution.NewResolver(resolverPaths)
	if err != nil {
		return Result{}, err
	}
	if input.UsePersistentCache {
		baseResolver = baseResolver.WithCachePreparation(input.PreparePersistentCache)
	}

	options := lockbuild.Options{
		Discovery:               input.Discovery,
		MaxParallelSourceOps:    input.MaxParallelSourceOps,
		Events:                  input.Events,
		SourceEvents:            input.SourceEvents,
		HookContributionEncoder: input.HookEncoder,
		MCPContributionEncoder:  input.MCPEncoder,
		ExtensionOrderIdentity:  input.ExtensionOrderIdentity,
	}
	var lockfileSnapshot lock.File
	if len(input.Environment.AgentConfigs()) != 0 {
		lockfileSnapshot, err = lockbuild.BuildNativeDocumentsWithOptions(ctx, input.Environment, baseResolver, options, input.NativeDocumentLimits)
	} else {
		lockfileSnapshot, err = lockbuild.BuildWithOptions(ctx, input.Environment, baseResolver, options)
	}
	if err != nil {
		return Result{}, err
	}
	content, err := lockfile.MarshalContext(ctx, lockfileSnapshot)
	if err != nil {
		return Result{}, fmt.Errorf("marshal lockfile: %w", err)
	}

	return Result{
		snapshot: lockfileSnapshot,
		content:  content,
	}, nil
}
