//go:build windows

package commit

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func QualifyRootedSkillMember(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity, removal bool) (fs.FileMode, error) {
	anchor, err := openWindowsDestinationAnchor(ctx, capability, false)
	if err != nil {
		return 0, err
	}
	defer anchor.close()
	observed, err := openQualifiedWindowsSkillMember(ctx, anchor, expected, removal, false)
	if err != nil {
		return 0, err
	}
	return observed.mode, observed.close()
}

func openQualifiedWindowsSkillMember(ctx context.Context, anchor *windowsDestinationAnchor, expected mutationfs.EntryIdentity, removal, deleteAccess bool) (*windowsObservedEntry, error) {
	observed, err := openWindowsObservedEntry(ctx, anchor, true, false, deleteAccess)
	if err != nil {
		return nil, err
	}
	directory := observed.identity.kind == entryKindDirectory
	if !observed.identity.Equal(expected) || (!directory && (observed.identity.kind != entryKindRegular || observed.facts.standard.numberOfLinks != 1)) {
		return nil, errors.Join(fmt.Errorf("skill member is changed, linked or not of a supported kind"), observed.close())
	}
	if removal {
		if err := validateWindowsCanonicalEntryAttributes(observed.facts.attribute.attributes, directory); err != nil {
			return nil, errors.Join(err, observed.close())
		}
	}
	if err := anchor.revalidate(ctx); err != nil {
		return nil, errors.Join(err, observed.close())
	}
	return observed, nil
}

func RemoveRootedSkillMember(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity) error {
	return removeRootedSelectedEntry(ctx, capability, expected, nil)
}

func RemoveRootedSelectedFile(ctx context.Context, capability rootedpath.CommitCapability, expected, parent mutationfs.EntryIdentity) error {
	if expected == nil || expected.Kind() != mutationfs.EntryKindFile || parent == nil {
		return errors.Join(fmt.Errorf("selected file removal requires its file and parent witnesses"), capability.Close())
	}
	return removeRootedSelectedEntry(ctx, capability, expected, parent)
}

func removeRootedSelectedEntry(ctx context.Context, capability rootedpath.CommitCapability, expected, parent mutationfs.EntryIdentity) (result error) {
	defer func() { result = errors.Join(result, capability.Close()) }()
	anchor, err := openWindowsDestinationAnchor(ctx, capability, true)
	if err != nil {
		return err
	}
	defer anchor.close()
	if parent != nil && !parent.Equal(selectedWindowsParent(anchor)) {
		return fmt.Errorf("selected file parent changed before removal")
	}
	observed, err := openQualifiedWindowsSkillMember(ctx, anchor, expected, true, true)
	if err != nil {
		return err
	}
	defer observed.close()
	if err := requireWindowsNameMatches(anchor.parentDirectory(), anchor.name.String(), observed.facts.identity, false); err != nil {
		return err
	}
	if _, err := disposeWindowsByHandle(observed.handle.Handle(), false); err != nil {
		return err
	}
	if err := errors.Join(observed.close(), flushWindowsHandle(anchor.parentHandle(), windowsFlushPolicy{directory: true}), anchor.revalidate(ctx)); err != nil {
		return mutationfs.MarkEffectIndeterminate(err)
	}
	return nil
}

func prepareRootedSkillDirectory(ctx context.Context, capability rootedpath.CommitCapability, limits mutationfs.TreeTraversalLimits, populate func(mutationfs.RootedTreeWriter) error) (mutationfs.PreparedRootedTree, error) {
	return PrepareRootedTreeWithLimits(ctx, capability, limits, populate)
}

func RequireRootedSkillRootName(ctx context.Context, capability rootedpath.CommitCapability, maximumEntries int) error {
	anchor, err := openWindowsDestinationAnchor(ctx, capability, false)
	if err != nil {
		return err
	}
	defer anchor.close()
	observed, err := observeWindowsEntryAt(anchor.parentDirectory(), anchor.name.String())
	if err != nil {
		return err
	}
	if !observed.exists {
		return anchor.revalidate(ctx)
	}
	entries, err := enumerateWindowsDirectoryOnce(ctx, anchor.parentHandle(), maximumEntries)
	if err != nil {
		return err
	}
	if err := capability.AdmitPhysicalWork(0, len(entries)+1, 0); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.name == anchor.name.String() {
			return anchor.revalidate(ctx)
		}
	}
	return fmt.Errorf("skill root %q resolves through a different entry name", anchor.path)
}

// HashRootedSkillFile streams one bounded no-follow member digest without
// materializing a backup for an unchanged file.
func HashRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64) ([sha256.Size]byte, fs.FileMode, EntryIdentity, error) {
	h := sha256.New()
	mode, id, err := copyWindowsRegularFile(ctx, capability, limit, true, h)
	if err != nil {
		return [sha256.Size]byte{}, 0, EntryIdentity{}, err
	}
	return [sha256.Size]byte(h.Sum(nil)), mode, id, nil
}

func CopyRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64, sink io.Writer) (fs.FileMode, EntryIdentity, error) {
	return copyWindowsRegularFile(ctx, capability, limit, true, sink)
}

func RequireRootedSkillWritableParent(ctx context.Context, capability rootedpath.CommitCapability) error {
	anchor, err := openWindowsDestinationAnchor(ctx, capability, true)
	if err != nil {
		return err
	}
	defer anchor.close()
	return anchor.revalidate(ctx)
}

func ObserveRootedSkillGroup(context.Context, rootedpath.CommitCapability, mutationfs.EntryIdentity) (string, error) {
	return "", nil
}

func RootedSkillParentCreationGroup(context.Context, rootedpath.CommitCapability) (string, error) {
	return "", nil
}
func PlannedSkillChildGroup(parent string) string { return "" }
func requirePreparedSkillDirectoryGroup(_ mutationfs.PreparedRootedTree, group string) error {
	if group != "" {
		return fmt.Errorf("numeric creation group not supported for this host")
	}
	return nil
}

func selectedWindowsParent(anchor *windowsDestinationAnchor) EntryIdentity {
	return EntryIdentity{path: filepath.Dir(anchor.path), kind: entryKindDirectory, platform: platformIdentity{native: anchor.parentFacts.identity}}
}

func CaptureRootedSelectedFileParent(ctx context.Context, capability rootedpath.CommitCapability) (EntryIdentity, error) {
	if err := ctx.Err(); err != nil {
		return EntryIdentity{}, err
	}
	anchor, err := openWindowsDestinationAnchor(ctx, capability, false)
	if err != nil {
		return EntryIdentity{}, err
	}
	defer anchor.close()
	spelling, err := windowsHandlePathNative(anchor.parentHandle(), windowsVolumeNameDOS)
	if err != nil {
		return EntryIdentity{}, err
	}
	if normalizeWindowsFinalPathNative(spelling) != filepath.Dir(anchor.path) {
		return EntryIdentity{}, fmt.Errorf("selected parent spelling differs from its exact rooted path")
	}
	return selectedWindowsParent(anchor), anchor.revalidate(ctx)
}

func RequireRootedSelectedSpelling(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity) error {
	anchor, err := openWindowsDestinationAnchor(ctx, capability, false)
	if err != nil {
		return err
	}
	defer anchor.close()
	member, err := openWindowsObservedEntry(ctx, anchor, false, false, false)
	if err != nil {
		return err
	}
	defer member.close()
	if !member.identity.Equal(expected) {
		return fmt.Errorf("selected object changed before spelling verification")
	}
	actual, err := windowsHandlePathNative(member.handle.Handle(), windowsVolumeNameDOS)
	if err != nil {
		return err
	}
	if normalizeWindowsFinalPathNative(actual) != anchor.path {
		return fmt.Errorf("selected entry spelling differs from its exact rooted path")
	}
	return anchor.revalidate(ctx)
}
