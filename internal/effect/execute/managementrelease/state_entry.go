package managementrelease

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

// The selected State parent itself is the root. Creation can only address
// its direct child and cannot recreate a vanished ancestor.
type observedState struct {
	root     *rootedpath.CapturedRoot
	entry    *rootedpath.EntryAuthority
	identity storagecommit.EntryIdentity
	mode     fs.FileMode
	digest   string
	revision string
}

func (operation *operation) observeState(ctx context.Context) (_ *observedState, resultErr error) {
	storage, ok := operation.release.StateStorage()
	if !ok {
		return nil, fmt.Errorf("management release lacks State storage authority")
	}
	work := operation.options.Work
	depth := physicalwork.MaximumPhysicalPathDepth
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(operation.stateDir, depth, work)
	if err != nil {
		return nil, err
	}
	state := &observedState{root: root}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, state.close())
		}
	}()
	authority, err := root.AuthorityBounded(work)
	if err != nil {
		return nil, err
	}
	if err := storage.Parent.Match(authority); err != nil {
		return nil, err
	}
	state.entry, err = rootedpath.BindCanonicalSelectedEntryAuthorityBounded(root, operation.stateDir, operation.statePath, depth, work)
	if err != nil {
		return nil, err
	}
	capability, err := state.entry.Acquire()
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, capability.Close(), ctx.Err()) }()

	if err := work.AdmitPhysicalWork(0, 1, 0); err != nil {
		return nil, err
	}
	entry, err := storagecommit.CaptureRootedEntryIdentity(ctx, capability)
	if errors.Is(err, fs.ErrNotExist) {
		return state, capability.Validate()
	}
	if err != nil {
		return nil, err
	}
	if entry.Kind() != mutationfs.EntryKindFile {
		return nil, fmt.Errorf("management release State is not a regular file")
	}
	content, mode, identity, err := storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, journalrecord.MaximumReleaseStateBytes)
	if err != nil {
		return nil, err
	}
	if !identity.Equal(entry) {
		return nil, mutation.StaleSnapshotError{}
	}

	object, err := identity.ObjectFingerprint()
	if err != nil {
		return nil, err
	}
	protection, err := identity.ProtectionFingerprint()
	if err != nil {
		return nil, err
	}
	state.identity, state.mode, state.digest = identity, mode, journalrecord.Fingerprint(content)
	state.revision = journalrecord.Fingerprint([]byte(state.digest + "\x00" + object + "\x00" + protection))
	return state, nil
}

func (state *observedState) close() error {
	var err error
	if state.entry != nil {
		err = state.entry.Close()
	}
	return errors.Join(err, state.root.Close())
}

func (operation *operation) stateDecision(phase fileset.CommitPointPhase, state *observedState) (recoveryoperation.ReleaseStateDecision, error) {
	decision := recoveryoperation.ReleaseStateDecision{Path: operation.statePath, LogicalPath: operation.paths.State, Revision: state.revision}
	required := operation.release.RequiredStateImage(phase == fileset.CommitPointAfter)
	switch {
	case state.digest == required.SHA256:
		decision.Action = recoveryoperation.ConfirmState
	case state.digest == "":
		decision.Action = recoveryoperation.RecreateState
	case phase == fileset.CommitPointBefore && !operation.retiring && state.digest == operation.release.RequiredStateImage(true).SHA256:
		decision.Action = recoveryoperation.UndoState
	default:
		return recoveryoperation.ReleaseStateDecision{}, fmt.Errorf("management release State conflicts with the recorded phase")
	}
	return decision, nil
}

func (state *observedState) confirm(ctx context.Context) error {
	capability, err := state.entry.Acquire()
	if err != nil {
		return err
	}
	if state.digest == "" {
		_, err = storagecommit.ConfirmRootedEntryAbsentWithOutcome(ctx, capability)
		return err
	}
	return storagecommit.ConfirmRootedFilePersistence(ctx, capability, state.identity)
}

func (state *observedState) replace(ctx context.Context, filesystem mutationfs.RootedEntryCommitter, content []byte) (mutationfs.CommitOutcome, error) {
	if len(content) == 0 || state.digest == "" {
		return mutationfs.CommitOutcome{}, fmt.Errorf("management release requires an existing State and replacement image")
	}
	capability, err := state.entry.Acquire()
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	outcome, err := filesystem.ReplaceRootedFileWithOutcome(ctx, capability, content, mutationfs.KeepFilePermissions, state.identity)
	if err == nil && outcome.State() != mutationfs.CommitOutcomeComplete {
		err = fmt.Errorf("management release State replacement has outcome %q", outcome.State())
	}
	return outcome, err
}

func (state *observedState) recreate(ctx context.Context, filesystem mutationfs.RootedCommitter, content []byte) error {
	if len(content) == 0 {
		return fmt.Errorf("management release lacks required State image")
	}
	capability, err := state.entry.Acquire()
	if err != nil {
		return err
	}
	return filesystem.CreateRootedFile(ctx, capability, content, 0o600)
}
