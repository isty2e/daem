package inventory

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
)

type SkillBlobs struct {
	root      *rootedpath.CapturedRoot
	authority rootedpath.Authority
	budget    rootedpath.PhysicalTraversalBudget
	fs        mutationfs.RootedReader
	files     map[string]mutationfs.EntryIdentity
}

func OpenSkillBlobs(ctx context.Context, source ActiveJournal, filesystem mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (*SkillBlobs, error) {
	r, ok := source.Record().Skill()
	if !ok {
		return nil, fmt.Errorf("published skill journal is unavailable")
	}
	return openSkillBlobs(ctx, source.OperationDir(), source.PhysicalAuthority(), r, filesystem, budget)
}

func openSkillBlobs(ctx context.Context, path string, witness ActiveJournalAuthority, journal record.Skill, filesystem mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (_ *SkillBlobs, retErr error) {
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(path, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, root.Close())
		}
	}()
	if err := ValidateActiveJournalRoot(ctx, filesystem, root, budget, witness); err != nil {
		return nil, err
	}
	authority, err := root.AuthorityBounded(budget)
	if err != nil {
		return nil, err
	}
	set := &SkillBlobs{root: root, authority: authority, budget: budget, fs: filesystem, files: make(map[string]mutationfs.EntryIdentity)}
	content, err := journal.Encode()
	if err != nil {
		return nil, err
	}
	file, err := set.acquire(record.FileName)
	if err != nil {
		return nil, err
	}
	digest, mode, _, readErr := commit.HashRootedSkillFile(ctx, file, int64(len(content)))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	if mode != record.Mode || fmt.Sprintf("sha256:%x", digest) != record.Fingerprint(content) {
		return nil, fmt.Errorf("skill journal record changed before reading its payloads")
	}
	blobs := journal.Blobs()
	if len(blobs) == 0 {
		return set, nil
	}
	capability, err := set.acquire(record.SkillBlobDirectory)
	if err != nil {
		return nil, err
	}
	defer capability.Close()
	snapshot, err := filesystem.SnapshotRootedDirectoryEntries(ctx, capability, len(blobs)+1)
	if err != nil {
		return nil, err
	}
	entries := snapshot.Entries()
	if err := capability.AdmitPhysicalWork(0, 2*len(entries)+1, 0); err != nil {
		return nil, err
	}
	if !snapshot.RootOwnedByInvoker() || snapshot.RootMode().Perm() != 0o700 || len(entries) != len(blobs) {
		return nil, fmt.Errorf("skill blob inventory differs from the record")
	}
	expected := make(map[string]record.SkillBlob, len(blobs))
	for _, blob := range blobs {
		expected[blob.Name] = blob
	}
	for _, entry := range entries {
		b, ok := expected[entry.Name()]
		if !ok || !entry.OwnedByInvoker() || entry.Kind() != mutationfs.EntryKindFile || entry.Mode().Perm() != record.Mode || entry.Size() != b.State.Size {
			return nil, fmt.Errorf("skill blob %q has unexpected metadata or size", entry.Name())
		}
		set.files[entry.Name()] = entry.Identity()
	}
	return set, nil
}

func (b *SkillBlobs) acquire(name string) (rootedpath.CommitCapability, error) {
	path, err := rootedpath.NewRelativeDestination(name)
	if err != nil {
		return nil, err
	}
	selected, err := b.authority.Bind(path)
	if err != nil {
		return nil, err
	}
	return b.root.AcquireBounded(selected, physicalwork.MaximumPhysicalPathDepth, b.budget)
}

func (b *SkillBlobs) Close() error { return b.root.Close() }

func (b *SkillBlobs) Copy(ctx context.Context, blob record.SkillBlob, out io.Writer) error {
	id, ok := b.files[blob.Name]
	if !ok {
		return fmt.Errorf("skill blob is not in the qualified journal inventory")
	}
	capability, err := b.acquire(record.SkillBlobDirectory + "/" + blob.Name)
	if err != nil {
		return err
	}
	defer capability.Close()
	if _, err := commit.QualifyRootedSkillMember(ctx, capability, id, false); err != nil {
		return err
	}
	hash := sha256.New()
	mode, current, err := commit.CopyRootedSkillFile(ctx, capability, blob.State.Size, io.MultiWriter(out, hash))
	if err != nil {
		return err
	}
	if !id.Equal(current) || mode.Perm() != record.Mode || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != blob.State.Digest {
		return fmt.Errorf("skill blob %q differs from the recorded image", blob.Name)
	}
	return nil
}

func (b *SkillBlobs) Verify(ctx context.Context, journal record.Skill) error {
	for _, blob := range journal.Blobs() {
		if err := b.Copy(ctx, blob, io.Discard); err != nil {
			return err
		}
	}
	return nil
}
