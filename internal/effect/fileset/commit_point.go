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
)

const newFileSetFileMode fs.FileMode = 0o600

type CommitPointPhase string

const (
	CommitPointBefore CommitPointPhase = "before"
	CommitPointAfter  CommitPointPhase = "after"
)

type commitPointBudget interface {
	PhysicalWorkBudget
	RemainingBytes() int64
}

// ObserveSettledIntentCommitPoint checks the clear file-set fence and compares
// the containing intent's selected commit-point entry to its exact images.
// The caller retains the StateDir and target leases and qualifies the intent
// and the entry independently of the file-set marker. If Before is absent,
// the capability must be rooted at the entry's already-qualified parent.
func ObserveSettledIntentCommitPoint(
	ctx context.Context,
	stateDir string,
	target RecoveryTarget,
	capability rootedpath.CommitCapability,
	filesystem mutationfs.RootedReader,
	budget commitPointBudget,
) (CommitPointPhase, error) {
	if ctx == nil || capability == nil || filesystem == nil || budget == nil {
		return "", fmt.Errorf("commit-point observation requires context, selected entry authority, filesystem and budget")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := target.validateImages(); err != nil {
		return "", err
	}
	if !target.CommitPoint || !isPublicationHash(target.AfterHash) ||
		target.BeforeExists && (!isPublicationHash(target.BeforeHash) || target.BeforeHash == target.AfterHash) {
		return "", fmt.Errorf("%w: commit point requires distinguishable exact images", ErrRecoveryIntentMismatch)
	}
	path, err := capability.Destination().LexicalPath()
	if err != nil {
		return "", err
	}
	if path != target.Path {
		return "", fmt.Errorf("%w: commit-point capability selects a different entry", ErrRecoveryIntentMismatch)
	}
	if !target.BeforeExists && capability.Destination().Root().PhysicalRoot() != filepath.Dir(path) {
		return "", fmt.Errorf("an absent commit point requires its immediate parent authority")
	}
	evidencePath := transactionDir(stateDir)
	if path == evidencePath || strings.HasPrefix(path, evidencePath+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: commit point overlaps the disposable file-set evidence", ErrRecoveryIntentMismatch)
	}
	if err := ObserveClearFenceAt(ctx, stateDir, mutationfs.MaximumPhysicalPathDepth, budget); err != nil {
		return "", err
	}

	maximum := min(maximumTargetBytes, budget.RemainingBytes())
	if maximum <= 0 {
		return "", fmt.Errorf("commit-point observation exceeds its byte allocation")
	}
	content, mode, _, readErr := filesystem.ReadRootedRegularFileUpTo(ctx, capability, maximum)
	charged := int64(len(content))
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		charged = maximum
	}
	if err := errors.Join(budget.AdmitPhysicalWork(0, 1, charged), ctx.Err()); err != nil {
		return "", errors.Join(readErr, err)
	}
	if !target.BeforeExists && errors.Is(readErr, fs.ErrNotExist) {
		return observeAbsentCommitPoint(ctx, capability, filesystem, budget)
	}
	if readErr != nil {
		return "", fmt.Errorf("read exact file-set commit point: %w", readErr)
	}

	digest := hashBytes(content)
	if target.BeforeExists && digest == target.BeforeHash && mode.Perm() == target.BeforeMode {
		return CommitPointBefore, nil
	}
	afterMode := newFileSetFileMode
	if target.BeforeExists {
		afterMode = target.BeforeMode
	}
	if digest == target.AfterHash && mode.Perm() == afterMode {
		return CommitPointAfter, nil
	}
	return "", fmt.Errorf("%w: commit-point entry differs from both exact images", ErrRecoveryIntentMismatch)
}

func observeAbsentCommitPoint(
	ctx context.Context,
	capability rootedpath.CommitCapability,
	filesystem mutationfs.RootedReader,
	budget commitPointBudget,
) (CommitPointPhase, error) {
	if err := budget.AdmitPhysicalWork(0, 1, 0); err != nil {
		return "", err
	}
	_, err := filesystem.CaptureRootedEntryIdentity(ctx, capability)
	if !errors.Is(err, fs.ErrNotExist) {
		return "", errors.Join(fmt.Errorf("commit-point entry absence could not be confirmed"), err)
	}
	if err := errors.Join(capability.Validate(), ctx.Err()); err != nil {
		return "", err
	}
	return CommitPointBefore, nil
}
