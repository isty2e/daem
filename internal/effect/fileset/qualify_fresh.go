package fileset

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

// QualifyFreshControls checks the exact local targets of a containing
// operation before it publishes any evidence. The caller holds the target
// and state-directory leases. The file-set writer must still revalidate.
func QualifyFreshControls(ctx context.Context, stateDir string, proposed []FileTarget, expected []RecoveryTarget, work PhysicalWorkBudget) error {
	if ctx == nil || work == nil {
		return fmt.Errorf("fresh file-set qualification requires context and work allocation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	depth := mutationfs.MaximumPhysicalPathDepth
	canonical, err := canonicalStateDirBounded(stateDir, depth, work)
	if err != nil {
		return err
	}
	if err := ObserveClearFenceAt(ctx, canonical, depth, work); err != nil {
		return err
	}
	if len(proposed) != len(expected) {
		return fmt.Errorf("%w: proposed control set differs", ErrRecoveryIntentMismatch)
	}
	if len(expected) == 0 {
		return ctx.Err()
	}
	canonicalize := func(path string) (string, error) {
		return mutation.CanonicalDirectoryEntryPathBounded(path, depth, work)
	}
	targets, err := canonicalTargetsWithResolver(proposed, canonicalize)
	if err != nil {
		return err
	}
	wants, err := canonicalRecoveryTargetsWithResolver(expected, canonicalize)
	if err != nil {
		return err
	}

	for _, target := range targets {
		want, selected := wants[target.path]
		if !selected || target.commitPoint || want.CommitPoint || pathsOverlap(target.path, transactionDir(canonical)) ||
			target.write != want.Write || target.write && hashBytes(target.content) != want.AfterHash {
			return fmt.Errorf("%w: proposed control file %q differs from the selected intent", ErrRecoveryIntentMismatch, target.path)
		}
	}
	for _, target := range targets {
		want := wants[target.path]
		if err := RequireControlImage(ctx, target.path, want.BeforeHash, want.BeforeMode, work); err != nil {
			return err
		}
	}
	return ctx.Err()
}
