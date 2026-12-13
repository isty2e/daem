package statefile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

// PhysicalState couples canonical facts and their observed physical encoding.
// The selected codec contains reference facts, not filesystem effect authority.
type PhysicalState struct {
	snapshot durable.Snapshot
	codec    PhysicalCodec
	missing  MissingState
}

type physicalStateMissingError struct{ cause error }

func (failure *physicalStateMissingError) Error() string { return failure.cause.Error() }

func (failure *physicalStateMissingError) Unwrap() error { return failure.cause }

func (state PhysicalState) Snapshot() durable.Snapshot { return state.snapshot }

func (state PhysicalState) Codec() PhysicalCodec { return state.codec }

func (state PhysicalState) Missing() (MissingState, bool) {
	return state.missing, state.missing.Path() != ""
}

// LoadPhysical reads State without projecting away its physical reference.
func LoadPhysical(ctx context.Context, path string) (PhysicalState, error) {
	state, _, err := LoadPhysicalFile(ctx, path)
	return state, err
}

// LoadPhysicalFile returns the decoded state and the same bounded file read,
// so an approved migration can recheck the original bytes before replacing it.
func LoadPhysicalFile(ctx context.Context, path string) (PhysicalState, mutationfs.RegularFileSnapshot, error) {
	if ctx == nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, fmt.Errorf("statefile context is required")
	}
	codec, err := currentSnapshotCodec(ctx)
	if err != nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, err
	}
	return loadPhysical(ctx, path, PhysicalCodec{codec: codec}, nil)
}

// LoadPhysicalFileWithOptions keeps the exact bytes and mode for a conditional
// replacement, using the same codec and traversal allocation as the caller.
func LoadPhysicalFileWithOptions(ctx context.Context, path string, options ReadOptions) (PhysicalState, mutationfs.RegularFileSnapshot, error) {
	if ctx == nil || options.Codec.IsZero() || options.PhysicalPathBudget == nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, fmt.Errorf("statefile context, selected codec and path budget are required")
	}
	return loadPhysical(ctx, path, options.Codec, options.PhysicalPathBudget)
}

func LoadOptionalPhysical(ctx context.Context, path string) (PhysicalState, error) {
	state, err := LoadPhysical(ctx, path)
	var missing *physicalStateMissingError
	if errors.As(err, &missing) {
		if err := ctx.Err(); err != nil {
			return PhysicalState{}, err
		}
		codec, err := currentSnapshotCodec(ctx)
		if err != nil {
			return PhysicalState{}, err
		}
		return selectMissingPhysicalState(ctx, path, PhysicalCodec{codec: codec}, nil)
	}
	return state, err
}

func LoadOptionalPhysicalWithOptions(ctx context.Context, path string, options ReadOptions) (PhysicalState, error) {
	state, _, err := LoadPhysicalFileWithOptions(ctx, path, options)
	var missing *physicalStateMissingError
	if errors.As(err, &missing) {
		if err := ctx.Err(); err != nil {
			return PhysicalState{}, err
		}
		return selectMissingPhysicalState(ctx, path, options.Codec, options.PhysicalPathBudget)
	}
	return state, err
}

func selectMissingPhysicalState(ctx context.Context, path string, codec PhysicalCodec, budget rootedpath.PhysicalTraversalBudget) (PhysicalState, error) {
	if budget == nil {
		budget = physicalwork.NewCaptureBudget(nil)
	}
	missing, err := ObserveMissingState(ctx, path, budget)
	if cancellation := ctx.Err(); cancellation != nil {
		return PhysicalState{}, cancellation
	}
	if errors.Is(err, ErrStatefilePresent) {
		return PhysicalState{}, mutation.StaleSnapshotError{}
	}
	if err != nil {
		return PhysicalState{}, err
	}
	reference, _ := missing.OwnerPath().Reference()
	codec.selection = &physicalStateSelection{after: reference}
	return PhysicalState{snapshot: durable.EmptySnapshot(), codec: codec, missing: missing}, nil
}

func loadPhysical(ctx context.Context, path string, codec PhysicalCodec, budget rootedpath.PhysicalTraversalBudget) (PhysicalState, mutationfs.RegularFileSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, err
	}
	canonical, err := canonicalPhysicalPath(path, budget)
	if err != nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, fmt.Errorf("canonicalize selected statefile: %w", err)
	}
	loaded, err := storagecommit.ReadRegularFileSnapshotUpTo(ctx, canonical, maximumStatefileBytes)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = &physicalStateMissingError{cause: err}
		}
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, err
	}
	state, err := decodePhysical(ctx, canonical, loaded.Content(), codec, budget)
	if err != nil {
		return PhysicalState{}, mutationfs.RegularFileSnapshot{}, err
	}
	return state, loaded, nil
}

func decodePhysical(ctx context.Context, path string, content []byte, codec PhysicalCodec, budget rootedpath.PhysicalTraversalBudget) (PhysicalState, error) {
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return PhysicalState{}, fmt.Errorf("decode statefile %q: %w", path, err)
	}
	var snapshot durable.Snapshot
	var recorded pathauthority.Reference
	if isLocatedSnapshot(version) {
		if _, owned := codec.codec.(imageFactCodec); owned {
			facts, err := codec.imageFactsCodec(ctx)
			if err != nil {
				return PhysicalState{}, err
			}
			image, err := unmarshalImage(content, facts)
			if err != nil {
				return PhysicalState{}, fmt.Errorf("decode State image %q: %w", path, err)
			}
			snapshot, recorded = image.Snapshot(), image.Reference()
		} else {
			snapshot, err = codec.DecodeState(content)
			if err == nil {
				recorded, err = stateImageReference(content)
			}
		}
	} else if version == retiredStatefileVersion {
		snapshot, err = decodeRetiredStatefile(content)
	} else {
		snapshot, err = codec.DecodeState(content)
	}
	if err != nil {
		return PhysicalState{}, fmt.Errorf("decode statefile %q: %w", path, err)
	}
	observed, err := observePhysicalReference(path, budget)
	if err != nil {
		return PhysicalState{}, fmt.Errorf("observe statefile %q: %w", path, err)
	}
	if err := validateSnapshotStatefileIdentity(snapshot, observed.Identity()); err != nil {
		return PhysicalState{}, fmt.Errorf("decode statefile %q: %w", path, err)
	}
	selection := &physicalStateSelection{before: recorded}
	if !recorded.IsZero() {
		selection.after, err = SelectStatefileReference(recorded, observed)
		if err != nil {
			return PhysicalState{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return PhysicalState{}, err
	}
	codec.selection = selection
	return PhysicalState{snapshot: snapshot, codec: codec}, nil
}

func canonicalPhysicalPath(path string, budget rootedpath.PhysicalTraversalBudget) (string, error) {
	if budget == nil {
		return mutation.CanonicalDirectoryEntryPath(path)
	}
	return mutation.CanonicalDirectoryEntryPathBounded(path, mutationfs.MaximumPhysicalPathDepth, budget)
}

func observePhysicalReference(path string, budget rootedpath.PhysicalTraversalBudget) (pathauthority.Reference, error) {
	var observed mutation.PersistedDirectoryEntryAuthority
	var err error
	if budget == nil {
		observed, err = mutation.ObservePersistedDirectoryEntryAuthority(path)
	} else {
		observed, err = mutation.ObservePersistedDirectoryEntryAuthorityBounded(path, mutationfs.MaximumPhysicalPathDepth, budget)
	}
	if err != nil {
		return pathauthority.Reference{}, err
	}
	return observed.Reference(), nil
}
