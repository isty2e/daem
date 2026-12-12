package fileset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/contractversion"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

// FileSetInput names the exact files and private evidence root for one transaction.
type FileSetInput struct {
	StateDir string
	Targets  []FileTarget
}

type operations struct {
	writeFile          func(context.Context, string, []byte, os.FileMode) error
	commitRename       *CommitRename
	confirmControlFile confirmControlFile
	approvedRecovery   RecoveryDisposition
}

// FileSetAuthorityPath returns the stable evidence root a caller must lease before
// checking, recovering, or committing a transaction.
func FileSetAuthorityPath(stateDir string) (string, error) {
	canonical, err := canonicalStateDir(stateDir)
	if err != nil {
		return "", err
	}
	return transactionDir(canonical), nil
}

// CommitFileSet publishes all target after-images under recoverable evidence. The
// caller must hold the complete target and AuthorityPath mutation lease set.
func CommitFileSet(ctx context.Context, input FileSetInput) error {
	return commitWithOperations(ctx, input, operations{})
}

// CommitFileSet4 publishes a generation-4 static file set with the existing
// before-image and after-hash evidence grammar.
func CommitFileSet4(ctx context.Context, input FileSetInput) error {
	return commitWithOperationsVersion(
		ctx,
		input,
		operations{},
		contractversion.MetadataTransactionReference,
		false,
	)
}

// CommitFileSet4WithReference publishes a generation-4 file set retaining the
// constructor-owned after-image for its one commit-point target.
func CommitFileSet4WithReference(ctx context.Context, input FileSetInput) error {
	return commitWithOperationsVersion(
		ctx,
		input,
		operations{},
		contractversion.MetadataTransactionReference,
		true,
	)
}

// CommitFreshFileSet4WithReference refuses pending evidence instead of recovering
// and then starting another operation. The caller must hold the complete leases
// across the fence observation and publication, including StateDir authority.
func CommitFreshFileSet4WithReference(ctx context.Context, input FileSetInput) error {
	if ctx == nil {
		return fmt.Errorf("file-set transaction context is required")
	}
	budget := &fenceObservationBudget{}
	canonical, err := canonicalStateDirBounded(input.StateDir, mutationfs.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return err
	}
	if err := ObserveClearFenceAt4(ctx, canonical, mutationfs.MaximumPhysicalPathDepth, budget); err != nil {
		return err
	}
	return CommitFileSet4WithReference(ctx, input)
}

func commitWithOperations(ctx context.Context, input FileSetInput, ops operations) error {
	return commitWithOperationsVersion(ctx, input, ops, contractversion.MetadataTransaction, false)
}

func hasCommitPointTarget(targets []FileTarget) bool {
	for _, target := range targets {
		if target.commitPoint {
			return true
		}
	}
	return false
}

func commitWithOperationsVersion(
	ctx context.Context,
	input FileSetInput,
	ops operations,
	version int,
	retainReference bool,
) error {
	return commitWithOperationsIntentVersion(ctx, input, ops, version, retainReference, nil)
}

func commitWithOperationsIntentVersion(
	ctx context.Context,
	input FileSetInput,
	ops operations,
	version int,
	retainReference bool,
	expected map[string]RecoveryTarget,
) error {
	if ctx == nil {
		return fmt.Errorf("file-set transaction context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if expected != nil && version != contractversion.MetadataTransaction {
		return fmt.Errorf("containing file-set intent requires transaction version %d", contractversion.MetadataTransaction)
	}
	maximumPhysicalDepth := 0
	var physicalWorkBudget *fenceObservationBudget
	var stateDir string
	var err error
	if version == contractversion.MetadataTransactionReference {
		maximumPhysicalDepth = mutationfs.MaximumPhysicalPathDepth
		physicalWorkBudget = &fenceObservationBudget{}
		stateDir, err = canonicalStateDirBounded(input.StateDir, maximumPhysicalDepth, physicalWorkBudget)
	} else {
		stateDir, err = canonicalStateDir(input.StateDir)
	}
	if err != nil {
		return err
	}
	var targets []FileTarget
	if version == contractversion.MetadataTransactionReference {
		targets, err = canonicalTargetsBounded(input.Targets, maximumPhysicalDepth, physicalWorkBudget)
	} else {
		targets, err = canonicalTargets(input.Targets)
	}
	if err != nil {
		return err
	}
	if version != contractversion.MetadataTransaction && version != contractversion.MetadataTransactionReference {
		return fmt.Errorf("unsupported file-set transaction writer version %d", version)
	}
	if retainReference && version != contractversion.MetadataTransactionReference {
		return fmt.Errorf("reference evidence requires file-set transaction generation 4")
	}
	if retainReference && !hasCommitPointTarget(targets) {
		return fmt.Errorf("reference evidence requires exactly one commit-point target")
	}
	allowed := make([]string, 0, len(targets))
	for _, target := range targets {
		allowed = append(allowed, target.path)
	}
	var recoveryErr error
	if expected != nil {
		recoveryErr = ObserveClearFenceAt(ctx, stateDir, mutationfs.MaximumPhysicalPathDepth, &fenceObservationBudget{})
	} else if version == contractversion.MetadataTransactionReference {
		recoveryErr = recoverFileSet4WithBudget(
			ctx,
			stateDir,
			allowed,
			ops,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
	} else {
		recoveryErr = recoverWithOperationsVersion(ctx, stateDir, allowed, ops, version)
	}
	if recoveryErr != nil {
		return recoveryErr
	}
	marker, err := prepareMarkerIntentVersion(ctx, stateDir, targets, version, retainReference, expected)
	if err != nil {
		return err
	}
	activeMarkerPath := markerPath(stateDir)
	if err := ctx.Err(); err != nil {
		rollbackContext := context.WithoutCancel(ctx)
		if confirmErr := ops.confirmTerminalImages(rollbackContext, marker, CommitPointBefore); confirmErr != nil {
			return errors.Join(err, confirmErr)
		}
		if cleanupErr := ops.retireTerminalFileSet(rollbackContext, stateDir, marker, CommitPointBefore); cleanupErr != nil {
			return fmt.Errorf("%w; remove file-set transaction marker: %v", err, cleanupErr)
		}
		return err
	}

	for index, target := range targets {
		if !target.write {
			continue
		}
		if err := marker.Targets[index].publish(ctx, target.content, ops); err != nil {
			return rollbackFailure(ctx, TargetWriteError{Path: target.path, Err: err}, marker, stateDir, activeMarkerPath, ops)
		}
		if err := ctx.Err(); err != nil {
			return rollbackFailure(ctx, err, marker, stateDir, activeMarkerPath, ops)
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w; file-set after-images committed; transaction marker remains at %s", err, activeMarkerPath)
	}
	if err := ops.confirmTerminalImages(ctx, marker, CommitPointAfter); err != nil {
		return err
	}
	if err := ops.retireTerminalFileSet(ctx, stateDir, marker, CommitPointAfter); err != nil {
		return fmt.Errorf("remove file-set transaction marker: %w", err)
	}
	return nil
}

// RecoverFileSet restores or finalizes an interrupted transaction only when every
// persisted target belongs to the caller-supplied allowed path set. Success
// requires a clean fence: no published marker and no abandoned private
// file-set residue.
func RecoverFileSet(ctx context.Context, stateDir string, allowedPaths []string) error {
	canonical, err := canonicalStateDir(stateDir)
	if err != nil {
		return err
	}
	return recoverWithOperations(ctx, canonical, allowedPaths, operations{})
}

// RecoverFileSet4 recovers a generation-4 transaction for the complete exact
// target set. A reference artifact is evidence only; it does not expand that
// target authority.
func RecoverFileSet4(ctx context.Context, stateDir string, exactPaths []string) error {
	return recoverWithOperationsVersion(
		ctx,
		stateDir,
		exactPaths,
		operations{},
		contractversion.MetadataTransactionReference,
	)
}

func requireClearFileSetAtCanonicalPath(
	ctx context.Context,
	stateDir string,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	return requireClearFileSetAtCanonicalPathVersion(
		ctx,
		stateDir,
		maximumPhysicalDepth,
		physicalWorkBudget,
		contractversion.MetadataTransaction,
	)
}

func requireClearFileSetAtCanonicalPathVersion(
	ctx context.Context,
	stateDir string,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
	version int,
) error {
	if ctx == nil {
		return fmt.Errorf("file-set transaction context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := observeCommitCleanupFence(ctx, stateDir, maximumPhysicalDepth, physicalWorkBudget); err != nil {
		return err
	}
	evidencePath := transactionDir(stateDir)
	if err := admitFileSetFenceObservation(
		evidencePath,
		maximumPhysicalDepth,
		physicalWorkBudget,
		1,
		0,
	); err != nil {
		return err
	}
	info, err := os.Lstat(evidencePath)
	if errors.Is(err, os.ErrNotExist) {
		if version == contractversion.MetadataTransactionIntent {
			return ctx.Err()
		}
		return rejectAbandonedFileSetResidueWithBudget(
			ctx,
			stateDir,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
	}
	if err != nil {
		return wrapFileSetAccessUnprovable(fmt.Errorf("inspect file-set transaction evidence: %w", err))
	}
	if !info.IsDir() {
		return wrapFileSetEvidenceInvalid(fmt.Errorf(
			"file-set transaction evidence at %s is not a directory",
			evidencePath,
		))
	}
	activeMarkerPath := markerPath(stateDir)
	if version != contractversion.MetadataTransactionReference {
		if err := admitFileSetFenceObservation(
			activeMarkerPath,
			maximumPhysicalDepth,
			physicalWorkBudget,
			1,
			maximumMarkerBytes,
		); err != nil {
			return err
		}
	}
	var markerErr error
	if version == contractversion.MetadataTransactionReference {
		_, _, _, markerErr = loadMarker4WithBudget(
			ctx,
			activeMarkerPath,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
	} else if version == contractversion.MetadataTransactionIntent {
		markerErr = loadPublicationFenceMarker(ctx, activeMarkerPath)
	} else {
		_, markerErr = loadMarkerAtCanonicalPath(ctx, activeMarkerPath)
	}
	if markerErr != nil {
		if errors.Is(markerErr, errFileSetMarkerAbsent) {
			return wrapFileSetEvidenceInvalid(fmt.Errorf(
				"file-set transaction evidence at %s is incomplete: marker is missing",
				evidencePath,
			))
		}
		return wrapFileSetEvidenceInvalid(markerErr)
	}
	return fmt.Errorf("%w at %s", ErrInterruptedFileSetTransaction, activeMarkerPath)
}

func recoverWithOperations(
	ctx context.Context,
	stateDir string,
	allowedPaths []string,
	ops operations,
) error {
	return recoverWithOperationsVersion(ctx, stateDir, allowedPaths, ops, contractversion.MetadataTransaction)
}

func recoverWithOperationsVersion(
	ctx context.Context,
	stateDir string,
	allowedPaths []string,
	ops operations,
	version int,
) error {
	if ctx == nil {
		return fmt.Errorf("file-set transaction context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if version == contractversion.MetadataTransactionReference {
		maximumPhysicalDepth := mutationfs.MaximumPhysicalPathDepth
		physicalWorkBudget := &fenceObservationBudget{}
		canonical, err := canonicalStateDirBounded(stateDir, maximumPhysicalDepth, physicalWorkBudget)
		if err != nil {
			return err
		}
		return recoverFileSet4WithBudget(
			ctx,
			canonical,
			allowedPaths,
			ops,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
	}
	marker, err := loadPendingMarker(ctx, stateDir)
	if err != nil {
		if errors.Is(err, errFileSetMarkerAbsent) {
			return rejectAbandonedFileSetResidue(ctx, stateDir)
		}
		return err
	}
	allowed, err := canonicalAllowedPaths(allowedPaths)
	if err != nil {
		return err
	}
	for _, target := range marker.Targets {
		if _, ok := allowed[target.Path]; !ok {
			return RecoveryAuthorityError{Path: target.Path}
		}
	}
	return recoverLoadedFileSet(ctx, stateDir, marker, ops)
}

func recoverLoadedFileSet(ctx context.Context, stateDir string, marker transactionMarker, ops operations) error {
	classification, err := ops.classifyTargets(ctx, marker)
	if err != nil {
		return err
	}
	disposition := classification.disposition()
	if ops.approvedRecovery != "" && disposition != ops.approvedRecovery {
		return fmt.Errorf("%w: local recovery no longer matches %q; preview recovery again", ErrRecoveryIntentMismatch, ops.approvedRecovery)
	}

	var phase CommitPointPhase
	retireCtx := ctx
	switch disposition {
	case RecoveryFinalize:
		phase = CommitPointAfter
		if err := ops.confirmTerminalImages(ctx, marker, phase); err != nil {
			return err
		}
	case RecoveryRollback:
		phase = CommitPointBefore
		retireCtx = context.WithoutCancel(ctx)
		if err := restoreTransaction(retireCtx, marker, ops); err != nil {
			return fmt.Errorf("restore interrupted file-set transaction: %w", err)
		}
	default:
		return fmt.Errorf("interrupted file-set transaction at %s cannot be recovered automatically", markerPath(stateDir))
	}

	if err := ops.retireTerminalFileSet(retireCtx, stateDir, marker, phase); err != nil {
		return err
	}
	if ops.commitRename != nil {
		// CommitRename.Recover checks the entire fence with its shared budget in ObserveSettled.
		return nil
	}
	return rejectAbandonedFileSetResidue(ctx, stateDir)
}

func recoverFileSet4WithBudget(
	ctx context.Context,
	canonicalStateDir string,
	allowedPaths []string,
	ops operations,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	if ctx == nil {
		return fmt.Errorf("file-set transaction context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if maximumPhysicalDepth <= 0 || physicalWorkBudget == nil {
		return fmt.Errorf("generation-4 recovery requires a path depth and shared work budget")
	}
	if err := observeCommitCleanupFence(ctx, canonicalStateDir, maximumPhysicalDepth, physicalWorkBudget); err != nil {
		return err
	}
	marker, _, _, err := loadMarker4WithBudget(
		ctx,
		markerPath(canonicalStateDir),
		maximumPhysicalDepth,
		physicalWorkBudget,
	)
	if err != nil {
		if errors.Is(err, errFileSetMarkerAbsent) {
			return rejectAbandonedFileSetResidueWithBudget(ctx, canonicalStateDir, maximumPhysicalDepth, physicalWorkBudget)
		}
		return err
	}
	allowed, err := canonicalAllowedPathsBounded(allowedPaths, maximumPhysicalDepth, physicalWorkBudget)
	if err != nil {
		return err
	}
	if len(allowed) != len(marker.Targets) {
		return fmt.Errorf("interrupted file-set target set does not match this operation")
	}
	for _, target := range marker.Targets {
		if _, ok := allowed[target.Path]; !ok {
			return RecoveryAuthorityError{Path: target.Path}
		}
	}

	classification, err := classifyTargets(ctx, marker)
	if err != nil {
		return err
	}
	if classification.cleanAfter {
		if err := removeTransactionDir(ctx, canonicalStateDir); err != nil {
			return err
		}
		return rejectAbandonedFileSetResidueWithBudget(ctx, canonicalStateDir, maximumPhysicalDepth, physicalWorkBudget)
	}
	if classification.recoverable {
		if err := restoreTransactionWithBudget(
			context.WithoutCancel(ctx),
			marker,
			ops,
			maximumPhysicalDepth,
			physicalWorkBudget,
		); err != nil {
			return fmt.Errorf("restore interrupted file-set transaction: %w", err)
		}
		if err := removeTransactionDir(context.WithoutCancel(ctx), canonicalStateDir); err != nil {
			return err
		}
		return rejectAbandonedFileSetResidueWithBudget(
			context.WithoutCancel(ctx),
			canonicalStateDir,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
	}
	return fmt.Errorf("interrupted file-set transaction at %s cannot be recovered automatically", markerPath(canonicalStateDir))
}

type targetClassification struct {
	cleanAfter  bool
	recoverable bool
}

func (classification targetClassification) disposition() RecoveryDisposition {
	if classification.cleanAfter {
		return RecoveryFinalize
	}
	if classification.recoverable {
		return RecoveryRollback
	}
	return ""
}

func classifyTargets(ctx context.Context, marker transactionMarker) (targetClassification, error) {
	return (operations{}).classifyTargets(ctx, marker)
}

func (ops operations) classifyTargets(ctx context.Context, marker transactionMarker) (targetClassification, error) {
	result := targetClassification{cleanAfter: true, recoverable: true}
	for index, target := range marker.Targets {
		before, after, err := ops.targetPositions(ctx, target)
		if err != nil {
			return targetClassification{}, fmt.Errorf("inspect target[%d]: %w", index, err)
		}
		result.cleanAfter = result.cleanAfter && after
		result.recoverable = result.recoverable && (before || after)
	}
	return result, nil
}

func (ops operations) targetPositions(ctx context.Context, target targetMarker) (before, after bool, err error) {
	if rename := ops.renameFor(target); rename != nil {
		phase, _, err := rename.observe(ctx)
		return phase == CommitPointBefore, phase == CommitPointAfter, err
	}
	current, _, _, err := readPublicationTarget(ctx, target.Path, maximumTargetBytes)
	if err != nil {
		return false, false, err
	}
	before, after = target.positions(current.exists, current.hash)
	return before, after, nil
}

func restoreTransaction(ctx context.Context, marker transactionMarker, ops operations) error {
	if err := preflightRestorableBackups(ctx, marker); err != nil {
		return err
	}
	if err := restoreTargets(ctx, marker, ops, func(target targetMarker) ([]byte, error) {
		content, _, err := readTransactionFile(ctx, target.Before.BackupPath)
		if err == nil && hashBytes(content) != target.Before.Hash {
			return nil, fmt.Errorf("backup %q does not match recorded hash", target.Before.BackupPath)
		}
		return content, err
	}); err != nil {
		return err
	}
	return ops.confirmTerminalImages(ctx, marker, CommitPointBefore)
}

func restoreTransactionWithBudget(
	ctx context.Context,
	marker transactionMarker,
	ops operations,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	if err := preflightRestorableBackupsWithBudget(ctx, marker, maximumPhysicalDepth, physicalWorkBudget); err != nil {
		return err
	}
	var stagedBeforeBytes int64
	return restoreTargets(ctx, marker, ops, func(target targetMarker) ([]byte, error) {
		content, nextTotal, err := readEvidenceImageWithBudget(
			ctx,
			target.Before.BackupPath,
			fmt.Sprintf("target before-image %q", target.Path),
			stagedBeforeBytes,
			target.Before.Hash,
			-1,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
		if err == nil {
			stagedBeforeBytes = nextTotal
		}
		return content, err
	})
}

func preflightRestorableBackups(ctx context.Context, marker transactionMarker) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := admitFileSetTargetCount(len(marker.Targets)); err != nil {
		return err
	}
	var stagedBeforeBytes int64
	for _, target := range marker.Targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !target.Before.Exists {
			continue
		}
		content, _, err := readTransactionFile(ctx, target.Before.BackupPath)
		if err != nil {
			return fmt.Errorf("preflight backup %q: %w", target.Before.BackupPath, err)
		}
		if err := admitStagedBeforeImageBytes(stagedBeforeBytes, len(content)); err != nil {
			return err
		}
		if hash := hashBytes(content); hash != target.Before.Hash {
			return fmt.Errorf(
				"backup %q hash %q does not match marker hash %q",
				target.Before.BackupPath,
				hash,
				target.Before.Hash,
			)
		}
		stagedBeforeBytes += int64(len(content))
	}
	return nil
}

func preflightRestorableBackupsWithBudget(
	ctx context.Context,
	marker transactionMarker,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := admitFileSetTargetCount(len(marker.Targets)); err != nil {
		return err
	}
	if maximumPhysicalDepth <= 0 || physicalWorkBudget == nil {
		return fmt.Errorf("bounded backup preflight requires a path depth and shared work budget")
	}
	var stagedBeforeBytes int64
	for _, target := range marker.Targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !target.Before.Exists {
			continue
		}
		_, nextTotal, err := readEvidenceImageWithBudget(
			ctx,
			target.Before.BackupPath,
			fmt.Sprintf("target before-image %q", target.Path),
			stagedBeforeBytes,
			target.Before.Hash,
			-1,
			maximumPhysicalDepth,
			physicalWorkBudget,
		)
		if err != nil {
			return fmt.Errorf("preflight backup %q: %w", target.Before.BackupPath, err)
		}
		stagedBeforeBytes = nextTotal
	}
	return nil
}

func (target targetMarker) positions(exists bool, hash string) (before, after bool) {
	before = exists == target.Before.Exists && (!exists || hash == target.Before.Hash)
	if !target.Write {
		return before, before
	}
	return before, exists && hash == target.AfterHash
}

func (target targetMarker) publish(ctx context.Context, content []byte, ops operations) error {
	if rename := ops.renameFor(target); rename != nil {
		return rename.move(ctx, CommitPointAfter)
	}
	current, _, identity, err := readPublicationTarget(ctx, target.Path, maximumTargetBytes)
	if err != nil {
		return err
	}
	if before, _ := target.positions(current.exists, current.hash); !before {
		return fmt.Errorf("file-set target %q changed before its write", target.Path)
	}
	return ops.commit(ctx, target.Path, current, identity, content)
}

func (ops operations) commit(ctx context.Context, path string, current PublicationImage, identity storagecommit.EntryIdentity, content []byte) error {
	if ops.writeFile != nil {
		mode := newFileSetFileMode
		if current.exists {
			mode = current.mode
		}
		return ops.writeFile(ctx, path, content, mode)
	}
	return commitPublicationImage(ctx, path, current, identity, content, newFileSetFileMode)
}

func restoreTargets(ctx context.Context, marker transactionMarker, ops operations, readBackup func(targetMarker) ([]byte, error)) error {
	var failures []error
	for _, target := range marker.Targets {
		if rename := ops.renameFor(target); rename != nil {
			if err := rename.move(ctx, CommitPointBefore); err != nil {
				failures = append(failures, fmt.Errorf("restore commit point: %w", err))
			}
			continue
		}
		current, _, identity, err := readPublicationTarget(ctx, target.Path, maximumTargetBytes)
		if err == nil {
			before, after := target.positions(current.exists, current.hash)
			switch {
			case before:
				continue
			case !after:
				err = fmt.Errorf("target differs from both recorded states")
			case !target.Before.Exists:
				err = removeFile(ctx, target.Path, identity)
			default:
				var content []byte
				content, err = readBackup(target)
				if err == nil {
					err = ops.commit(ctx, target.Path, current, identity, content)
				}
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("restore %q: %w", target.Path, err))
		}
	}
	return errors.Join(failures...)
}

func rollbackFailure(
	ctx context.Context,
	primary error,
	marker transactionMarker,
	stateDir string,
	activeMarkerPath string,
	ops operations,
) error {
	rollbackContext := context.WithoutCancel(ctx)
	classification, classificationErr := ops.classifyTargets(rollbackContext, marker)
	if classificationErr != nil || !classification.recoverable {
		if classificationErr != nil {
			return fmt.Errorf("%w; rollback classification failed: %v; transaction marker remains at %s", primary, classificationErr, activeMarkerPath)
		}
		return fmt.Errorf("%w; rollback refused because a target is neither before nor after; transaction marker remains at %s", primary, activeMarkerPath)
	}
	if rollbackErr := restoreTransaction(rollbackContext, marker, ops); rollbackErr != nil {
		return fmt.Errorf("%w; rollback failed: %v; transaction marker remains at %s", primary, rollbackErr, activeMarkerPath)
	}
	if cleanupErr := ops.retireTerminalFileSet(rollbackContext, stateDir, marker, CommitPointBefore); cleanupErr != nil {
		return fmt.Errorf("%w; rolled back file set; remove transaction marker: %v", primary, cleanupErr)
	}
	return fmt.Errorf("%w; rolled back file set", primary)
}

func removeTransactionDir(ctx context.Context, stateDir string) error {
	path := transactionDir(stateDir)
	expected, err := storagecommit.CaptureEntryIdentity(ctx, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	request, err := storagecommit.NewLogicalRemoval(path, expected)
	if err != nil {
		return err
	}
	return storagecommit.CommitLogicalRemoval(ctx, request)
}

const (
	fileSetTemporaryPrefix        = ".daem-tmp-"
	fileSetTombstonePrefix        = ".daem-tombstone-"
	fileSetCleanupPrefix          = ".daem-cleanup-"
	fileSetLegacyStagePrefix      = ".metadata-stage-"
	maximumStateDirFenceEntries   = 4096
	maximumStateDirFenceNameBytes = 4096
	stateDirFenceEnumerationBatch = 64
)

// FileSetFenceKind is the closed semantic classification of generic file-set
// evidence at a StateDir.
type FileSetFenceKind string

// FileSetFenceObservation preserves whether the file-set axis was observed,
// whether that observation was classified, and its closed kind when known.
type FileSetFenceObservation struct {
	observed bool
	known    bool
	kind     FileSetFenceKind
}

// ObserveFileSetFence classifies one completed file-set observation. Nil is a
// known clear observation; unrelated non-nil errors remain observed unknown.
func ObserveFileSetFence(err error) FileSetFenceObservation {
	if err == nil {
		return FileSetFenceObservation{observed: true, known: true}
	}
	kind := FileSetFenceKindOf(err)
	return FileSetFenceObservation{
		observed: true,
		known:    kind != FileSetFenceClear,
		kind:     kind,
	}
}

// KnownFileSetFence constructs one explicitly observed closed classification.
func KnownFileSetFence(kind FileSetFenceKind) FileSetFenceObservation {
	return FileSetFenceObservation{observed: true, known: true, kind: kind}
}

// UnobservedFileSetFence reports an intentionally omitted file-set axis.
func UnobservedFileSetFence() FileSetFenceObservation { return FileSetFenceObservation{} }

// Observed reports whether the file-set axis participated in this fact.
func (observation FileSetFenceObservation) Observed() bool { return observation.observed }

// Known reports whether an observed file-set result has a closed classification.
func (observation FileSetFenceObservation) Known() bool {
	return observation.observed && observation.known
}

// Kind returns the closed classification. Unknown and unobserved observations
// return FileSetFenceClear and must be distinguished with Known and Observed.
func (observation FileSetFenceObservation) Kind() FileSetFenceKind { return observation.kind }

const (
	FileSetFenceClear                FileSetFenceKind = ""
	FileSetFencePublishedTransaction FileSetFenceKind = "published_transaction"
	FileSetFenceInvalidEvidence      FileSetFenceKind = "invalid_evidence"
	FileSetFenceAbandonedResidue     FileSetFenceKind = "abandoned_residue"
	FileSetFenceCensusLimit          FileSetFenceKind = "census_limit"
	FileSetFenceAccessUnprovable     FileSetFenceKind = "access_unprovable"
)

// ErrInterruptedFileSetTransaction reports one valid published marker whose
// transaction remains a continuing fence until its owning workflow recovers it.
var ErrInterruptedFileSetTransaction = errors.New("interrupted file-set transaction requires recovery")

// ErrFileSetEvidenceInvalid reports published evidence whose authority cannot
// be reconstructed safely enough for journal recovery to proceed.
var ErrFileSetEvidenceInvalid = errors.New("file-set transaction evidence is incomplete or invalid")

// ErrAbandonedFileSetResidue reports markerless file-set-class residue under the
// state directory. A name prefix is not deletion authority, so recovery cannot
// clear the fence.
var ErrAbandonedFileSetResidue = errors.New("abandoned file-set transaction residue remains")

// ErrFileSetFenceUnprovable is the compatibility parent for the distinct census
// and StateDir access/identity failures below.
var ErrFileSetFenceUnprovable = errors.New(
	"file-set fence cannot be proven clean; restore access to the state directory or preserve it for analysis; do not retry an interrupted write or delete reserved names by prefix",
)

// ErrFileSetFenceCensusLimit reports bounded census exhaustion after StateDir
// access and directory identity were established.
var ErrFileSetFenceCensusLimit = errors.New("file-set fence census limit exceeded")

// ErrFileSetAccessUnprovable reports that StateDir path identity or enumerable
// directory access could not be established.
var ErrFileSetAccessUnprovable = errors.New("file-set state directory access or identity cannot be proven")

type fileSetFenceError struct {
	kind     FileSetFenceKind
	sentinel error
	cause    error
}

func (err fileSetFenceError) Error() string {
	return fmt.Sprintf("%s: %v", err.sentinel, err.cause)
}

func (err fileSetFenceError) Unwrap() []error {
	return []error{ErrFileSetFenceUnprovable, err.sentinel, err.cause}
}

func wrapFileSetFenceError(kind FileSetFenceKind, sentinel error, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if FileSetFenceKindOf(err) == kind {
		return err
	}
	return fileSetFenceError{kind: kind, sentinel: sentinel, cause: err}
}

func wrapFileSetAccessUnprovable(err error) error {
	return wrapFileSetFenceError(FileSetFenceAccessUnprovable, ErrFileSetAccessUnprovable, err)
}

func wrapFileSetCensusLimit(err error) error {
	return wrapFileSetFenceError(FileSetFenceCensusLimit, ErrFileSetFenceCensusLimit, err)
}

func wrapFileSetEvidenceInvalid(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, ErrFileSetEvidenceInvalid) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrFileSetEvidenceInvalid, err)
}

// FileSetFenceKindOf returns the most specific closed file-set classification
// preserved by err. Nil and unrelated errors both return FileSetFenceClear.
func FileSetFenceKindOf(err error) FileSetFenceKind {
	if err == nil {
		return FileSetFenceClear
	}
	var classified fileSetFenceError
	if errors.As(err, &classified) {
		return classified.kind
	}
	switch {
	case errors.Is(err, ErrInterruptedFileSetTransaction):
		return FileSetFencePublishedTransaction
	case errors.Is(err, ErrFileSetEvidenceInvalid):
		return FileSetFenceInvalidEvidence
	case errors.Is(err, ErrAbandonedFileSetResidue):
		return FileSetFenceAbandonedResidue
	case errors.Is(err, ErrFileSetFenceCensusLimit):
		return FileSetFenceCensusLimit
	case errors.Is(err, ErrFileSetAccessUnprovable),
		errors.Is(err, ErrFileSetFenceUnprovable):
		return FileSetFenceAccessUnprovable
	default:
		return FileSetFenceClear
	}
}

type abandonedFileSetResidueError struct {
	paths []string
}

func (err abandonedFileSetResidueError) Error() string {
	if len(err.paths) == 1 {
		return fmt.Sprintf(
			"%s at %s; missing published marker is not a clean fence; current daem cannot remove reserved residue by name",
			ErrAbandonedFileSetResidue,
			err.paths[0],
		)
	}
	return fmt.Sprintf(
		"%s (%d entries, first %s); missing published marker is not a clean fence; current daem cannot remove reserved residue by name",
		ErrAbandonedFileSetResidue,
		len(err.paths),
		err.paths[0],
	)
}

func (err abandonedFileSetResidueError) Unwrap() error {
	return ErrAbandonedFileSetResidue
}

func rejectAbandonedFileSetResidue(ctx context.Context, stateDir string) error {
	return rejectAbandonedFileSetResidueWithBudget(
		ctx,
		stateDir,
		mutationfs.MaximumPhysicalPathDepth,
		&fenceObservationBudget{},
	)
}

func rejectAbandonedFileSetResidueWithBudget(
	ctx context.Context,
	stateDir string,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	residue, err := inspectAbandonedFileSetResidueLimitedWithBudget(
		ctx,
		stateDir,
		maximumStateDirFenceEntries,
		maximumPhysicalDepth,
		physicalWorkBudget,
	)
	if err != nil {
		return err
	}
	if len(residue) == 0 {
		return nil
	}
	return abandonedFileSetResidueError{paths: residue}
}

func inspectAbandonedFileSetResidueLimited(
	ctx context.Context,
	stateDir string,
	limit int,
) ([]string, error) {
	return inspectAbandonedFileSetResidueLimitedWithBudget(
		ctx,
		stateDir,
		limit,
		mutationfs.MaximumPhysicalPathDepth,
		&fenceObservationBudget{},
	)
}

func inspectAbandonedFileSetResidueLimitedWithBudget(
	ctx context.Context,
	stateDir string,
	limit int,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, fmt.Errorf("file-set state dir entry limit must be positive")
	}
	if physicalWorkBudget == nil {
		return nil, fmt.Errorf("file-set state dir physical work budget is required")
	}
	if err := admitFileSetFenceObservation(
		stateDir,
		maximumPhysicalDepth,
		physicalWorkBudget,
		1,
		0,
	); err != nil {
		return nil, err
	}
	info, err := os.Lstat(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return finishFileSetResidueInspection(ctx, nil)
	}
	if err != nil {
		return nil, wrapFileSetAccessUnprovable(fmt.Errorf("inspect file-set state dir: %w", err))
	}
	if !info.IsDir() {
		return nil, wrapFileSetAccessUnprovable(fmt.Errorf("file-set state dir %s is not a directory", stateDir))
	}
	if err := admitFileSetFenceObservation(
		stateDir,
		maximumPhysicalDepth,
		physicalWorkBudget,
		1,
		0,
	); err != nil {
		return nil, err
	}
	directory, err := os.Open(stateDir)
	if err != nil {
		return nil, wrapFileSetAccessUnprovable(fmt.Errorf("open file-set state dir: %w", err))
	}
	defer directory.Close()

	residue := make([]string, 0)
	seen := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, readErr := directory.Readdirnames(stateDirFenceEnumerationBatch)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(name) > maximumStateDirFenceNameBytes {
				return nil, wrapFileSetCensusLimit(fmt.Errorf(
					"file-set state dir entry name contains %d bytes, maximum %d",
					len(name),
					maximumStateDirFenceNameBytes,
				))
			}
			if err := admitFileSetFenceWork(
				physicalWorkBudget,
				fileSetPhysicalWork{entries: 1, bytes: int64(len(name))},
			); err != nil {
				return nil, err
			}
			seen++
			if seen > limit {
				return nil, wrapFileSetCensusLimit(fmt.Errorf(
					"file-set state dir %s exceeds %d entries; cannot prove the fence is clean",
					stateDir,
					limit,
				))
			}
			if name == transactionDirName || !fileSetPrivateName(name) {
				continue
			}
			path := filepath.Join(stateDir, name)
			if err := admitFileSetFenceObservation(
				path,
				maximumPhysicalDepth,
				physicalWorkBudget,
				1,
				0,
			); err != nil {
				return nil, err
			}
			entry, lstatErr := os.Lstat(path)
			if errors.Is(lstatErr, os.ErrNotExist) {
				continue
			}
			if lstatErr != nil {
				return nil, wrapFileSetAccessUnprovable(fmt.Errorf("inspect file-set state dir entry %s: %w", path, lstatErr))
			}
			if fileSetFenceResidue(name, entry.Mode()) {
				residue = append(residue, path)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return finishFileSetResidueInspection(ctx, residue)
			}
			return nil, wrapFileSetAccessUnprovable(fmt.Errorf("enumerate file-set state dir: %w", readErr))
		}
		if len(names) == 0 {
			return finishFileSetResidueInspection(ctx, residue)
		}
	}
}

func finishFileSetResidueInspection(ctx context.Context, residue []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.Sort(residue)
	return residue, nil
}

func admitFileSetFenceObservation(
	path string,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
	entries int,
	bytes int64,
) error {
	pathWork, err := fileSetAbsolutePathWork(path, maximumPhysicalDepth)
	if err != nil {
		return wrapFileSetAccessUnprovable(fmt.Errorf(
			"measure file-set fence path work: %w",
			err,
		))
	}
	return admitFileSetFenceWork(physicalWorkBudget, fileSetPhysicalWork{
		pathComponents: pathWork,
		entries:        entries,
		bytes:          bytes,
	})
}

func admitFileSetFenceWork(
	physicalWorkBudget PhysicalWorkBudget,
	work fileSetPhysicalWork,
) error {
	if physicalWorkBudget == nil {
		return fmt.Errorf("file-set state dir physical work budget is required")
	}
	if err := physicalWorkBudget.AdmitPhysicalWork(
		work.pathComponents,
		work.entries,
		work.bytes,
	); err != nil {
		return wrapFileSetAccessUnprovable(fmt.Errorf(
			"admit file-set fence physical work: %w",
			err,
		))
	}
	return nil
}

func maximumFileSetFenceCensusWork(
	stateDir string,
	maximumPhysicalDepth int,
) (fileSetPhysicalWork, error) {
	evidencePathWork, err := fileSetAbsolutePathWork(
		transactionDir(stateDir),
		maximumPhysicalDepth,
	)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	stateDirPathWork, err := fileSetAbsolutePathWork(stateDir, maximumPhysicalDepth)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	childPathWork, err := fileSetAbsolutePathWork(
		filepath.Join(stateDir, fileSetTemporaryPrefix+"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		maximumPhysicalDepth,
	)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	residuePathWork, err := fileSetWorkMultiply(
		childPathWork,
		maximumStateDirFenceEntries,
	)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	stateDirOpenWork, err := fileSetWorkMultiply(stateDirPathWork, 2)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	residuePathWork, err = fileSetWorkAdd(residuePathWork, stateDirOpenWork)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	residuePathWork, err = fileSetWorkAdd(residuePathWork, evidencePathWork)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	residueEntries, err := fileSetWorkAdd(
		maximumStateDirFenceEntries+1,
		maximumStateDirFenceEntries+3,
	)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	residueBytes := int64(maximumStateDirFenceEntries+1) * maximumStateDirFenceNameBytes

	markerPathWork, err := fileSetAbsolutePathWork(markerPath(stateDir), maximumPhysicalDepth)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	markerPathWork, err = fileSetWorkAdd(markerPathWork, evidencePathWork)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	marker := fileSetPhysicalWork{
		pathComponents: markerPathWork,
		entries:        2,
		bytes:          maximumMarkerBytes,
	}
	residue := fileSetPhysicalWork{
		pathComponents: residuePathWork,
		entries:        residueEntries,
		bytes:          residueBytes,
	}
	sealPathWork, err := fileSetAbsolutePathWork(commitCleanupPath(stateDir), maximumPhysicalDepth)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	totalPathWork, err := fileSetWorkAdd(max(marker.pathComponents, residue.pathComponents), sealPathWork)
	if err != nil {
		return fileSetPhysicalWork{}, err
	}
	return fileSetPhysicalWork{
		pathComponents: totalPathWork,
		entries:        max(marker.entries, residue.entries) + 1,
		bytes:          max(marker.bytes, residue.bytes),
	}, nil
}

func fileSetPrivateName(name string) bool {
	return strings.HasPrefix(name, fileSetTemporaryPrefix) ||
		strings.HasPrefix(name, fileSetTombstonePrefix) ||
		strings.HasPrefix(name, fileSetCleanupPrefix) ||
		strings.HasPrefix(name, fileSetLegacyStagePrefix)
}

func fileSetFenceResidue(name string, mode os.FileMode) bool {
	return fileSetPrivateName(name) && !mode.IsRegular()
}
