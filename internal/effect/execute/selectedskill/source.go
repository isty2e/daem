package selectedskill

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
)

type sourceMember struct {
	kind   record.SkillMemberKind
	mode   fs.FileMode
	digest string
	size   int64
}

type sourceTree struct {
	members map[string]*sourceMember
	paths   []string
}

func readSource(ctx context.Context, view access.View, expected artifact.ExactIdentity) (*sourceTree, error) {
	tree := &sourceTree{members: make(map[string]*sourceMember), paths: []string{}}
	if err := copySkillSource(ctx, view, expected, tree); err != nil {
		return nil, err
	}
	return tree, nil
}

func copySkillSource(ctx context.Context, view access.View, expected artifact.ExactIdentity, sink access.TreeSink) error {
	if expected.Kind() != artifact.ArtifactKindDirectory {
		return fmt.Errorf("copied skill requires a directory artifact")
	}
	limit, err := access.NewTraversalLimit(artifact.MaximumInstalledTreeEntries+1, artifact.MaximumInstalledTreeBytes)
	if err != nil {
		return err
	}
	structure, err := access.NewTreeStructureLimit(artifact.MaximumInstalledTreeEntries, artifact.MaximumInstalledTreeDepth)
	if err != nil {
		return err
	}
	return view.CopyVerifiedWithLimits(ctx, expected, sink, limit, structure)
}

func (tree *sourceTree) BeginDirectory(name string, mode fs.FileMode) error {
	if name != "." {
		if err := record.ValidateSkillMemberPath(name); err != nil {
			return err
		}
		tree.paths = append(tree.paths, name+"/")
	}
	tree.members[name] = &sourceMember{kind: record.SkillDirectory, mode: mode.Perm()}
	return nil
}

func (*sourceTree) EndDirectory(string, fs.FileMode) error { return nil }

func (tree *sourceTree) OpenFile(name string, mode fs.FileMode, size int64) (io.WriteCloser, error) {
	if err := record.ValidateSkillMemberPath(name); err != nil {
		return nil, err
	}
	installedMode := fs.FileMode(0o600)
	if mode.Perm()&0o111 != 0 {
		installedMode = 0o700
	}
	member := &sourceMember{kind: record.SkillFile, mode: installedMode, size: size}
	tree.members[name] = member
	tree.paths = append(tree.paths, name)
	return memberDigest{Hash: sha256.New(), member: member}, nil
}

type memberDigest struct {
	hash.Hash
	member *sourceMember
}

func (d memberDigest) Close() error {
	d.member.digest = fmt.Sprintf("sha256:%x", d.Sum(nil))
	return nil
}
