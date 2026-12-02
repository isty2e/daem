//go:build darwin || linux

package recover

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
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
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type skillRecoveryFixture struct {
	input  PlanInput
	paths  daempaths.Paths
	host   string
	active journalinventory.ActiveJournal
	before durable.Snapshot
	after  durable.Snapshot
	record journalrecord.Skill
}

func prepareSkillRecoveryFixture(t *testing.T, identicalState bool) skillRecoveryFixture {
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
	authority, err := captured.AuthorityBounded(budget)
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := authority.Provenance()
	if err != nil {
		t.Fatal(err)
	}
	var effects []journalrecord.SkillMemberEffect
	for _, name := range members.Entries() {
		prior, installed := []byte("displaced "+name), []byte("locked "+name)
		effects = append(effects, journalrecord.SkillMemberEffect{Path: name, Before: journalrecord.SkillMemberState{Kind: journalrecord.SkillFile, Mode: 0o600, Content: prior}, After: journalrecord.SkillMemberState{Kind: journalrecord.SkillFile, Mode: 0o600, Content: installed}})
		writeRecoverTestFile(t, filepath.Join(host, name), prior)
	}
	writeRecoverTestFile(t, filepath.Join(host, "cache"), []byte("initial extra"))
	opid := journalpublication.OperationID(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	placement := journalrecord.SkillPlacement{Scope: target.ScopeProject, Destination: logical.String(), HostPath: host, RootPath: provenance.PhysicalRoot(), RootObject: provenance.ObjectFingerprint(), RootMount: provenance.MountFingerprint(), Installed: members.Entries(), Desired: members.Entries(), Effects: effects}
	value, err := journalrecord.NewSkill(opid, before, after, []journalrecord.SkillPlacement{placement}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(captured, root, filepath.Join(paths.RecoveryDir, opid), physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	active, err := journalpublication.CaptureSkill(t.Context(), journalPaths(paths), value, journalpublication.SkillPublicationOptions{OperationAuthority: entry, Filesystem: commit.Adapter{}, Budget: budget})
	if err != nil {
		t.Fatal(err)
	}
	for _, effect := range effects {
		writeRecoverTestFile(t, filepath.Join(host, effect.Path), effect.After.Content)
	}
	return skillRecoveryFixture{input: input, paths: paths, host: host, active: active, before: before, after: after, record: value}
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
		if _, err := decode(t.Context(), snapshot, path, statefile.Codec{}); err == nil || !strings.Contains(err.Error(), "version 25") {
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
