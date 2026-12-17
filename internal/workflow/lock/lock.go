package lock

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	daempaths "github.com/isty2e/daem/internal/paths"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	lockgenerate "github.com/isty2e/daem/internal/workflow/lock/generate"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
)

const defaultCommandMaxParallelSourceOps = 4

var ErrMissingUpdateLock = errors.New("no lockfile to update")

// ParseUpdateResource validates the optional resource for update and outdated.
func ParseUpdateResource(operands []string) (*entity.ID, error) {
	var id entity.ID
	var err error
	switch len(operands) {
	case 0:
		return nil, nil
	case 1:
		id, err = entity.ParsePublicReference(operands[0])
	case 2:
		kind, kindErr := entity.ParsePublicKind(operands[0])
		if kindErr != nil {
			return nil, kindErr
		}
		id, err = entity.New(kind, operands[1])
	default:
		return nil, fmt.Errorf("expected at most one resource reference")
	}
	if err != nil {
		return nil, err
	}
	switch id.Kind() {
	case entity.KindSkill, entity.KindInstructions, entity.KindHookAsset, entity.KindAgentConfig:
		return &id, nil
	default:
		return nil, fmt.Errorf("expected a skill, instruction, hook_asset or agent-config source")
	}
}

// LockInput describes a lock or source update request.
type LockInput struct {
	ManifestPath         string
	LockfilePath         string
	DryRun               bool
	MaxParallelSourceOps int
	SourceEvents         acquisition.EventSink
	LockEvents           ProgressEventSink
	// PrepareResult prepares the built response before publication; it must not mutate workflow inputs or outputs.
	PrepareResult func(Result) error
}

// OutdatedInput describes one daem outdated workflow invocation.
type OutdatedInput struct {
	Only                 *entity.ID
	ManifestPath         string
	LockfilePath         string
	MaxParallelSourceOps int
	SourceEvents         acquisition.EventSink
	LockEvents           ProgressEventSink
}

// Result carries lock workflow facts for CLI and presentation layers.
type Result struct {
	ManifestPath string
	LockfilePath string
	Lockfile     lock.File

	previous PreviousLockStatus
	delta    lock.Delta
}

func (result Result) PreviousStatus() PreviousLockStatus { return result.previous }

// Comparison returns a delta when the previous lock was readable or absent.
func (result Result) Comparison() *lock.Delta {
	if !result.previous.comparisonAvailable() {
		return nil
	}
	delta := result.delta
	return &delta
}

// CommandError wraps workflow failures with resolved command path facts for CLI diagnostics.
type CommandError struct {
	ManifestPath string
	LockfilePath string
	Err          error
}

func (err CommandError) Error() string {
	if err.Err == nil {
		return ""
	}
	return err.Err.Error()
}

func (err CommandError) Unwrap() error {
	return err.Err
}

type commandResult struct {
	Result  Result
	Content []byte
}

// RunLock resolves sources and reports the prospective lock. Without dry-run it also publishes the lockfile.
func RunLock(ctx context.Context, input LockInput) (Result, error) {
	return runGeneration(ctx, input, nil)
}

// RunUpdate advances selected version choices without synchronizing working inputs.
func RunUpdate(ctx context.Context, input LockInput, only *entity.ID) (Result, error) {
	return runGeneration(ctx, input, &lockbuild.UpdateSelection{Only: only})
}

func runGeneration(ctx context.Context, input LockInput, update *lockbuild.UpdateSelection) (Result, error) {
	if input.DryRun {
		result, err := previewLock(
			ctx,
			input.ManifestPath,
			input.LockfilePath,
			lockgenerate.Input{
				Discovery:            &lockbuild.DiscoveryRequest{Update: update},
				MaxParallelSourceOps: input.MaxParallelSourceOps,
				SourceEvents:         input.SourceEvents,
				Events:               lockBuildProgressSink(input.LockEvents),
			},
		)
		if err != nil {
			return Result{}, err
		}
		if input.PrepareResult != nil {
			if err := input.PrepareResult(result.Result); err != nil {
				return Result{}, err
			}
		}
		return result.Result, nil
	}
	return runLockMutation(ctx, input, update)
}

// RunOutdated resolves sources through a temporary cache and reports the delta without writing the lockfile.
func RunOutdated(ctx context.Context, input OutdatedInput) (Result, error) {
	return RunUpdate(ctx, LockInput{
		ManifestPath:         input.ManifestPath,
		LockfilePath:         input.LockfilePath,
		DryRun:               true,
		MaxParallelSourceOps: input.MaxParallelSourceOps,
		SourceEvents:         input.SourceEvents,
		LockEvents:           input.LockEvents,
	}, input.Only)
}

func previewLock(
	ctx context.Context,
	manifestPath string,
	lockfilePath string,

	input lockgenerate.Input,
) (commandResult, error) {
	standalone := input.Discovery.Update == nil
	paths, err := daempaths.Resolve(manifestPath)
	if err != nil {
		return commandResult{}, err
	}
	outputPath := outputLockfilePath(lockfilePath, paths)
	errorContext := CommandError{
		ManifestPath: paths.ManifestPath,
		LockfilePath: outputPath,
	}
	requireMetadata := recoverygate.RequireFileSetClear
	if standalone {
		requireMetadata = recoverygate.RequireStorageSelectionClear
	}
	if err := requireMetadata(ctx, paths); err != nil {
		errorContext.Err = err
		return commandResult{}, errorContext
	}

	environment, err := loadLockEnvironment(ctx, paths)
	if err != nil {
		errorContext.Err = err
		return commandResult{}, errorContext
	}

	readPath := outputPath
	if standalone {
		readPath, err = filepath.Abs(outputPath)
		if err != nil {
			errorContext.Err = fmt.Errorf("resolve lockfile: %w", err)
			return commandResult{}, errorContext
		}
	}
	previous, err := readPreviousLock(ctx, readPath, standalone)
	if err != nil {
		errorContext.Err = fmt.Errorf("read lockfile: %w", err)
		return commandResult{}, errorContext
	}

	input.Paths = paths
	input.Environment = environment
	if previous.status == PreviousDamaged {
		if err := checkPreviewRebuildInputs(ctx, readPath, input); err != nil {
			errorContext.Err = err
			return commandResult{}, errorContext
		}
	}
	return buildCommandResult(ctx, errorContext, input, previous)
}

func buildCommandResult(ctx context.Context, errorContext CommandError, input lockgenerate.Input, previous previousLock) (commandResult, error) {
	if previous.status == PreviousMissing && input.Discovery.Update != nil {
		errorContext.Err = ErrMissingUpdateLock
		return commandResult{}, errorContext
	}
	input.Discovery.Previous = previous.choices()
	input.MaxParallelSourceOps = commandMaxParallelSourceOps(input.MaxParallelSourceOps)
	input.HookEncoder = hookcodec.CanonicalHookContribution
	input.MCPEncoder = mcpcodec.CanonicalMCPBindingContribution
	input.ExtensionOrderIdentity = aggregatecodec.ExtensionOrderIdentityResolver(input.Paths)
	input.NativeDocumentLimits = nativeconfig.DocumentLimits()
	snapshot, err := lockgenerate.Build(ctx, input)
	if err != nil {
		errorContext.Err = err
		return commandResult{}, errorContext
	}
	generatedSnapshot := snapshot.Snapshot()

	result := Result{
		ManifestPath: errorContext.ManifestPath,
		LockfilePath: errorContext.LockfilePath,
		Lockfile:     generatedSnapshot,
		previous:     previous.status,
	}
	if previous.status.comparisonAvailable() {
		result.delta = lock.BuildDelta(previous.snapshot, generatedSnapshot)
	}
	return commandResult{Result: result, Content: snapshot.Content()}, nil
}

func loadLockEnvironment(ctx context.Context, paths daempaths.Paths) (desired.Environment, error) {
	environment, _, err := declarationmanifest.LoadSelected(ctx, paths)
	if err != nil {
		return desired.Environment{}, fmt.Errorf("invalid manifest: %w", err)
	}
	return environment, nil
}

func commandMaxParallelSourceOps(value int) int {
	if value <= 0 {
		return defaultCommandMaxParallelSourceOps
	}

	return value
}

func outputLockfilePath(inputPath string, paths daempaths.Paths) string {
	if inputPath != "" {
		return inputPath
	}

	return paths.LockfilePath
}
