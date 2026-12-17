package fileset

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

// CommitRename binds one immutable commit-point file to two names in a
// caller-selected, retained parent. The caller owns the root and leases the
// parent, transaction evidence and all selected targets through settlement.
type CommitRename struct {
	root      *rootedpath.CapturedRoot
	ready     rootedpath.Destination
	committed rootedpath.Destination
	parent    string
	target    FileTarget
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
	rename.target = FileTarget{
		path: filepath.Join(rename.parent, committed), content: slices.Clone(content), write: true, commitPoint: true,
	}
	return rename, nil
}

// Commit publishes the selected controls and moves the retained file last.
// It never replaces either name or removes the retained file on rollback.
func (rename CommitRename) Commit(ctx context.Context, input FileSetInput, expected []RecoveryTarget) error {
	stateDir, rows, err := rename.selection(ctx, input.StateDir, expected)
	if err != nil {
		return err
	}
	for _, control := range rows {
		if pathsOverlap(control.Path, transactionDir(stateDir)) {
			return fmt.Errorf("%w: control overlaps transaction evidence", ErrRecoveryIntentMismatch)
		}
	}
	if phase, _, err := rename.observe(ctx); err != nil || phase != CommitPointBefore {
		return errors.Join(fmt.Errorf("fresh commit rename requires its ready file"), err)
	}
	input = FileSetInput{StateDir: stateDir, Targets: append(slices.Clone(input.Targets), rename.target)}
	return commitWithOperationsIntentVersion(ctx, input, operations{commitRename: &rename}, contractversion.MetadataTransaction, false, rows)
}

// CommitWitness advances only the phase file after the caller has persisted
// its local change. An uncertain rename is left for recovery to observe.
func (rename CommitRename) CommitWitness(ctx context.Context, stateDir string, filesystem mutationfs.RootedEntryCommitter) (mutationfs.CommitOutcome, error) {
	phase, err := rename.ObserveSettled(ctx, stateDir)
	if err != nil || phase != CommitPointBefore {
		return mutationfs.CommitOutcome{}, errors.Join(fmt.Errorf("%w: commit requires its ready witness", ErrRecoveryIntentMismatch), err)
	}
	outcome, err := rename.moveWithOutcome(ctx, CommitPointAfter, filesystem)
	if err != nil {
		return outcome, err
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return outcome, fmt.Errorf("witness rename has outcome %q", outcome.State())
	}
	return outcome, rename.ConfirmWitness(ctx, stateDir, CommitPointAfter)
}

// InspectRecovery previews a pending, exact file set without settling it.
func (rename CommitRename) InspectRecovery(ctx context.Context, stateDir string, expected []RecoveryTarget) (RecoveryDisposition, error) {
	_, marker, err := rename.pendingMarker(ctx, stateDir, expected)
	if err != nil {
		return "", err
	}
	return (operations{commitRename: &rename}).previewDisposition(ctx, marker)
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

// ConfirmSettled observes a clear fence and persists absence at the shared
// file-set parent before any following registry effects or journal retirement.
func (rename CommitRename) ConfirmSettled(ctx context.Context, stateDir string) (_ CommitPointPhase, resultErr error) {
	root, err := rename.openCleanupRoot(ctx, stateDir)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, root.root.Close()) }()
	phase, err := rename.ObserveSettled(ctx, root.authority.PhysicalRoot())
	if err != nil {
		return "", err
	}
	if err := root.confirmAbsent(ctx, commitCleanupName); err != nil {
		return "", err
	}
	return phase, nil
}

// ConfirmWitness persists the selected file and its sibling's absence.
// Unlike Recover it neither claims nor settles a pending file set.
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

// Recover settles a still-pending file set in the direction the caller qualified.
func (rename CommitRename) Recover(ctx context.Context, stateDir string, expected []RecoveryTarget, approved RecoveryDisposition) (CommitPointPhase, error) {
	if approved != RecoveryRollback && approved != RecoveryFinalize {
		return "", fmt.Errorf("%w: retained commit recovery requires a selected disposition", ErrRecoveryIntentMismatch)
	}
	canonical, marker, err := rename.pendingMarker(ctx, stateDir, expected)
	if err != nil {
		return "", err
	}
	ops := operations{commitRename: &rename, approvedRecovery: approved}
	if err := recoverLoadedFileSet(ctx, canonical, marker, ops); err != nil {
		return "", err
	}
	return rename.ObserveSettled(ctx, canonical)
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

func (rename CommitRename) selection(ctx context.Context, stateDir string, expected []RecoveryTarget) (string, map[string]RecoveryTarget, error) {
	canonical, err := rename.canonicalStateDir(ctx, stateDir)
	if err != nil {
		return "", nil, err
	}
	if err := admitFileSetTargetCount(len(expected) + 1); err != nil {
		return "", nil, err
	}
	witness := RecoveryTarget{Path: rename.target.path, AfterHash: rename.image.Hash(), Write: true, CommitPoint: true}
	targets, err := canonicalRecoveryTargetsWithResolver(append(slices.Clone(expected), witness), func(path string) (string, error) {
		return mutation.CanonicalDirectoryEntryPathBounded(path, mutationfs.MaximumPhysicalPathDepth, rename.work)
	})
	if err != nil {
		return "", nil, err
	}
	for _, control := range targets {
		if control == witness {
			continue
		}
		if control.CommitPoint || pathsOverlap(control.Path, rename.parent) || pathsOverlap(control.Path, commitCleanupPath(canonical)) {
			return "", nil, fmt.Errorf("%w: control overlaps commit rename authority", ErrRecoveryIntentMismatch)
		}
	}
	return canonical, targets, nil
}

// Both preview and leased recovery require the complete private evidence set.
// Only a separately qualified terminal seal permits missing members.
func (rename CommitRename) pendingMarker(ctx context.Context, stateDir string, expected []RecoveryTarget) (_ string, _ transactionMarker, resultErr error) {
	canonical, targets, err := rename.selection(ctx, stateDir, expected)
	if err != nil {
		return "", transactionMarker{}, err
	}
	if err := observeCommitCleanupFence(ctx, canonical, mutationfs.MaximumPhysicalPathDepth, rename.work); err != nil {
		return "", transactionMarker{}, err
	}
	if err := rejectAbandonedFileSetResidueWithBudget(ctx, canonical, mutationfs.MaximumPhysicalPathDepth, rename.work); err != nil {
		return "", transactionMarker{}, err
	}

	root, err := rename.openCleanupRoot(ctx, canonical)
	if err != nil {
		return "", transactionMarker{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, root.root.Close()) }()
	marker, digests, err := root.readMarker(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return "", transactionMarker{}, fmt.Errorf("%w: selected local transaction is no longer pending: %w", ErrRecoveryIntentMismatch, err)
	}
	if err != nil {
		return "", transactionMarker{}, err
	}
	if err := matchFileSetIntent(marker, targets); err != nil {
		return "", transactionMarker{}, err
	}
	if _, err := root.inspectEntries(ctx, digests, false); err != nil {
		return "", transactionMarker{}, err
	}
	return canonical, marker, nil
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

func (rename CommitRename) move(ctx context.Context, to CommitPointPhase) error {
	_, err := rename.moveWithOutcome(ctx, to, storagecommit.Adapter{})
	return err
}

func (rename CommitRename) moveWithOutcome(ctx context.Context, to CommitPointPhase, filesystem mutationfs.RootedEntryCommitter) (mutationfs.CommitOutcome, error) {
	phase, identity, err := rename.observe(ctx)
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	if phase == to {
		if to == CommitPointBefore {
			return mutationfs.CommitOutcome{}, nil
		}
		return mutationfs.CommitOutcome{}, fmt.Errorf("%w: commit rename is already committed", ErrRecoveryIntentMismatch)
	}
	source, destination := rename.ready, rename.committed
	if to == CommitPointBefore {
		source, destination = destination, source
	}
	capability, err := rename.root.AcquireBounded(source, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	return filesystem.RenameRootedEntry(ctx, capability, destination.Relative().Path(), identity)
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

func (ops operations) renameFor(target targetMarker) *CommitRename {
	if ops.commitRename != nil && target.Path == ops.commitRename.target.path {
		return ops.commitRename
	}
	return nil
}

// confirmTerminalImages applies only to the retained-witness transaction.
func (ops operations) confirmTerminalImages(ctx context.Context, marker transactionMarker, phase CommitPointPhase) error {
	if ops.commitRename == nil {
		return nil
	}
	confirm := ops.confirmControlFile
	if confirm == nil {
		confirm = storagecommit.ConfirmRootedFilePersistence
	}

	for _, target := range marker.Targets {
		if ops.renameFor(target) != nil {
			continue
		}
		digest := target.Before.Hash
		if phase == CommitPointAfter && target.Write {
			digest = target.AfterHash
		}
		if err := requireControlImage(ctx, target.Path, digest, 0, ops.commitRename.work, confirm); err != nil {
			return fmt.Errorf("confirm terminal file-set control %q: %w", target.Path, err)
		}
	}
	return ops.commitRename.confirm(ctx, phase)
}
