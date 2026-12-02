//go:build !darwin && !linux && !windows

package commit

import (
	"context"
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
