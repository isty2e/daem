package managementrelease

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

type stateReleaseFixture struct {
	paths   Paths
	options Options
	input   journalrecord.ManagementReleaseInput
	images  map[string][]byte
	entry   *rootedpath.EntryAuthority
}

func newStateReleaseFixture(t *testing.T) stateReleaseFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, err)
	paths := Paths{State: filepath.Join(dir, "state.json"), RecoveryDir: filepath.Join(dir, "recovery")}
	requireNoError(t, os.Mkdir(paths.RecoveryDir, 0o700))
	owner, err := stateauthority.New(testNamespace(t, paths.State), filepath.Join(dir, "daem.toml"))
	requireNoError(t, err)
	work := physicalwork.NewCaptureBudget(nil)
	root, err := rootedpath.CaptureRootNoFollow(dir)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, root.Close()) })
	authority, err := root.AuthorityBounded(work)
	requireNoError(t, err)
	parent, err := authority.Provenance()
	requireNoError(t, err)
	before, after := []byte("  { \"version\": 1 }\n"), []byte("{\"version\":2}\n")
	requireNoError(t, os.WriteFile(paths.State, before, 0o600))
	input := journalrecord.ManagementReleaseInput{
		OperationID: "release-state", Owner: owner,
		Controls: []journalrecord.ReleaseControl{{
			Role: journalrecord.ReleaseState, Namespace: owner.StatefileAuthority(), BeforeMode: 0o600,
			BeforeSHA256: journalrecord.Fingerprint(before), AfterSHA256: journalrecord.Fingerprint(after),
		}},
		Storage: &journalrecord.StateStorage{Parent: parent, BeforeBytes: int64(len(before)), AfterBytes: int64(len(after))},
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(root, dir, filepath.Join(paths.RecoveryDir, input.OperationID), physicalwork.MaximumPhysicalPathDepth, work)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, entry.Close()) })
	return stateReleaseFixture{
		paths: paths, input: input, entry: entry, images: map[string][]byte{journalrecord.StateBeforeName: before, journalrecord.StateAfterName: after},
		options: Options{Filesystem: storagecommit.Adapter{}, Work: work, RequireControlsWritable: func(context.Context, []pathauthority.Exact) error { return nil }},
	}
}

func (fixture stateReleaseFixture) publish(t *testing.T) journalinventory.ActiveJournal {
	t.Helper()
	record, err := journalrecord.NewManagementRelease(fixture.input)
	requireNoError(t, err)
	source, err := captureManagementRelease(t.Context(), fixture.paths.RecoveryDir, record, fixture.images, fixture.entry, fixture.options.Filesystem, fixture.options.Work)
	requireNoError(t, err)
	return source
}

func TestManagementReleaseImageJournal(t *testing.T) {
	ctx := t.Context()
	f := newStateReleaseFixture(t)
	for _, size := range []int64{0, -1, journalrecord.MaximumReleaseStateBytes + 1} {
		storage := *f.input.Storage
		storage.BeforeBytes = size
		input := f.input
		input.Storage = &storage
		if _, err := journalrecord.NewManagementRelease(input); err == nil {
			t.Fatalf("accepted before image size %d", size)
		}
	}
	source := f.publish(t)
	work := f.options.Work
	for name, want := range f.images {
		requireFileBytes(t, filepath.Join(source.OperationDir(), name), want)
		if !bytes.Equal(source.StateImage(name), want) {
			t.Fatal("loaded the wrong State image")
		}
	}
	path := filepath.Join(source.OperationDir(), journalrecord.StateAfterName)
	reopen := func() error {
		_, _, err := journalinventory.ReopenManagementRelease(ctx, source, f.options.Filesystem, work)
		return err
	}
	requireNoError(t, os.Chmod(path, 0o644))
	if reopen() == nil {
		t.Fatal("accepted a non-private State image")
	}
	requireNoError(t, os.Chmod(path, 0o600))
	content := source.StateImage(journalrecord.StateAfterName)
	content[0] ^= 1
	requireNoError(t, os.WriteFile(path, content, 0o600))
	if reopen() == nil {
		t.Fatal("ignored a corrupt image for the other phase")
	}
	requireNoError(t, os.Remove(path))
	if reopen() == nil {
		t.Fatal("ignored a missing image for the other phase")
	}
	requireNoError(t, os.WriteFile(path, f.images[journalrecord.StateAfterName], 0o600))
	left := work.RemainingBytes()
	reloaded, err := journalinventory.LoadRoot(ctx, f.paths.RecoveryDir, journalinventory.ManagementReleaseOptions(f.options.Filesystem, work))
	requireNoError(t, err)
	if reloaded.Active() == nil {
		t.Fatal(reloaded.Decision().Detail())
	}
	source = *reloaded.Active()
	if left-work.RemainingBytes() < f.input.Storage.BeforeBytes+f.input.Storage.AfterBytes {
		t.Fatal("did not charge both recovery images")
	}

	requireNoError(t, work.AdmitRemovalDemands(recovery.RemovalDemandSet{}))
	retiring, err := recoveryoperation.PrepareManagementReleaseRetirement(ctx, source, f.options.Filesystem, work)
	requireNoError(t, err)
	defer retiring.Close()
	requireNoError(t, retiring.RetireSettled(ctx, fileset.CommitPointBefore))
	entries, err := os.ReadDir(f.paths.RecoveryDir)
	requireNoError(t, err)
	if len(entries) != 0 {
		t.Fatalf("left recovery images after retirement: %v", entries)
	}
}

type collidingStateCreate struct {
	mutationfs.Store
	path    string
	created os.FileInfo
}

func (store *collidingStateCreate) CreateRootedFile(ctx context.Context, capability rootedpath.CommitCapability, content []byte, mode fs.FileMode) error {
	if err := os.WriteFile(store.path, content, 0o600); err != nil {
		_ = capability.Close()
		return err
	}
	store.created, _ = os.Stat(store.path)
	return store.Store.CreateRootedFile(ctx, capability, content, mode)
}

func TestManagementReleaseRecreateDoesNotAdoptCollision(t *testing.T) {
	f := newStateReleaseFixture(t)
	source := f.publish(t)
	requireNoError(t, os.Remove(f.paths.State))
	store := &collidingStateCreate{Store: f.options.Filesystem, path: f.paths.State}
	f.options.Filesystem = store
	if err := recoverObservedRelease(t.Context(), source, f.paths, f.options); err == nil || store.created == nil {
		t.Fatalf("create collision was not refused: %v", err)
	}
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateBeforeName])
	f.options.Work = physicalwork.NewCaptureBudget(nil)
	requireNoError(t, recoverObservedRelease(t.Context(), source, f.paths, f.options))
	current, err := os.Stat(f.paths.State)
	requireNoError(t, err)
	if !os.SameFile(store.created, current) {
		t.Fatal("confirmation replaced a matching file")
	}
}
