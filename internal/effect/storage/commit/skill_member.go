package commit

import (
	"context"
	"io/fs"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func WriteRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, payload []byte, mode fs.FileMode, expected mutationfs.EntryIdentity) error {
	var request FileCommit
	var err error
	if expected == nil {
		request, err = NewRootedFileCreate(capability, payload, mode)
	} else {
		request, err = rootedFileReplacement(capability, payload, mode, expected)
	}
	if err != nil {
		_ = capability.Close()
		return err
	}
	request.noAncestorCreation = true
	return CommitFile(ctx, request)
}

func PrepareRootedSkillDirectory(ctx context.Context, capability rootedpath.CommitCapability, mode fs.FileMode) (mutationfs.PreparedRootedTree, error) {
	limits, err := mutationfs.NewTreeTraversalLimits(0, 0, 0)
	if err != nil {
		return nil, err
	}
	return prepareRootedSkillDirectory(ctx, capability, limits, func(writer mutationfs.RootedTreeWriter) error {
		return writer.SetRootMode(mode)
	})
}
