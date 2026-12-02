package selectedfile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
)

type binding struct {
	namespace   mutationnamespace.Namespace
	destination mutationnamespace.Destination
	store       mutationfs.RootedReader
}

type liveFile struct {
	image    record.SelectedFileImage
	identity mutationfs.EntryIdentity
}

type countedHash struct {
	hash.Hash
	size int64
}

func (h *countedHash) Write(p []byte) (int, error) {
	n, err := h.Hash.Write(p)
	h.size += int64(n)
	return n, err
}

func (b binding) observe(ctx context.Context, maximumBytes int64, displaced io.Writer) (liveFile, error) {
	capability, err := b.namespace.Acquire(b.destination)
	if err != nil {
		return liveFile{}, err
	}
	defer capability.Close()
	// A missing ancestor is not qualified leaf absence. A present entry's
	// native open spelling is checked without listing unrelated siblings.
	if _, err := commit.CaptureRootedSelectedFileParent(ctx, capability); err != nil {
		return liveFile{}, err
	}
	identity, err := b.store.CaptureRootedEntryIdentity(ctx, capability)
	if errors.Is(err, fs.ErrNotExist) {
		return liveFile{}, nil
	}
	if err != nil {
		return liveFile{}, err
	}
	if err := commit.RequireRootedSelectedSpelling(ctx, capability, identity); err != nil {
		return liveFile{}, err
	}
	if identity.Kind() != mutationfs.EntryKindFile {
		return liveFile{}, fmt.Errorf("selected output is not a regular file")
	}
	mode, err := commit.QualifyRootedSkillMember(ctx, capability, identity, false)
	if err != nil {
		return liveFile{}, err
	}
	group, err := commit.ObserveRootedSkillGroup(ctx, capability, identity)
	if err != nil {
		return liveFile{}, err
	}
	body := &countedHash{Hash: sha256.New()}
	var sink io.Writer = body
	if displaced != nil {
		sink = io.MultiWriter(body, displaced)
	}
	readMode, current, err := commit.CopyRootedSkillFile(ctx, capability, maximumBytes, sink)
	if err != nil {
		return liveFile{}, err
	}
	if !identity.Equal(current) || readMode != mode {
		return liveFile{}, fmt.Errorf("selected file changed during observation")
	}
	return liveFile{record.SelectedFileImage{Present: true, Mode: mode, Group: group, Size: body.size, Digest: fmt.Sprintf("sha256:%x", body.Sum(nil))}, identity}, nil
}

func (b binding) writableGroup(ctx context.Context) (string, error) {
	capability, err := b.namespace.Acquire(b.destination)
	if err != nil {
		return "", err
	}
	defer capability.Close()
	if err := commit.RequireRootedSkillWritableParent(ctx, capability); err != nil {
		return "", err
	}
	return commit.RootedSkillParentCreationGroup(ctx, capability)
}

func (b binding) observeParent(ctx context.Context) (rootedpath.AuthorityProvenance, error) {
	capability, err := b.namespace.Acquire(b.destination)
	if err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	defer capability.Close()
	identity, err := commit.CaptureRootedSelectedFileParent(ctx, capability)
	if err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	budget := b.namespace.MemberTraversalBudget()
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(filepath.Dir(b.destination.HostPath()), physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	defer root.Close()
	working, err := root.AcquireWorkingDirectoryBounded(budget)
	if err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	retained, err := b.store.CaptureWorkingDirectoryIdentity(ctx, working, budget)
	if err := errors.Join(err, working.Close()); err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	if !mutationfs.SameEntryObject(retained, identity) {
		return rootedpath.AuthorityProvenance{}, fmt.Errorf("selected file parent changed while binding its provenance")
	}
	authority, err := root.AuthorityBounded(budget)
	if err != nil {
		return rootedpath.AuthorityProvenance{}, err
	}
	return authority.Provenance()
}
