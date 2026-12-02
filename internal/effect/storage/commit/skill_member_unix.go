//go:build darwin || linux

package commit

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"golang.org/x/sys/unix"
)

// QualifyRootedSkillMember checks ordinary metadata for one selected object.
// Removal requires metadata that can be restored by member publication alone.
func QualifyRootedSkillMember(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity, removal bool) (fs.FileMode, error) {
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return 0, err
	}
	anchor, err := openReadParent(path, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return 0, err
	}
	identity, err := concreteEntryIdentity(expected)
	if err != nil {
		return 0, err
	}
	return qualifySkillMember(ctx, anchor, identity, removal)
}

func qualifySkillMember(ctx context.Context, anchor *anchoredParent, expected EntryIdentity, removal bool) (fs.FileMode, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if expected.kind != entryKindRegular && expected.kind != entryKindDirectory {
		return 0, fmt.Errorf("skill member is not a regular file or directory")
	}
	fd, stat, err := anchor.openExpected(anchor.base, anchor.path, expected)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	if err := anchor.capability.ValidateDirectoryHandle(uintptr(fd)); err != nil {
		return 0, err
	}
	if err := validateOwnedStat(anchor.path, &stat); err != nil {
		return 0, err
	}
	if stat.Mode&(unix.S_ISUID|unix.S_ISGID|unix.S_ISVTX) != 0 || (expected.kind == entryKindRegular && stat.Nlink != 1) {
		return 0, unsupported("skill member contains special permission bits or multiple links", nil)
	}
	if expected.kind == entryKindRegular || removal {
		metadata, err := capturePreservedMetadata(fd, &stat, anchor.path)
		if err != nil {
			return 0, err
		}
		if removal {
			var parent unix.Stat_t
			if err := unix.Fstat(anchor.parentFD(), &parent); err != nil {
				return 0, err
			}
			gid := skillCreateGroup(&parent)
			if stat.Gid != gid || len(metadata.xattrs) != 0 || len(metadata.selinuxLabel) != 0 || metadata.noDump {
				return 0, unsupported("removed skill member has metadata that cannot be restored", nil)
			}
		}
	}
	return fs.FileMode(stat.Mode).Perm(), anchor.verifyChain()
}

// RemoveRootedSkillMember unlinks exactly one guarded regular file or empty
// directory. In particular there is no recursive or tombstone fallback.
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
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return err
	}
	anchor, err := openCommitParent(path, capability, false)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return err
	}
	if parent != nil {
		actual, err := refreshOpenedIdentity(anchor.parentFD(), filepath.Dir(path))
		if err != nil {
			return err
		}
		if !parent.Equal(actual) {
			return fmt.Errorf("selected file parent changed before removal")
		}
	}
	identity, err := concreteEntryIdentity(expected)
	if err != nil {
		return err
	}
	if _, err := qualifySkillMember(ctx, anchor, identity, true); err != nil {
		return err
	}
	if _, _, err := anchor.requireExpected(anchor.base, path, identity); err != nil {
		return err
	}
	flags := 0
	if identity.kind == entryKindDirectory {
		flags = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(anchor.parentFD(), anchor.base, flags); err != nil {
		return err
	}
	if err := errors.Join(syncDirectory(anchor.parentFD()), anchor.verifyChain()); err != nil {
		return mutationfs.MarkEffectIndeterminate(err)
	}
	return nil
}

func prepareRootedSkillDirectory(ctx context.Context, capability rootedpath.CommitCapability, limits mutationfs.TreeTraversalLimits, populate func(mutationfs.RootedTreeWriter) error) (mutationfs.PreparedRootedTree, error) {
	return prepareRootedTreeWithLimits(ctx, capability, limits, populate, false)
}

// RequireRootedSkillRootName distinguishes an absent selected root from an
// unreachable parent or an existing entry reached through an alias spelling.
func RequireRootedSkillRootName(ctx context.Context, capability rootedpath.CommitCapability, maximumEntries int) error {
	name, err := rootedCapabilityPath(capability)
	if err != nil {
		return err
	}
	anchor, err := openReadParent(name, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return err
	}
	before, _, err := anchor.observe(anchor.base, name)
	if errors.Is(err, fs.ErrNotExist) {
		return anchor.verifyChain()
	}
	if err != nil {
		return err
	}
	names, more, err := readDirectoryNamePrefix(ctx, anchor.parentFD(), name, maximumEntries)
	if err != nil {
		return err
	}
	if err := capability.AdmitPhysicalWork(0, len(names)+1, 0); err != nil {
		return err
	}
	for _, actual := range names {
		if actual == anchor.base {
			_, _, err := anchor.requireExpected(anchor.base, name, before)
			return err
		}
	}
	if more {
		return fmt.Errorf("cannot establish exact skill root spelling within directory bound")
	}
	return fmt.Errorf("skill root %q resolves through a different entry name", name)
}

// HashRootedSkillFile streams one bounded no-follow member digest without
// materializing a backup for an unchanged file.
func HashRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64) ([sha256.Size]byte, fs.FileMode, EntryIdentity, error) {
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return [sha256.Size]byte{}, 0, EntryIdentity{}, err
	}
	h := sha256.New()
	mode, id, err := copyRegularFileSnapshotWithin(ctx, path, capability, &limit, faultPlan{}, true, h)
	if err != nil {
		return [sha256.Size]byte{}, 0, EntryIdentity{}, err
	}
	return [sha256.Size]byte(h.Sum(nil)), mode, id, nil
}

func CopyRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64, sink io.Writer) (fs.FileMode, EntryIdentity, error) {
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return 0, EntryIdentity{}, err
	}
	return copyRegularFileSnapshotWithin(ctx, path, capability, &limit, faultPlan{}, true, sink)
}

func RequireRootedSkillWritableParent(ctx context.Context, capability rootedpath.CommitCapability) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := rootedCapabilityPath(capability)
	if err != nil {
		return err
	}
	anchor, err := openReadParent(name, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return err
	}
	if err := unix.Faccessat(anchor.parentFD(), ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return err
	}
	return anchor.verifyChain()
}

func formatSkillGID(gid uint32) string { return "gid:" + strconv.FormatUint(uint64(gid), 10) }

func ObserveRootedSkillGroup(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, err := rootedCapabilityPath(capability)
	if err != nil {
		return "", err
	}
	anchor, err := openReadParent(name, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return "", err
	}
	identity, err := concreteEntryIdentity(expected)
	if err != nil {
		return "", err
	}
	_, stat, err := anchor.requireExpected(anchor.base, name, identity)
	if err != nil {
		return "", err
	}
	return formatSkillGID(stat.Gid), anchor.verifyChain()
}

func RootedSkillParentCreationGroup(ctx context.Context, capability rootedpath.CommitCapability) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, err := rootedCapabilityPath(capability)
	if err != nil {
		return "", err
	}
	anchor, err := openReadParent(name, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return "", err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(anchor.parentFD(), &stat); err != nil {
		return "", err
	}
	return formatSkillGID(skillCreateGroup(&stat)), anchor.verifyChain()
}

func requirePreparedSkillDirectoryGroup(value mutationfs.PreparedRootedTree, group string) error {
	prepared, ok := value.(*PreparedRootedTree)
	if !ok {
		return fmt.Errorf("staged skill directory authority is unavailable")
	}
	prepared.mu.Lock()
	defer prepared.mu.Unlock()
	var stat unix.Stat_t
	if err := unix.Fstat(prepared.stageFD, &stat); err != nil {
		return err
	}
	if formatSkillGID(stat.Gid) != group {
		return fmt.Errorf("staged skill directory did not reconstruct the recorded group")
	}
	return nil
}

func CaptureRootedSelectedFileParent(ctx context.Context, capability rootedpath.CommitCapability) (EntryIdentity, error) {
	if err := ctx.Err(); err != nil {
		return EntryIdentity{}, err
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return EntryIdentity{}, err
	}
	anchor, err := openReadParent(path, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return EntryIdentity{}, err
	}
	spelling, err := selectedOpenedPath(anchor.parentFD())
	if err != nil {
		return EntryIdentity{}, err
	}
	if spelling != filepath.Dir(path) {
		return EntryIdentity{}, fmt.Errorf("selected parent spelling differs from its exact rooted path")
	}
	observed, err := refreshOpenedIdentity(anchor.parentFD(), filepath.Dir(path))
	if err != nil {
		return EntryIdentity{}, err
	}
	return observed, anchor.verifyChain()
}

func RequireRootedSelectedSpelling(ctx context.Context, capability rootedpath.CommitCapability, expected mutationfs.EntryIdentity) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return err
	}
	anchor, err := openReadParent(path, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return err
	}
	id, err := concreteEntryIdentity(expected)
	if err != nil {
		return err
	}
	fd, _, err := anchor.openExpected(anchor.base, path, id)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	observed, err := selectedOpenedPath(fd)
	if err != nil {
		return err
	}
	if observed != path {
		return fmt.Errorf("selected entry spelling differs from its exact rooted path")
	}
	return anchor.verifyChain()
}
