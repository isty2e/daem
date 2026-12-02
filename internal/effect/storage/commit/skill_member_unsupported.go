//go:build !darwin && !linux && !windows

package commit

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func QualifyRootedSkillMember(context.Context, rootedpath.CommitCapability, mutationfs.EntryIdentity, bool) (fs.FileMode, error) {
	return 0, unsupported("rooted skill member qualification", nil)
}

func RemoveRootedSkillMember(_ context.Context, capability rootedpath.CommitCapability, _ mutationfs.EntryIdentity) error {
	_ = capability.Close()
	return unsupported("rooted skill member removal", nil)
}

func prepareRootedSkillDirectory(ctx context.Context, capability rootedpath.CommitCapability, limits mutationfs.TreeTraversalLimits, populate func(mutationfs.RootedTreeWriter) error) (mutationfs.PreparedRootedTree, error) {
	return PrepareRootedTreeWithLimits(ctx, capability, limits, populate)
}

func RequireRootedSkillRootName(context.Context, rootedpath.CommitCapability, int) error {
	return unsupported("rooted skill member qualification", nil)
}

// HashRootedSkillFile streams one bounded no-follow member digest without
// materializing a backup for an unchanged file.
func HashRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64) ([sha256.Size]byte, fs.FileMode, EntryIdentity, error) {
	return [sha256.Size]byte{}, 0, EntryIdentity{}, unsupported("rooted skill member hashing", nil)
}

func CopyRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, limit int64, sink io.Writer) (fs.FileMode, EntryIdentity, error) {
	return 0, EntryIdentity{}, unsupported("rooted skill member reading", nil)
}

func RequireRootedSkillWritableParent(ctx context.Context, capability rootedpath.CommitCapability) error {
	return unsupported("rooted skill parent write qualification", nil)
}

func ObserveRootedSkillGroup(context.Context, rootedpath.CommitCapability, mutationfs.EntryIdentity) (string, error) {
	return "", unsupported("rooted skill group qualification", nil)
}

func RootedSkillParentCreationGroup(context.Context, rootedpath.CommitCapability) (string, error) {
	return "", unsupported("rooted skill group qualification", nil)
}
func PlannedSkillChildGroup(parent string) string { return "" }
func requirePreparedSkillDirectoryGroup(_ mutationfs.PreparedRootedTree, group string) error {
	if group != "" {
		return fmt.Errorf("numeric creation group not supported for this host")
	}
	return nil
}
