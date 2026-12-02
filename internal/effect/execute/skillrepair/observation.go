package skillrepair

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/supply/artifact"
)

var absent = record.SkillMemberState{Kind: record.SkillAbsent}

type binding struct {
	namespace   mutationnamespace.Namespace
	destination mutationnamespace.Destination
	filesystem  mutationfs.RootedReader
}

func (b binding) acquire(name string) (rootedpath.CommitCapability, error) {
	return b.namespace.AcquireMember(b.destination, name)
}

type observed struct {
	state record.SkillMemberState
	id    mutationfs.EntryIdentity
}

type listing struct {
	entries map[string]mutationfs.DirectoryEntrySnapshot
	aliases map[string]string
}

func (b binding) captureListing(ctx context.Context, name string, expected mutationfs.EntryIdentity, remaining int) (listing, error) {
	capability, err := b.acquire(name)
	if err != nil {
		return listing{}, err
	}
	defer capability.Close()
	// Request one extra entry to distinguish a bounded complete observation.
	snapshot, more, err := commit.SnapshotRootedDirectoryBatch(ctx, capability, remaining+1)
	if err != nil {
		return listing{}, err
	}
	entries := snapshot.Entries()
	if more || len(entries) > remaining {
		return listing{}, fmt.Errorf("skill topology exceeds the bounded directory evidence")
	}
	if !mutationfs.SameEntryObject(expected, snapshot.RootIdentity()) {
		return listing{}, fmt.Errorf("skill directory changed while observing %q", name)
	}
	if err := capability.AdmitPhysicalWork(0, 2*len(entries)+2, 0); err != nil {
		return listing{}, err
	}
	out := listing{entries: make(map[string]mutationfs.DirectoryEntrySnapshot, len(entries)), aliases: make(map[string]string, len(entries))}
	for _, e := range entries {
		out.entries[e.Name()] = e
		key := record.SkillMemberAliasKey(e.Name())
		if current, found := out.aliases[key]; found && current != e.Name() {
			out.aliases[key] = ""
		} else {
			out.aliases[key] = e.Name()
		}
	}
	return out, nil
}

func (b binding) observe(ctx context.Context, name string, parent listing, limit int64, filePayload bool) (observed, error) {
	memberName := path.Base(name)
	entry, listed := parent.entries[memberName]
	if other, found := parent.aliases[record.SkillMemberAliasKey(memberName)]; found && other != memberName {
		return observed{}, fmt.Errorf("unsafe skill member path alias at %q", name)
	}
	capability, err := b.acquire(name)
	if err != nil {
		return observed{}, err
	}
	defer capability.Close()
	if err := capability.AdmitPhysicalWork(0, 1, 0); err != nil {
		return observed{}, err
	}
	if name == "." {
		if err := commit.RequireRootedSkillRootName(ctx, capability, artifact.MaximumInstalledTreeEntries); err != nil {
			return observed{}, err
		}
	}
	identity, err := b.filesystem.CaptureRootedEntryIdentity(ctx, capability)
	if errors.Is(err, fs.ErrNotExist) && !listed {
		return observed{state: absent}, nil
	}
	if err != nil {
		return observed{}, err
	}
	if name != "." && parent.entries != nil && (!listed || !mutationfs.SameEntryObject(entry.Identity(), identity)) {
		return observed{}, fmt.Errorf("skill member %q does not match its rooted directory entry", name)
	}
	mode, err := commit.QualifyRootedSkillMember(ctx, capability, identity, false)
	if err != nil {
		return observed{}, err
	}
	if identity.Kind() == mutationfs.EntryKindDirectory {
		return observed{state: record.SkillMemberState{Kind: record.SkillDirectory, Mode: mode}, id: identity}, nil
	}
	if identity.Kind() != mutationfs.EntryKindFile {
		return observed{}, fmt.Errorf("unsafe skill member type at %q", name)
	}
	state := record.SkillMemberState{Kind: record.SkillFile, Mode: mode}
	if filePayload {
		size := entry.Size()
		if size < 0 || size > limit {
			return observed{}, fmt.Errorf("skill file %q exceeds recorded evidence", name)
		}
		digest, readMode, readIdentity, err := commit.HashRootedSkillFile(ctx, capability, size)
		if err != nil {
			return observed{}, err
		}
		if !identity.Equal(readIdentity) || mode != readMode.Perm() {
			return observed{}, fmt.Errorf("skill file %q changed while reading", name)
		}
		state.Size, state.Digest = size, fmt.Sprintf("sha256:%x", digest)
	}
	return observed{state: state, id: identity}, nil
}

func (b binding) hashFile(ctx context.Context, name string, size int64, expected observed) ([sha256.Size]byte, error) {
	capability, err := b.acquire(name)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer capability.Close()
	digest, mode, id, err := commit.HashRootedSkillFile(ctx, capability, size)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	if !expected.id.Equal(id) || expected.state.Mode != mode {
		return [sha256.Size]byte{}, fmt.Errorf("file identity changed during skill hashing")
	}
	return digest, nil
}

func (b binding) qualifyRemoval(ctx context.Context, name string, o observed) error {
	capability, err := b.acquire(name)
	if err != nil {
		return err
	}
	defer capability.Close()
	_, err = commit.QualifyRootedSkillMember(ctx, capability, o.id, true)
	return err
}

type observationSet struct {
	entries   map[string]observed
	listings  map[string]listing
	remaining int
}

func newObservationSet() *observationSet {
	return &observationSet{entries: make(map[string]observed), listings: make(map[string]listing), remaining: artifact.MaximumInstalledTreeEntries}
}

func (s *observationSet) observe(ctx context.Context, b binding, name string, limit int64, payload bool) (observed, error) {
	if value, ok := s.entries[name]; ok {
		return value, nil
	}
	var children listing
	if name != "." {
		parent := path.Dir(name)
		p, err := s.observe(ctx, b, parent, 0, false)
		if err != nil {
			return observed{}, err
		}
		if p.state.Kind != record.SkillDirectory {
			return observed{state: absent}, nil
		}
		children, err = loadListing(ctx, b, parent, p, s.listings, &s.remaining)
		if err != nil {
			return observed{}, err
		}
	}
	value, err := b.observe(ctx, name, children, limit, payload)
	if err == nil && (value.state.Kind != record.SkillFile || payload) {
		s.entries[name] = value
	}
	return value, err
}
