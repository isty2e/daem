//go:build darwin || linux

package recover

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type skillRecoveryFixture struct {
	listingWork int
	input       PlanInput
	paths       daempaths.Paths
	host        string
	active      journalinventory.ActiveJournal
	before      durable.Snapshot
	after       durable.Snapshot
	record      journalrecord.Skill
}

func prepareSkillRecoveryFixture(t *testing.T, identicalState bool, large ...bool) skillRecoveryFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	input := PlanInput{ManifestPath: filepath.Join(root, "daem.toml")}
	paths, err := daempaths.Resolve(input.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{paths.StateDir, paths.RecoveryDir} {
		if err := os.MkdirAll(name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	logical, err := output.NewDestination(output.RootProject, ".agents/skills/format")
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(root, logical.RelativePath())
	if err := os.MkdirAll(host, 0o700); err != nil {
		t.Fatal(err)
	}
	id, err := entity.New(entity.KindSkill, "format")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, "skill.project.agents")
	if err != nil {
		t.Fatal(err)
	}
	members, err := artifact.NewTreeMembers([]string{"SKILL.md", "guide"})
	if err != nil {
		t.Fatal(err)
	}
	makeState := func(payload string) durable.Snapshot {
		owned, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, logical, artifact.InstalledFileHash([]byte(payload)), realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
		if err != nil {
			t.Fatal(err)
		}
		owned, err = owned.WithTreeMembers(members)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{owned}})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	before, after := makeState("installed baseline"), makeState("new baseline")
	if identicalState {
		after = before
	}
	writeRecoverTestStatefile(t, paths.StatefilePath, before)
	budget := physicalwork.NewCaptureBudget(nil)
	captured, err := rootedpath.CaptureRootBounded(root, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer captured.Close()
	sourcePath := filepath.Join(root, "desired-skill")
	if err := os.Mkdir(sourcePath, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range members.Entries() {
		writeRecoverTestFile(t, filepath.Join(host, name), []byte("displaced "+name))
		writeRecoverTestFile(t, filepath.Join(sourcePath, name), []byte("locked "+name))
	}
	if len(large) > 0 && large[0] {
		for _, base := range []string{host, sourcePath} {
			if err := os.Truncate(filepath.Join(base, "guide"), 49<<20); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeRecoverTestFile(t, filepath.Join(host, "cache"), []byte("initial extra"))
	view, err := access.OpenNoFollowView(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := view.Hash(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	identity, err := artifact.NewExactIdentity("fixture:skill", "", artifact.ArtifactKindDirectory, hash)
	if err != nil {
		t.Fatal(err)
	}
	phase, err := physicalwork.NewTraversalPhase(budget)
	if err != nil {
		t.Fatal(err)
	}
	space, err := mutationnamespace.New(func(output.Destination, rootedpath.PhysicalTraversalBudget) (string, error) { return host, nil }, phase)
	if err != nil {
		t.Fatal(err)
	}
	defer space.Close()
	if err := space.BindProject(captured, nil); err != nil {
		t.Fatal(err)
	}
	bound, err := space.Resolve(target.ScopeProject, logical)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := skillrepair.Prepare(t.Context(), skillrepair.Options{Namespace: space, Destination: bound, Installed: members, Source: view, Desired: identity, Filesystem: commit.Adapter{}})
	if err != nil {
		t.Fatal(err)
	}
	opid := journalpublication.OperationID(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	placement := plan.Placement()
	value, err := journalrecord.NewSkill(opid, before, after, []journalrecord.SkillPlacement{placement}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(captured, root, filepath.Join(paths.RecoveryDir, opid), physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	active, err := journalpublication.CaptureSkill(t.Context(), journalPaths(paths), value, journalpublication.SkillPublicationOptions{OperationAuthority: entry, Filesystem: commit.Adapter{}, Budget: budget, Plans: []skillrepair.Plan{plan}})
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	return skillRecoveryFixture{input: input, paths: paths, host: host, active: active, before: before, after: after, record: value, listingWork: plan.RecoveryListingWork()}
}

func TestSkillRecoveryUsesDurableStateBoundary(t *testing.T) {
	for _, test := range []struct {
		name                                  string
		committed, partialRollback, identical bool
	}{
		{name: "before state commit"},
		{name: "after state commit", committed: true},
		{name: "identical state without retirement fence", identical: true},
		{name: "resume interrupted rollback", partialRollback: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := prepareSkillRecoveryFixture(t, test.identical)
			if test.committed {
				writeRecoverTestStatefile(t, f.paths.StatefilePath, f.after)
			}
			if test.partialRollback {
				writeRecoverTestFile(t, filepath.Join(f.host, "guide"), []byte("displaced guide"))
			}
			prepared, err := Plan(t.Context(), f.input)
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()
			plan, ok := journal.SkillActiveRecoveryPlan(prepared.Disclosure())
			if !ok || plan.FinalizeOnly() != test.committed {
				t.Fatalf("skill plan = %v, finalize = %v", ok, plan.FinalizeOnly())
			}
			writeRecoverTestFile(t, filepath.Join(f.host, "cache"), []byte("edited after preview"))
			_, err = Execute(t.Context(), prepared, ExecuteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"SKILL.md", "guide"} {
				want := "displaced " + name
				if test.committed {
					want = "locked " + name
				}
				if got := string(readRecoverTestFile(t, filepath.Join(f.host, name))); got != want {
					t.Fatalf("%s = %q, want %q", name, got, want)
				}
			}
			if got := string(readRecoverTestFile(t, filepath.Join(f.host, "cache"))); got != "edited after preview" {
				t.Fatalf("cache changed to %q", got)
			}
			if _, err := os.Lstat(f.active.OperationDir()); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("active journal should be retired: %v", err)
			}
		})
	}
}

var errBeforeSkillRetirementRename = errors.New("interrupt retirement after prepared control")

type failSkillRetirementRename struct {
	mutationfs.Store
	operationDir string
}

func (f failSkillRetirementRename) RenameRootedEntry(ctx context.Context, c rootedpath.CommitCapability, name string, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	path, err := c.Destination().LexicalPath()
	if err == nil && path == f.operationDir {
		outcome, err := mutationfs.NewCommitOutcome(mutationfs.CommitOutcomeUncommitted, nil)
		return outcome, errors.Join(errBeforeSkillRetirementRename, err, c.Close())
	}
	return f.Store.RenameRootedEntry(ctx, c, name, expected)
}

func TestSkillRecoveryIdenticalStatePreparedFenceNeverReplays(t *testing.T) {
	f := prepareSkillRecoveryFixture(t, true)
	budget := physicalwork.NewCaptureBudget(nil)
	interrupted, err := journal.PrepareSkillRetirement(t.Context(), f.active, budget, failSkillRetirementRename{commit.Adapter{}, f.active.OperationDir()}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	if err := interrupted.Complete(t.Context(), func(ctx context.Context) error {
		return f.record.RequireTerminalState(f.after, statefile.Codec{}, true)
	}); !errors.Is(err, errBeforeSkillRetirementRename) {
		t.Fatalf("retirement = %v", err)
	}
	if err := interrupted.Close(); err != nil {
		t.Fatal(err)
	}
	inventory, err := journalinventory.LoadRoot(t.Context(), f.paths.RecoveryDir, journalinventory.Options{Filesystem: commit.Adapter{}, PhysicalPathBudget: physicalwork.NewCaptureBudget(nil)})
	if err != nil || inventory.Decision().State() != retirement.StatePrepared {
		t.Fatalf("expected durable prepared control: %s %v", inventory.Decision().State(), err)
	}
	writeRecoverTestFile(t, filepath.Join(f.host, "guide"), []byte("third state after commit"))
	prepared, err := Plan(t.Context(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	plan, ok := journal.SkillActiveRecoveryPlan(prepared.Disclosure())
	if !ok || !plan.FinalizeOnly() {
		t.Fatal("prepared fence did not select finalize-only")
	}
	if _, err := Execute(t.Context(), prepared, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	if actual := string(readRecoverTestFile(t, filepath.Join(f.host, "guide"))); actual != "third state after commit" {
		t.Fatalf("committed member replayed: %q", actual)
	}
}

func TestSkillRecoveryRefusesThirdStateAndOlderReadersRefuseVersion(t *testing.T) {
	f := prepareSkillRecoveryFixture(t, false)
	path := filepath.Join(f.active.OperationDir(), journalrecord.FileName)
	snapshot, err := (commit.Adapter{}).ReadRegularFileSnapshotUpTo(t.Context(), path, journalrecord.MaximumBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, decode := range []journalinventory.JournalDecoder{journalrecord.DecodeOrdinarySnapshot, journalrecord.DecodeNativeSnapshot} {
		if _, err := decode(t.Context(), snapshot, path, statefile.Codec{}); err == nil || !strings.Contains(err.Error(), "version 26") {
			t.Fatalf("legacy decoder = %v", err)
		}
	}
	writeRecoverTestFile(t, filepath.Join(f.host, "guide"), []byte("third state"))
	if recovery, err := Plan(t.Context(), f.input); err == nil {
		_ = recovery.Close()
		t.Fatal("unknown third state admitted")
	}
	if got := string(readRecoverTestFile(t, filepath.Join(f.host, "SKILL.md"))); got != "locked SKILL.md" {
		t.Fatalf("host changed despite refusal: %q", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("journal not retained: %v", err)
	}
}

func TestSkillRecoveryStreamsLargeChangedBlobAndCompletesInterruptedRollback(t *testing.T) {
	f := prepareSkillRecoveryFixture(t, false, true)
	found := 0
	for _, blob := range f.record.Blobs() {
		if blob.Member == "guide" && blob.State.Size == 49<<20 {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("large displaced and desired blobs = %d", found)
	}
	findPrefix := func(want string) {
		t.Helper()
		file, err := os.Open(filepath.Join(f.host, "guide"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || info.Size() != 49<<20 {
			t.Fatalf("published guide size: %v %v", info, err)
		}
		prefix := make([]byte, len(want))
		if _, err := io.ReadFull(file, prefix); err != nil || string(prefix) != want {
			t.Fatalf("guide prefix %q; want %q: %v", prefix, want, err)
		}
	}
	findPrefix("locked guide")
	writeRecoverTestFile(t, filepath.Join(f.host, "SKILL.md"), []byte("displaced SKILL.md"))
	writeRecoverTestFile(t, filepath.Join(f.host, "cache"), []byte("changed outside scope"))
	if err := os.RemoveAll(filepath.Join(filepath.Dir(f.input.ManifestPath), "desired-skill")); err != nil {
		t.Fatal(err)
	}
	prepared, err := Plan(t.Context(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if _, err := Execute(t.Context(), prepared, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	findPrefix("displaced guide")
	if got := string(readRecoverTestFile(t, filepath.Join(f.host, "cache"))); got != "changed outside scope" {
		t.Fatalf("wrong cache %q", got)
	}
	assertRecoverPathAbsent(t, f.active.OperationDir())
}

func TestSkillRecoveryRejectsMissingOrSubstitutedBlobBeforeCompensation(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testing.T, string)
	}{
		{"missing", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong kind", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("journal.json", path); err != nil {
				t.Fatal(err)
			}
		}},
		{"same size wrong contents", func(t *testing.T, path string) {
			data := readRecoverTestFile(t, path)
			data[0] ^= 0x10
			writeRecoverTestFile(t, path, data)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := prepareSkillRecoveryFixture(t, false)
			blob := f.record.Blobs()[0]
			path := filepath.Join(f.active.OperationDir(), journalrecord.SkillBlobDirectory, blob.Name)
			test.change(t, path)
			prepared, err := Plan(t.Context(), f.input)
			if err == nil {
				_ = prepared.Close()
				t.Fatal("corrupt or missing blob admitted")
			}
			if got := string(readRecoverTestFile(t, filepath.Join(f.host, "guide"))); got != "locked guide" {
				t.Fatalf("rollback effected despite refusal: %q", got)
			}
			assertRecoverPathPresent(t, filepath.Join(f.active.OperationDir(), journalrecord.FileName))
		})
	}
}

func TestSkillPreparedRetirementRejectsCorruptResidueBlob(t *testing.T) {
	f := prepareSkillRecoveryFixture(t, true)
	store := &failRetirementRecordAdvanceStore{Store: commit.Adapter{}}
	pending, err := journal.PrepareSkillRetirement(t.Context(), f.active, physicalwork.NewCaptureBudget(nil), store, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	err = pending.Complete(t.Context(), func(ctx context.Context) error {
		return f.record.RequireTerminalState(f.after, statefile.Codec{}, true)
	})
	if err == nil || store.failures != 1 {
		t.Fatalf("retirement did not interrupt after moving active journal: %v", err)
	}
	if err := pending.Close(); err != nil {
		t.Fatal(err)
	}
	residue := filepath.Join(f.paths.RecoveryDir, f.active.Identity().ResidueName())
	assertRecoverPathPresent(t, residue)
	path := filepath.Join(residue, journalrecord.SkillBlobDirectory, f.record.Blobs()[0].Name)
	data := readRecoverTestFile(t, path)
	data[0] ^= 0x10
	writeRecoverTestFile(t, path, data)
	prepared, err := Plan(t.Context(), f.input)
	if err == nil {
		_ = prepared.Close()
		t.Fatal("cleanup advanced past corrupt prepared residue blob")
	}
	assertRecoverPathPresent(t, path)
	if got := string(readRecoverTestFile(t, filepath.Join(f.host, "guide"))); got != "locked guide" {
		t.Fatalf("cleanup rewrote host after commit: %q", got)
	}
}
