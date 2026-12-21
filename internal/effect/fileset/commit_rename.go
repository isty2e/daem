package fileset

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

type CommitPointPhase string

const (
	CommitPointBefore CommitPointPhase = "before"
	CommitPointAfter  CommitPointPhase = "after"
)

// CommitRename binds one immutable commit-point file to two names in a
// caller-selected, retained parent. The caller owns the root and leases the
// parent and State directory through settlement.
type CommitRename struct {
	root      *rootedpath.CapturedRoot
	ready     rootedpath.Destination
	committed rootedpath.Destination
	parent    string
	image     PublicationImage
	work      PhysicalWorkBudget
}

func BindCommitRename(root *rootedpath.CapturedRoot, ready, committed string, content []byte, work PhysicalWorkBudget) (CommitRename, error) {
	if work == nil || len(content) == 0 || strings.EqualFold(ready, committed) {
		return CommitRename{}, fmt.Errorf("commit rename requires distinct sibling names, evidence and a work budget")
	}
	image, err := NewPublicationImage(content, newFileSetFileMode)
	if err != nil {
		return CommitRename{}, err
	}
	authority, err := root.AuthorityBounded(work)
	if err != nil {
		return CommitRename{}, err
	}
	rename := CommitRename{root: root, parent: authority.PhysicalRoot(), image: image, work: work}
	for _, name := range []struct {
		value       string
		destination *rootedpath.Destination
	}{{ready, &rename.ready}, {committed, &rename.committed}} {
		relative, err := rootedpath.NewRelativeDestination(name.value)
		if err != nil {
			return CommitRename{}, err
		}
		if relative.Path() != name.value || strings.ContainsRune(name.value, '/') {
			return CommitRename{}, fmt.Errorf("commit rename requires exact sibling names")
		}
		if *name.destination, err = authority.Bind(relative); err != nil {
			return CommitRename{}, err
		}
	}
	return rename, nil
}

// CommitWitness advances only the phase file after the caller has persisted
// its local change. An uncertain rename is left for recovery to observe.
func (rename CommitRename) CommitWitness(ctx context.Context, stateDir string, filesystem mutationfs.RootedEntryCommitter) (mutationfs.CommitOutcome, error) {
	phase, err := rename.ObserveSettled(ctx, stateDir)
	if err != nil || phase != CommitPointBefore {
		return mutationfs.CommitOutcome{}, errors.Join(fmt.Errorf("%w: commit requires its ready witness", ErrRecoveryIntentMismatch), err)
	}
	outcome, err := rename.advance(ctx, filesystem)
	if err != nil {
		return outcome, err
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return outcome, fmt.Errorf("witness rename has outcome %q", outcome.State())
	}
	return outcome, rename.ConfirmWitness(ctx, stateDir, CommitPointAfter)
}

// ObserveSettled reads the phase only with a clear fence, without acquiring
// file-set recovery authority.
func (rename CommitRename) ObserveSettled(ctx context.Context, stateDir string) (CommitPointPhase, error) {
	canonical, err := rename.canonicalStateDir(ctx, stateDir)
	if err != nil {
		return "", err
	}
	if err := ObserveClearFenceAt(ctx, canonical, mutationfs.MaximumPhysicalPathDepth, rename.work); err != nil {
		return "", err
	}
	phase, _, err := rename.observe(ctx)
	return phase, err
}

// ConfirmWitness persists the selected file and its sibling's absence.
func (rename CommitRename) ConfirmWitness(ctx context.Context, stateDir string, expected CommitPointPhase) error {
	phase, err := rename.ObserveSettled(ctx, stateDir)
	if err != nil || phase != expected {
		return errors.Join(fmt.Errorf("%w: commit witness changed phase", ErrRecoveryIntentMismatch), err)
	}
	destination := rename.ready
	if phase == CommitPointAfter {
		destination = rename.committed
	}
	identity, present, err := rename.readSlot(ctx, destination)
	if err != nil || !present {
		return errors.Join(fmt.Errorf("%w: missing commit witness", ErrRecoveryIntentMismatch), err)
	}
	capability, err := rename.root.AcquireBounded(destination, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return err
	}
	if err := storagecommit.ConfirmRootedFilePersistence(ctx, capability, identity); err != nil {
		return err
	}
	return rename.confirm(ctx, phase)
}

func (rename CommitRename) canonicalStateDir(ctx context.Context, stateDir string) (string, error) {
	if ctx == nil || rename.root == nil {
		return "", fmt.Errorf("file-set commit rename requires context and bound authority")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	canonical, err := canonicalStateDirBounded(stateDir, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return "", err
	}
	if pathsOverlap(rename.parent, transactionDir(canonical)) || pathsOverlap(rename.parent, commitCleanupPath(canonical)) {
		return "", fmt.Errorf("%w: commit rename overlaps disposable file-set evidence", ErrRecoveryIntentMismatch)
	}
	return canonical, nil
}

func pathsOverlap(left, right string) bool {
	return left == right ||
		strings.HasPrefix(left, right+string(filepath.Separator)) ||
		strings.HasPrefix(right, left+string(filepath.Separator))
}

func (rename CommitRename) observe(ctx context.Context) (CommitPointPhase, storagecommit.EntryIdentity, error) {
	ready, before, err := rename.readSlot(ctx, rename.ready)
	if err != nil {
		return "", storagecommit.EntryIdentity{}, err
	}
	committed, after, err := rename.readSlot(ctx, rename.committed)
	if err != nil {
		return "", storagecommit.EntryIdentity{}, err
	}
	if before == after {
		return "", storagecommit.EntryIdentity{}, fmt.Errorf("%w: commit rename requires exactly one qualified name", ErrRecoveryIntentMismatch)
	}
	if before {
		return CommitPointBefore, ready, nil
	}
	return CommitPointAfter, committed, nil
}

func (rename CommitRename) readSlot(ctx context.Context, destination rootedpath.Destination) (storagecommit.EntryIdentity, bool, error) {
	capability, err := rename.root.AcquireBounded(destination, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return storagecommit.EntryIdentity{}, false, err
	}
	content, mode, identity, readErr := storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, rename.image.Size())
	closeErr := capability.Close()
	if errors.Is(readErr, fs.ErrNotExist) && closeErr == nil {
		return storagecommit.EntryIdentity{}, false, ctx.Err()
	}
	if err := errors.Join(readErr, closeErr); err != nil {
		return storagecommit.EntryIdentity{}, false, err
	}
	if hashBytes(content) != rename.image.Hash() || mode.Perm() != rename.image.Mode() {
		return storagecommit.EntryIdentity{}, false, fmt.Errorf("%w: different commit rename image", ErrRecoveryIntentMismatch)
	}
	return identity, true, nil
}

func (rename CommitRename) advance(ctx context.Context, filesystem mutationfs.RootedEntryCommitter) (mutationfs.CommitOutcome, error) {
	phase, identity, err := rename.observe(ctx)
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	if phase != CommitPointBefore {
		return mutationfs.CommitOutcome{}, fmt.Errorf("%w: commit rename is already committed", ErrRecoveryIntentMismatch)
	}
	capability, err := rename.root.AcquireBounded(rename.ready, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	return filesystem.RenameRootedEntry(ctx, capability, rename.committed.Relative().Path(), identity)
}

func (rename CommitRename) confirm(ctx context.Context, phase CommitPointPhase) error {
	absent := rename.ready
	if phase == CommitPointBefore {
		absent = rename.committed
	}
	capability, err := rename.root.AcquireBounded(absent, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return err
	}
	if _, err := storagecommit.ConfirmRootedEntryAbsentWithOutcome(ctx, capability); err != nil {
		return err
	}
	observed, _, err := rename.observe(ctx)
	if err != nil || observed != phase {
		return errors.Join(fmt.Errorf("commit rename did not confirm the selected phase"), err)
	}
	return nil
}
