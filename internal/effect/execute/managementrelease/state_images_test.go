package managementrelease

import (
	"bytes"
	"context"
	"errors"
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
	source, err := captureManagementRelease(t.Context(), fixture.paths.RecoveryDir, record, fixture.images, fixture.entry, fixture.options.Filesystem, fixture.options.Work, new(Progress))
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

type interruptStateReplacement struct {
	mutationfs.Store
	cause error
}

func (store interruptStateReplacement) ReplaceRootedFileWithOutcome(ctx context.Context, capability rootedpath.CommitCapability, content []byte, mode fs.FileMode, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	outcome, err := store.Store.ReplaceRootedFileWithOutcome(ctx, capability, content, mode, expected)
	return outcome, errors.Join(err, store.cause)
}

type loseCommittedState struct {
	mutationfs.Store
	state string
}

func (store loseCommittedState) ReadRegularFileSnapshotUpTo(ctx context.Context, path string, limit int64) (mutationfs.RegularFileSnapshot, error) {
	file, err := store.Store.ReadRegularFileSnapshotUpTo(ctx, path, limit)
	if err == nil && filepath.Base(path) == journalrecord.ReleaseCommittedName {
		err = os.Remove(store.state)
	}
	return file, err
}

func (f stateReleaseFixture) execute(t *testing.T, filesystem mutationfs.Store) (Progress, error) {
	t.Helper()
	record, err := journalrecord.NewManagementRelease(f.input)
	requireNoError(t, err)
	request := FreshRelease{Record: record, Paths: f.paths, JournalEntry: f.entry, Images: f.images}
	f.options.Filesystem = filesystem
	return ExecuteFresh(t.Context(), request, f.options)
}

func (f stateReleaseFixture) resume(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	f.options.Work = physicalwork.NewCaptureBudget(nil)
	inventory, err := journalinventory.LoadRoot(ctx, f.paths.RecoveryDir, journalinventory.ManagementReleaseOptions(f.options.Filesystem, f.options.Work))
	requireNoError(t, err)
	if inventory.Active() == nil {
		t.Fatal("interrupted replacement left no active release")
	}
	requireNoError(t, recoverObservedRelease(ctx, *inventory.Active(), f.paths, f.options))
}

type interruptWitness struct {
	mutationfs.Store
	changed bool
	outcome mutationfs.CommitOutcome
	cause   error
}

func (store interruptWitness) RenameRootedEntry(ctx context.Context, capability rootedpath.CommitCapability, name string, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	if name != journalrecord.ReleaseCommittedName {
		return store.Store.RenameRootedEntry(ctx, capability, name, expected)
	}
	if !store.changed {
		return store.outcome, errors.Join(store.cause, capability.Close())
	}
	if _, err := store.Store.RenameRootedEntry(ctx, capability, name, expected); err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	return store.outcome, store.cause
}

func TestManagementReleaseWitnessReply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed bool
		reply   mutationfs.CommitOutcomeState
	}{
		{"refused", false, mutationfs.CommitOutcomeUncommitted},
		{"lost before rename", false, mutationfs.CommitOutcomeIndeterminate},
		{"lost after rename", true, mutationfs.CommitOutcomeIndeterminate},
		{"error after rename", true, mutationfs.CommitOutcomeComplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCarrierReleaseFixture(t)
			before, err := os.ReadFile(f.paths.CarrierRegistry)
			requireNoError(t, err)
			outcome, err := mutationfs.NewCommitOutcome(tc.reply, nil)
			requireNoError(t, err)
			interrupted := errors.New("interrupted witness publication")
			progress, err := f.execute(t, interruptWitness{f.options.Filesystem, tc.changed, outcome, interrupted})
			if !errors.Is(err, interrupted) || progress.Journal.State() != mutationfs.CommitOutcomeComplete ||
				progress.Witness.State() != tc.reply || progress.Settled() || progress.Retired() {
				t.Fatalf("unexpected witness evidence: %+v, %v", progress, err)
			}
			requireFileBytes(t, f.paths.CarrierRegistry, before)

			f.resume(t)
			if tc.changed {
				requireFileBytes(t, f.paths.State, f.images[journalrecord.StateAfterName])
				requireNoCarrierClaims(t, f.paths.CarrierRegistry)
			} else {
				requireFileBytes(t, f.paths.State, f.images[journalrecord.StateBeforeName])
				requireFileBytes(t, f.paths.CarrierRegistry, before)
			}
		})
	}
}

func TestManagementReleaseInterruptedBeforeWitness(t *testing.T) {
	f := newCarrierReleaseFixture(t)
	original, err := os.ReadFile(f.paths.CarrierRegistry)
	requireNoError(t, err)
	interrupted := errors.New("stop after replacing State")
	fault := interruptStateReplacement{Store: f.options.Filesystem, cause: interrupted}
	progress, err := f.execute(t, fault)
	if !errors.Is(err, interrupted) {
		t.Fatalf("failed to reach State replacement: %v", err)
	}
	if progress.State.State() != mutationfs.CommitOutcomeComplete || progress.Witness.State() != "" || progress.Settled() {
		t.Fatalf("unexpected evidence after State replacement: %+v", progress)
	}
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateAfterName])
	requireFileBytes(t, f.paths.CarrierRegistry, original)

	f.resume(t)
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateBeforeName])
	requireFileBytes(t, f.paths.CarrierRegistry, original)
}

func TestManagementReleaseStateLostAfterWitness(t *testing.T) {
	f := newCarrierReleaseFixture(t)
	original, err := os.ReadFile(f.paths.CarrierRegistry)
	requireNoError(t, err)
	fault := loseCommittedState{Store: f.options.Filesystem, state: f.paths.State}
	if _, err := f.execute(t, fault); err == nil {
		t.Fatal("fresh release continued after losing State")
	}
	if _, err := os.Lstat(f.paths.State); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected missing State before recovery: %v", err)
	}
	requireFileBytes(t, f.paths.CarrierRegistry, original)

	f.resume(t)
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateAfterName])
	requireNoCarrierClaims(t, f.paths.CarrierRegistry)
}

func TestManagementReleaseRetainsExistingState(t *testing.T) {
	f := newCarrierReleaseFixture(t)
	f.input.Controls[0].AfterSHA256 = ""
	f.input.Storage.AfterBytes = 0
	delete(f.images, journalrecord.StateAfterName)
	before, err := os.Stat(f.paths.State)
	requireNoError(t, err)

	progress, err := f.execute(t, f.options.Filesystem)
	requireNoError(t, err)
	if !progress.Settled() || !progress.Retired() || progress.State.State() != "" {
		t.Fatalf("unexpected registry-only progress: %+v", progress)
	}
	after, err := os.Stat(f.paths.State)
	requireNoError(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("registry-only release replaced retained State")
	}
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateBeforeName])
	requireNoCarrierClaims(t, f.paths.CarrierRegistry)
}

func TestManagementReleaseRequiresCapacityBeforePublication(t *testing.T) {
	f := newStateReleaseFixture(t)
	// Enough space for these small files, but not for the retirement envelope.
	work := f.options.Work
	requireNoError(t, work.AdmitPhysicalWork(0, 0, work.RemainingBytes()-journalrecord.MaximumBytes))
	if _, err := f.execute(t, f.options.Filesystem); err == nil {
		t.Fatal("started a release without capacity to retire it")
	}
	requireFileBytes(t, f.paths.State, f.images[journalrecord.StateBeforeName])
	entries, err := os.ReadDir(f.paths.RecoveryDir)
	requireNoError(t, err)
	if len(entries) != 0 {
		t.Fatal("insufficient capacity left a journal needing recovery")
	}
}
