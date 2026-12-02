package skillrepair

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"slices"
	"strings"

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

type sourceTree map[string]*sourceMember

func readSource(ctx context.Context, view access.View, expected artifact.ExactIdentity) (sourceTree, error) {
	if expected.Kind() != artifact.ArtifactKindDirectory {
		return nil, fmt.Errorf("copied skill requires a directory artifact")
	}
	limit, err := access.NewTraversalLimit(artifact.MaximumInstalledTreeEntries+1, artifact.MaximumInstalledTreeBytes)
	if err != nil {
		return nil, err
	}
	structure, err := access.NewTreeStructureLimit(artifact.MaximumInstalledTreeEntries, artifact.MaximumInstalledTreeDepth)
	if err != nil {
		return nil, err
	}
	tree := make(sourceTree)
	if err := view.CopyVerifiedWithLimits(ctx, expected, tree, limit, structure); err != nil {
		return nil, err
	}
	return tree, nil
}

func (tree sourceTree) BeginDirectory(name string, mode fs.FileMode) error {
	if name != "." {
		if err := record.ValidateSkillMemberPath(name); err != nil {
			return err
		}
	}
	tree[name] = &sourceMember{kind: record.SkillDirectory, mode: mode.Perm()}
	return nil
}

func (sourceTree) EndDirectory(string, fs.FileMode) error { return nil }

func (tree sourceTree) OpenFile(name string, mode fs.FileMode, size int64) (io.WriteCloser, error) {
	if err := record.ValidateSkillMemberPath(name); err != nil {
		return nil, err
	}
	installedMode := fs.FileMode(0o600)
	if mode.Perm()&0o111 != 0 {
		installedMode = 0o700
	}
	member := &sourceMember{kind: record.SkillFile, mode: installedMode, size: size}
	tree[name] = member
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

func (tree sourceTree) membership() (artifact.TreeMembers, error) {
	entries := make([]string, 0, len(tree)-1)
	for name, member := range tree {
		if name == "." {
			continue
		}
		if member.kind == record.SkillDirectory {
			name += "/"
		}
		entries = append(entries, name)
	}
	slices.SortFunc(entries, func(a, b string) int {
		a, b = strings.TrimSuffix(a, "/"), strings.TrimSuffix(b, "/")
		for {
			left, an, am := strings.Cut(a, "/")
			right, bn, bm := strings.Cut(b, "/")
			if cmp := strings.Compare(left, right); cmp != 0 {
				return cmp
			}
			if !am || !bm {
				return strings.Compare(a, b)
			}
			a, b = an, bn
		}
	})
	return artifact.NewTreeMembers(entries)
}
