package fileset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

const (
	commitCleanupName         = "metadata-transaction-cleanup.json"
	commitCleanupVersion      = 1
	maximumCommitCleanupBytes = 2048
)

// CommitCleanup is an observed terminal cleanup seal, not authority to restore controls.
type CommitCleanup struct {
	phase       CommitPointPhase
	fingerprint string
}

func (cleanup CommitCleanup) Phase() CommitPointPhase { return cleanup.phase }

func (cleanup CommitCleanup) Fingerprint() string { return cleanup.fingerprint }

type commitCleanupSeal struct {
	Version int              `json:"version"`
	Witness string           `json:"witness"`
	Phase   CommitPointPhase `json:"phase"`
	commitEvidenceDigests
}

type commitEvidenceDigests struct {
	Marker  string   `json:"marker"`
	Backups []string `json:"backups"`
}

type commitCleanupRoot struct {
	root      *rootedpath.CapturedRoot
	authority rootedpath.Authority
	work      PhysicalWorkBudget
}

type commitCleanupFile struct {
	name     string
	identity storagecommit.EntryIdentity
	size     int64
}

type commitCleanupEntries struct {
	directory storagecommit.EntryIdentity
	exists    bool
	files     []commitCleanupFile // The marker, if present, follows the backups.
}

func commitCleanupPath(stateDir string) string {
	return filepath.Join(stateDir, commitCleanupName)
}

// Ordinary file-set paths recognize a well-formed seal as a fence without
// acquiring the selected witness's authority to clear it.
func observeCommitCleanupFence(ctx context.Context, stateDir string, depth int, work PhysicalWorkBudget) error {
	path := commitCleanupPath(stateDir)
	if err := admitFileSetFenceObservation(path, depth, work, 1, 0); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return wrapFileSetAccessUnprovable(fmt.Errorf("inspect file-set cleanup seal: %w", err))
	}
	if info.Mode() != transactionEvidenceMode {
		return wrapFileSetEvidenceInvalid(fmt.Errorf("file-set cleanup seal at %s is not a private regular file", path))
	}
	if err := admitFileSetFenceObservation(path, depth, work, 1, maximumCommitCleanupBytes); err != nil {
		return err
	}
	snapshot, err := storagecommit.ReadRegularFileSnapshotUpTo(ctx, path, maximumCommitCleanupBytes)
	if err != nil {
		return wrapFileSetEvidenceInvalid(err)
	}
	if snapshot.Mode() != transactionEvidenceMode {
		return wrapFileSetEvidenceInvalid(mutation.StaleSnapshotError{})
	}
	if _, err := decodeCommitCleanupSeal(snapshot.Content()); err != nil {
		return wrapFileSetEvidenceInvalid(err)
	}
	return fmt.Errorf("%w at %s", ErrInterruptedFileSetTransaction, path)
}

// InspectCleanup previews the selected witness's terminal file-set cleanup.
// A zero result means no seal exists; it does not establish a clear fence.
func (rename CommitRename) InspectCleanup(ctx context.Context, stateDir string) (CommitCleanup, error) {
	return rename.cleanup(ctx, stateDir, CommitCleanup{})
}

// RecoverCleanup continues the approved cleanup without reading or restoring
// any of the recorded target files.
func (rename CommitRename) RecoverCleanup(ctx context.Context, stateDir string, approved CommitCleanup) (CommitPointPhase, error) {
	if approved.Phase() == "" {
		return "", ErrRecoveryIntentMismatch
	}
	if _, err := rename.cleanup(ctx, stateDir, approved); err != nil {
		return "", err
	}
	return rename.ObserveSettled(ctx, stateDir)
}

func (rename CommitRename) cleanup(ctx context.Context, stateDir string, approved CommitCleanup) (_ CommitCleanup, resultErr error) {
	root, err := rename.openCleanupRoot(ctx, stateDir)
	if err != nil {
		return CommitCleanup{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, root.root.Close()) }()

	content, identity, err := root.read(ctx, commitCleanupName, maximumCommitCleanupBytes)
	if errors.Is(err, fs.ErrNotExist) && approved.Phase() == "" {
		return CommitCleanup{}, nil
	}
	if err != nil {
		return CommitCleanup{}, err
	}
	seal, err := decodeCommitCleanupSeal(content)
	if err != nil {
		return CommitCleanup{}, err
	}
	if seal.Witness != rename.image.Hash() {
		return CommitCleanup{}, fmt.Errorf("%w: cleanup seal belongs to another retained witness", ErrRecoveryIntentMismatch)
	}
	observation := CommitCleanup{phase: seal.Phase, fingerprint: hashBytes(content)}
	if approved.Phase() != "" && approved != observation {
		return CommitCleanup{}, mutation.StaleSnapshotError{}
	}
	if err := rejectAbandonedFileSetResidueWithBudget(ctx, root.authority.PhysicalRoot(), mutationfs.MaximumPhysicalPathDepth, rename.work); err != nil {
		return CommitCleanup{}, err
	}
	if phase, _, err := rename.observe(ctx); err != nil || phase != seal.Phase {
		return CommitCleanup{}, errors.Join(fmt.Errorf("%w: cleanup seal does not match the retained witness phase", ErrRecoveryIntentMismatch), err)
	}
	entries, err := root.inspectEntries(ctx, seal.commitEvidenceDigests, true)
	if err != nil {
		return CommitCleanup{}, err
	}
	if approved.Phase() != "" {
		capability, err := root.acquire(commitCleanupName)
		if err != nil {
			return CommitCleanup{}, err
		}
		err = errors.Join(storagecommit.ConfirmRootedFilePersistence(ctx, capability, identity), capability.Close())
		if err != nil {
			return CommitCleanup{}, err
		}
		file := commitCleanupFile{name: commitCleanupName, identity: identity, size: int64(len(content))}
		if err := root.clear(ctx, entries, file); err != nil {
			return CommitCleanup{}, err
		}
	}
	return observation, nil
}

func decodeCommitCleanupSeal(content []byte) (commitCleanupSeal, error) {
	invalid := fmt.Errorf("%w: invalid retained file-set cleanup seal", ErrRecoveryIntentMismatch)
	var seal commitCleanupSeal
	if err := json.Unmarshal(content, &seal); err != nil {
		return commitCleanupSeal{}, errors.Join(invalid, err)
	}
	canonical, err := json.Marshal(seal)
	if err != nil || !bytes.Equal(canonical, content) ||
		seal.Version != commitCleanupVersion || !isHash(seal.Witness) ||
		(seal.Phase != CommitPointBefore && seal.Phase != CommitPointAfter) ||
		!isHash(seal.Marker) || len(seal.Backups) == 0 || len(seal.Backups) > maximumFileSetTargets ||
		seal.Backups[len(seal.Backups)-1] != "" {
		return commitCleanupSeal{}, invalid
	}
	for _, digest := range seal.Backups {
		if digest != "" && !isHash(digest) {
			return commitCleanupSeal{}, invalid
		}
	}
	return seal, nil
}

func (ops operations) retireTerminalFileSet(ctx context.Context, stateDir string, marker transactionMarker, phase CommitPointPhase) error {
	if ops.commitRename == nil {
		return removeTransactionDir(ctx, stateDir)
	}
	return ops.commitRename.sealAndClear(ctx, stateDir, marker, phase)
}

func (rename CommitRename) sealAndClear(ctx context.Context, stateDir string, marker transactionMarker, phase CommitPointPhase) (resultErr error) {
	root, err := rename.openCleanupRoot(ctx, stateDir)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, root.root.Close()) }()

	entries, seal, err := rename.qualifyCleanupSeal(ctx, root, marker, phase)
	if err != nil {
		return err
	}
	file, err := root.publishSeal(ctx, seal)
	if err != nil {
		return err
	}
	return root.clear(ctx, entries, file)
}

// qualifyCleanupSeal accepts only the exact marker already used to settle
// the transaction and a complete inventory before any evidence is removed.
func (rename CommitRename) qualifyCleanupSeal(ctx context.Context, root commitCleanupRoot, marker transactionMarker, phase CommitPointPhase) (commitCleanupEntries, commitCleanupSeal, error) {
	observed, digests, err := root.readMarker(ctx)
	if err != nil || !slices.Equal(observed.Targets, marker.Targets) {
		return commitCleanupEntries{}, commitCleanupSeal{}, errors.Join(ErrRecoveryIntentMismatch, err)
	}
	entries, err := root.inspectEntries(ctx, digests, false)
	return entries, commitCleanupSeal{
		Version: commitCleanupVersion, Witness: rename.image.Hash(), Phase: phase, commitEvidenceDigests: digests,
	}, err
}

func (root commitCleanupRoot) readMarker(ctx context.Context) (transactionMarker, commitEvidenceDigests, error) {
	content, _, err := root.read(ctx, transactionDirName+"/"+transactionMarkerFile, maximumMarkerBytes)
	if err != nil {
		return transactionMarker{}, commitEvidenceDigests{}, err
	}
	path := markerPath(root.authority.PhysicalRoot())
	marker, err := decodeMarkerVersion(path, content, contractversion.MetadataTransaction, 0, nil)
	if err != nil {
		return transactionMarker{}, commitEvidenceDigests{}, err
	}
	digests := commitEvidenceDigests{Marker: hashBytes(content), Backups: make([]string, len(marker.Targets))}
	for index, target := range marker.Targets {
		digests.Backups[index] = target.Before.Hash
	}
	return marker, digests, nil
}

func (rename CommitRename) openCleanupRoot(ctx context.Context, stateDir string) (commitCleanupRoot, error) {
	canonical, err := rename.canonicalStateDir(ctx, stateDir)
	if err != nil {
		return commitCleanupRoot{}, err
	}
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(canonical, mutationfs.MaximumPhysicalPathDepth, rename.work)
	if err != nil {
		return commitCleanupRoot{}, err
	}
	authority, err := root.AuthorityBounded(rename.work)
	if err != nil {
		return commitCleanupRoot{}, errors.Join(err, root.Close())
	}
	return commitCleanupRoot{root: root, authority: authority, work: rename.work}, nil
}

func (root commitCleanupRoot) acquire(name string) (rootedpath.CommitCapability, error) {
	relative, err := rootedpath.NewRelativeDestination(name)
	if err != nil {
		return nil, err
	}
	destination, err := root.authority.Bind(relative)
	if err != nil {
		return nil, err
	}
	return root.root.AcquireBounded(destination, mutationfs.MaximumPhysicalPathDepth, root.work)
}

func (root commitCleanupRoot) read(ctx context.Context, name string, maximumBytes int64) ([]byte, storagecommit.EntryIdentity, error) {
	capability, err := root.acquire(name)
	if err != nil {
		return nil, storagecommit.EntryIdentity{}, err
	}
	content, mode, identity, err := storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, maximumBytes)
	if err := errors.Join(err, capability.Close()); err != nil {
		return nil, storagecommit.EntryIdentity{}, err
	}
	if mode != transactionEvidenceMode {
		return nil, storagecommit.EntryIdentity{}, fmt.Errorf("%w: wrong mode for file-set evidence", ErrRecoveryIntentMismatch)
	}
	return content, identity, nil
}

func (root commitCleanupRoot) publishSeal(ctx context.Context, seal commitCleanupSeal) (commitCleanupFile, error) {
	content, err := json.Marshal(seal)
	if err != nil {
		return commitCleanupFile{}, err
	}
	capability, err := root.acquire(commitCleanupName)
	if err != nil {
		return commitCleanupFile{}, err
	}
	request, err := storagecommit.NewRootedFileCreate(capability, content, transactionEvidenceMode)
	if err != nil {
		return commitCleanupFile{}, errors.Join(err, capability.Close())
	}
	if err := storagecommit.CommitFile(ctx, request); err != nil {
		return commitCleanupFile{}, err
	}
	observed, identity, err := root.read(ctx, commitCleanupName, maximumCommitCleanupBytes)
	if err == nil && !bytes.Equal(content, observed) {
		err = mutation.StaleSnapshotError{}
	}
	return commitCleanupFile{name: commitCleanupName, identity: identity, size: int64(len(content))}, err
}

func (root commitCleanupRoot) inspectEntries(ctx context.Context, digests commitEvidenceDigests, allowRemoved bool) (_ commitCleanupEntries, resultErr error) {
	path := transactionDir(root.authority.PhysicalRoot())
	if err := admitFileSetFenceObservation(path, mutationfs.MaximumPhysicalPathDepth, root.work, maximumFileSetTargets+1, 0); err != nil {
		return commitCleanupEntries{}, err
	}
	capability, err := root.acquire(transactionDirName)
	if err != nil {
		return commitCleanupEntries{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, capability.Close()) }()
	inventory, err := storagecommit.SnapshotRootedDirectoryEntries(ctx, capability, maximumFileSetTargets+1)
	if errors.Is(err, fs.ErrNotExist) && allowRemoved {
		if _, identityErr := storagecommit.CaptureRootedEntryIdentity(ctx, capability); errors.Is(identityErr, fs.ErrNotExist) {
			return commitCleanupEntries{}, nil
		}
	}
	if err != nil {
		return commitCleanupEntries{}, err
	}
	directory, ok := inventory.RootIdentity().(storagecommit.EntryIdentity)
	if !ok || inventory.RootMode() != 0o700 || !inventory.RootOwnedByInvoker() {
		return commitCleanupEntries{}, fmt.Errorf("%w: expected a private file-set evidence directory", ErrRecoveryIntentMismatch)
	}

	wanted := map[string]string{transactionMarkerFile: digests.Marker}
	for index, digest := range digests.Backups {
		if digest != "" {
			wanted[fmt.Sprintf("target-%03d.before", index)] = digest
		}
	}
	entries := inventory.Entries()
	if !allowRemoved && len(wanted) != len(entries) {
		return commitCleanupEntries{}, fmt.Errorf("%w: file-set evidence inventory differs from the marker", ErrRecoveryIntentMismatch)
	}
	qualified := commitCleanupEntries{directory: directory, exists: true, files: make([]commitCleanupFile, 0, len(entries))}
	var marker commitCleanupFile
	var stagedBeforeBytes int64
	for _, entry := range entries {
		digest, ok := wanted[entry.Name()]
		if !ok || entry.Kind() != mutationfs.EntryKindFile || !entry.OwnedByInvoker() || entry.Mode() != transactionEvidenceMode {
			return commitCleanupEntries{}, fmt.Errorf("%w: unexpected file-set evidence member %q", ErrRecoveryIntentMismatch, entry.Name())
		}
		maximumBytes := int64(maximumTargetBytes)
		if entry.Name() == transactionMarkerFile {
			maximumBytes = maximumMarkerBytes
		}
		name := transactionDirName + "/" + entry.Name()
		content, identity, err := root.read(ctx, name, maximumBytes)
		if err != nil {
			return commitCleanupEntries{}, err
		}
		if !identity.Equal(entry.Identity()) || hashBytes(content) != digest {
			return commitCleanupEntries{}, fmt.Errorf("%w: file-set evidence member %q differs", ErrRecoveryIntentMismatch, entry.Name())
		}
		file := commitCleanupFile{name: name, identity: identity, size: int64(len(content))}
		if entry.Name() == transactionMarkerFile {
			marker = file
		} else {
			if err := admitStagedBeforeImageBytes(stagedBeforeBytes, len(content)); err != nil {
				return commitCleanupEntries{}, err
			}
			stagedBeforeBytes += file.size
			qualified.files = append(qualified.files, file)
		}
	}
	if marker.name != "" {
		qualified.files = append(qualified.files, marker)
	}
	return qualified, nil
}

func (root commitCleanupRoot) clear(ctx context.Context, entries commitCleanupEntries, seal commitCleanupFile) error {
	for _, file := range entries.files {
		if err := root.remove(ctx, file); err != nil {
			return err
		}
	}
	if entries.exists {
		if err := root.removeEmptyDirectory(ctx, entries.directory); err != nil {
			return err
		}
	}
	// Persist directory absence even if an earlier attempt unlinked it but
	// did not finish syncing its parent.
	if err := root.confirmAbsent(ctx, transactionDirName); err != nil {
		return err
	}
	return root.remove(ctx, seal)
}

func (root commitCleanupRoot) remove(ctx context.Context, file commitCleanupFile) error {
	limits, err := mutationfs.NewTreeTraversalLimits(0, 0, file.size)
	if err != nil {
		return err
	}
	capability, err := root.acquire(file.name)
	if err != nil {
		return err
	}
	request, err := storagecommit.NewRootedEntryCleanup(capability, file.identity, limits)
	if err != nil {
		return errors.Join(err, capability.Close())
	}
	_, err = storagecommit.CommitRootedEntryCleanup(ctx, request)
	return err
}

func (root commitCleanupRoot) removeEmptyDirectory(ctx context.Context, observed storagecommit.EntryIdentity) (resultErr error) {
	capability, err := root.acquire(transactionDirName)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, capability.Close()) }()
	identity, err := storagecommit.CaptureRootedEntryIdentity(ctx, capability)
	if err != nil {
		return err
	}
	if !observed.SameObject(identity) {
		return mutation.StaleSnapshotError{}
	}
	request, err := storagecommit.NewRootedEmptyDirectoryCleanup(capability, identity)
	if err != nil {
		return err
	}
	_, err = storagecommit.CommitRootedEntryCleanup(ctx, request)
	return err
}

func (root commitCleanupRoot) confirmAbsent(ctx context.Context, name string) error {
	capability, err := root.acquire(name)
	if err != nil {
		return err
	}
	_, err = storagecommit.ConfirmRootedEntryAbsentWithOutcome(ctx, capability)
	return err
}
