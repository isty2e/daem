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

type SelectedPayloads struct {
	root      *rootedpath.CapturedRoot
	authority rootedpath.Authority
	budget    rootedpath.PhysicalTraversalBudget
	fs        mutationfs.RootedReader
	files     map[string]mutationfs.EntryIdentity
	verified  bool
}

type SkillBlobs struct{ images *SelectedPayloads }

func OpenSkillBlobs(ctx context.Context, source ActiveJournal, filesystem mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (*SkillBlobs, error) {
	if _, ok := source.Record().Skill(); !ok {
		return nil, fmt.Errorf("published skill journal is unavailable")
	}
	images, err := OpenSelectedPayloads(ctx, source, filesystem, budget)
	if err != nil {
		return nil, err
	}
	return &SkillBlobs{images}, nil
}

func (b *SkillBlobs) Copy(ctx context.Context, blob record.SkillBlob, out io.Writer) error {
	return b.images.Copy(ctx, record.SelectedPayload{Name: blob.Name, Size: blob.State.Size, Digest: blob.State.Digest}, out)
}

func (b *SkillBlobs) Verify(ctx context.Context, journal record.Skill) error {
	return b.images.Verify(ctx, journal)
}
func (b *SkillBlobs) Close() error { return b.images.Close() }

func OpenSelectedPayloads(ctx context.Context, source ActiveJournal, filesystem mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (*SelectedPayloads, error) {
	r, ok := source.Record().SelectedPayloadRecord()
	if !ok {
		return nil, fmt.Errorf("published selected payload journal is unavailable")
	}
	images, err := openSelectedPayloads(ctx, source.OperationDir(), source.PhysicalAuthority(), r, filesystem, budget)
	if err != nil {
		return nil, err
	}
	if source.selectedPayloads != nil {
		for name, identity := range images.files {
			expected := source.selectedPayloads[name]
			if expected == nil || !expected.Equal(identity) {
				return nil, errors.Join(fmt.Errorf("selected journal image changed since qualification"), images.Close())
			}
		}
		images.verified = true
	}
	return images, nil
}

// VerifySelectedPayloads attaches process-local exact image identities only
// after checking the recorded digests. Reopening still checks the complete
// namespace, and Copy verifies the individual bytes again at point of use.
func (source ActiveJournal) VerifySelectedPayloads(ctx context.Context, fs mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (ActiveJournal, error) {
	value, ok := source.Record().SelectedPayloadRecord()
	if !ok {
		return ActiveJournal{}, fmt.Errorf("selected image journal is unavailable")
	}
	images, err := OpenSelectedPayloads(ctx, source, fs, budget)
	if err != nil {
		return ActiveJournal{}, err
	}
	if err := errors.Join(images.Verify(ctx, value), images.Close()); err != nil {
		return ActiveJournal{}, err
	}
	source.selectedPayloads = images.files
	return source, nil
}

func openSelectedPayloads(ctx context.Context, path string, witness ActiveJournalAuthority, journal record.SelectedPayloadRecord, filesystem mutationfs.RootedReader, budget rootedpath.PhysicalTraversalBudget) (_ *SelectedPayloads, retErr error) {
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
	set := &SelectedPayloads{root: root, authority: authority, budget: budget, fs: filesystem, files: make(map[string]mutationfs.EntryIdentity)}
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
	blobs := journal.Payloads()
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
	expected := make(map[string]record.SelectedPayload, len(blobs))
	for _, blob := range blobs {
		expected[blob.Name] = blob
	}
	for _, entry := range entries {
		b, ok := expected[entry.Name()]
		if !ok || !entry.OwnedByInvoker() || entry.Kind() != mutationfs.EntryKindFile || entry.Mode().Perm() != record.Mode || entry.Size() != b.Size {
			return nil, fmt.Errorf("skill blob %q has unexpected metadata or size", entry.Name())
		}
		set.files[entry.Name()] = entry.Identity()
	}
	return set, nil
}

func (b *SelectedPayloads) acquire(name string) (rootedpath.CommitCapability, error) {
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

func (b *SelectedPayloads) Close() error { return b.root.Close() }

func (b *SelectedPayloads) Copy(ctx context.Context, blob record.SelectedPayload, out io.Writer) error {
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
	mode, current, err := commit.CopyRootedSkillFile(ctx, capability, blob.Size, io.MultiWriter(out, hash))
	if err != nil {
		return err
	}
	if !id.Equal(current) || mode.Perm() != record.Mode || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != blob.Digest {
		return fmt.Errorf("skill blob %q differs from the recorded image", blob.Name)
	}
	return nil
}

func (b *SelectedPayloads) Verify(ctx context.Context, journal record.SelectedPayloadRecord) error {
	if b.verified {
		return nil
	}
	for _, blob := range journal.Payloads() {
		if err := b.Copy(ctx, blob, io.Discard); err != nil {
			return err
		}
	}
	return nil
}
