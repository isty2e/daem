package fileset

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

type confirmControlFile func(context.Context, rootedpath.CommitCapability, storagecommit.EntryIdentity) error

// RequireControlImage compares an independently qualified control file
// without following links or inferring a phase. An empty digest requires
// absence under the existing parent. A zero mode leaves permissions alone.
func RequireControlImage(ctx context.Context, path, digest string, mode fs.FileMode, work PhysicalWorkBudget) error {
	return requireControlImage(ctx, path, digest, mode, work, nil)
}

// A nil confirm only compares the image; otherwise its persistence is checked.
func requireControlImage(ctx context.Context, path, digest string, mode fs.FileMode, work PhysicalWorkBudget, confirm confirmControlFile) (resultErr error) {
	if ctx == nil || work == nil || path == "" {
		return fmt.Errorf("file-set image comparison requires context, selected path and work allocation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(path)
	depth := mutationfs.MaximumPhysicalPathDepth
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(parent, depth, work)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close(), ctx.Err()) }()
	entry, err := rootedpath.BindCanonicalSelectedEntryAuthorityBounded(root, parent, path, depth, work)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, entry.Close()) }()
	capability, err := entry.Acquire()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, capability.Close()) }()

	mismatch := fmt.Errorf("%w: selected file %q differs from its recorded image", ErrRecoveryIntentMismatch, path)
	if digest == "" {
		if err := work.AdmitPhysicalWork(0, 1, 0); err != nil {
			return err
		}
		_, err := storagecommit.CaptureRootedEntryIdentity(ctx, capability)
		if errors.Is(err, fs.ErrNotExist) {
			if confirm != nil {
				_, err := storagecommit.ConfirmRootedEntryAbsentWithOutcome(ctx, capability)
				return err
			}
			return capability.Validate()
		}
		return errors.Join(mismatch, err)
	}
	content, currentMode, identity, err := storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, maximumTargetBytes)
	if err != nil {
		return errors.Join(mismatch, err)
	}
	if hashBytes(content) != digest || mode != 0 && currentMode.Perm() != mode {
		return mismatch
	}
	if confirm != nil {
		return confirm(ctx, capability, identity)
	}
	return nil
}
