package selectedwork

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

const operationID = "20261202T000000.000000000Z-apply"

func TestJournalTreeIncludesRecordDirectoryAndImages(t *testing.T) {
	limit := inventory.RecoveryTreeTraversalLimits()
	const recordBytes = 1024
	images := make([]record.SelectedPayload, limit.MaximumEntries()-2)
	images[0].Size = limit.MaximumBytes() - recordBytes
	at, err := JournalTree(recordBytes, images)
	if err != nil || at.MaximumEntries() != limit.MaximumEntries() || at.MaximumBytes() != limit.MaximumBytes() || at.MaximumDepth() != 1 {
		t.Fatalf("exact retirement limit: %v, %v", at, err)
	}
	if _, err := JournalTree(recordBytes+1, images); err == nil {
		t.Fatal("record plus images exceeds the byte limit")
	}
	if _, err := JournalTree(recordBytes, append(images, record.SelectedPayload{})); err == nil {
		t.Fatal("record plus image directory exceeds the entry limit")
	}
	only, err := JournalTree(recordBytes, nil)
	if err != nil || only.MaximumEntries() != 1 || only.MaximumDepth() != 0 || only.MaximumBytes() != recordBytes {
		t.Fatalf("record-only journal: %v, %v", only, err)
	}
}

func TestUnmeasuredRecoveryCannotReserveWork(t *testing.T) {
	var w Estimate
	budget := physicalwork.NewCaptureBudget(nil)
	if w.ReserveInvocation(budget) == nil || w.RequireRemaining(budget) == nil {
		t.Fatal("admitted an unmeasured recovery")
	}
	undo, terminal, err := w.ReserveUndoContinuation(budget)
	if err == nil || undo != nil || terminal != nil {
		t.Fatal("unmeasured recovery received an allocation")
	}
}

func TestSkillAssessmentChargesFreshListingToBothRecoveryPhases(t *testing.T) {
	root := testProjectRoot(t)
	journal := skillRecord(t, root, 1, 12)
	credits := func(entries int) (undo, terminal workmeasure.ArtifactWork) {
		t.Helper()
		w, err := ForSkill(filepath.Join(root, "recovery"), journal, entries)
		if err != nil {
			t.Fatal(err)
		}
		a, b, err := w.ReserveUndoContinuation(physicalwork.NewCaptureBudget(nil))
		if err != nil {
			t.Fatal(err)
		}
		return a.RemainingTreeWork(), b.RemainingTreeWork()
	}
	oldUndo, oldTerminal := credits(2)
	freshUndo, freshTerminal := credits(3)
	for _, phase := range [][2]workmeasure.ArtifactWork{{oldUndo, freshUndo}, {oldTerminal, freshTerminal}} {
		if phase[1].Entries() != phase[0].Entries()+1 || phase[1].Bytes() != phase[0].Bytes() {
			t.Fatalf("an unrelated directory entry must add a visit, not file bytes: %v", phase)
		}
	}
}

func TestSkillAdmissionCanRefuseAnOtherwiseStorableJournal(t *testing.T) {
	root := testProjectRoot(t)
	const count = 4000
	for _, tc := range []struct {
		size   int64
		refuse bool
	}{{150 << 10, false}, {210 << 10, true}} {
		t.Run(fmt.Sprint(tc.size), func(t *testing.T) {
			journal := skillRecord(t, root, count, tc.size)
			w, err := ForSkill(filepath.Join(root, "recovery"), journal, 2*count+2)
			if err != nil {
				t.Fatalf("both journals fit storage: %v", err)
			}
			err = w.ReserveInvocation(physicalwork.NewCaptureBudget(nil))
			if (err != nil) != tc.refuse {
				t.Fatalf("full recovery admission: %v, want refusal=%v", err, tc.refuse)
			}
		})
	}
}

func TestFileRecoveryReservesDisplacedBytesOnlyForUndo(t *testing.T) {
	root := testProjectRoot(t)
	data := make([]byte, 1<<20)
	local := record.SelectedFileImage{Present: true, Mode: 0o600, Size: int64(len(data)), Digest: record.Fingerprint(data)}
	journal := fileRecord(t, root, local)
	w, err := ForFile(filepath.Join(root, "recovery"), journal)
	if err != nil {
		t.Fatal(err)
	}

	budget := physicalwork.NewCaptureBudget(nil)
	before := budget.RemainingTreeWork()
	if err := w.RequireRemaining(budget); err != nil || !before.Equal(budget.RemainingTreeWork()) {
		t.Fatalf("capacity check spent live budget or failed: %v", err)
	}
	undo, terminal, err := w.ReserveUndoContinuation(budget)
	if err != nil {
		t.Fatal(err)
	}
	// Both phases read the same file and journal. Only undo writes the
	// displaced bytes. The single-placement case has one journal read in each.
	if got := undo.RemainingBytes() - terminal.RemainingBytes(); got != local.Size {
		t.Fatalf("extra undo bytes = %d, want displaced file size %d", got, local.Size)
	}

	content, err := journal.Encode()
	if err != nil {
		t.Fatal(err)
	}
	limits, err := JournalTree(int64(len(content)), journal.Payloads())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		t.Fatal(err)
	}
	retirement := physicalwork.NewCaptureBudget(nil)
	if err := retirement.AdmitRetirementDirectoryObservation(tree); err != nil {
		t.Fatal(err)
	}
	if err := retirement.ReserveImmutableActiveRetirementTree(tree, int64(len(content)), 2*components(filepath.Join(root, "recovery"))); err != nil {
		t.Fatal(err)
	}
	low := physicalwork.NewCaptureBudget(nil)
	if err := low.AdmitPhysicalWork(0, 0, retirement.RemainingBytes()+1); err != nil {
		t.Fatal(err)
	}
	if err := w.RequireRemaining(low); err == nil {
		t.Fatal("accepted less credit than the retirement alone needs")
	}
}

func testProjectRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join(filepath.VolumeName(t.TempDir())+string(filepath.Separator), "project")
}

func skillRecord(t *testing.T, root string, count int, size int64) record.Skill {
	t.Helper()
	names := make([]string, count)
	effects := make([]record.SkillMemberEffect, count)
	before := record.SkillMemberState{Kind: record.SkillFile, Mode: 0o600, Size: size, Digest: record.Fingerprint(bytes.Repeat([]byte{'a'}, int(size)))}
	after := before
	after.Digest = record.Fingerprint(bytes.Repeat([]byte{'b'}, int(size)))
	for i := range names {
		names[i] = fmt.Sprintf("member-%04d", i)
		effects[i] = record.SkillMemberEffect{Path: names[i], Before: before, After: after}
	}
	members, err := artifact.NewTreeMembers(names)
	if err != nil {
		t.Fatal(err)
	}
	state := managedPath(t, entity.KindSkill, "flat", "skill.project.agents", ".agents/skills/flat", realization.PathProjectionDirectory, realization.PathPermissionsNone)
	state, err = state.WithTreeMembers(members)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
	if err != nil {
		t.Fatal(err)
	}

	p := record.SkillPlacement{
		Scope: target.ScopeProject, Destination: state.Destination().String(), HostPath: filepath.Join(root, ".agents", "skills", "flat"),
		RootPath: root, RootObject: record.Fingerprint([]byte("root")), RootMount: record.Fingerprint([]byte("mount")),
		Installed: names, Desired: names, Effects: effects,
	}
	value, err := record.NewSkill(operationID, snapshot, snapshot, []record.SkillPlacement{p}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func fileRecord(t *testing.T, root string, before record.SelectedFileImage) record.SelectedFile {
	t.Helper()
	state := managedPath(t, entity.KindInstructions, "project", "instructions.project.agents", "AGENTS.md", realization.PathProjectionFile, realization.PathPermissionsExecutableClass)
	snapshot, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
	if err != nil {
		t.Fatal(err)
	}
	locked := []byte("fixture")
	rootObject, mount := record.Fingerprint([]byte("root")), record.Fingerprint([]byte("mount"))
	p := record.SelectedFilePlacement{
		SubjectKey: "instructions:project", Projection: "instructions.project.agents", Consumers: []target.Target{target.TargetCodex},
		Scope: target.ScopeProject, Destination: "AGENTS.md", HostPath: filepath.Join(root, "AGENTS.md"),
		RootPath: root, RootObject: rootObject, RootMount: mount, ParentObject: rootObject, ParentMount: mount,
		InstalledBaseline: state.ContentHash(), DesiredSource: artifact.HashFileContent(locked), DesiredInstalled: state.ContentHash(),
		Permissions: realization.PathPermissionsExecutableClass, Before: before,
		After: record.SelectedFileImage{Present: true, Mode: 0o600, Size: int64(len(locked)), Digest: record.Fingerprint(locked)},
	}
	value, err := record.NewSelectedFile(operationID, snapshot, snapshot, []record.SelectedFilePlacement{p}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func managedPath(t *testing.T, kind entity.Kind, name, projection, logical string, contentKind realization.PathProjectionContentKind, permissions realization.PathPermissionPolicy) durable.ManagedPathState {
	t.Helper()
	id, err := entity.New(kind, name)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, projection)
	if err != nil {
		t.Fatal(err)
	}
	destination, err := output.Parse(logical)
	if err != nil {
		t.Fatal(err)
	}
	state, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, destination, artifact.InstalledFileHash([]byte("fixture")), contentKind, permissions, 0)
	if err != nil {
		t.Fatal(err)
	}
	return state
}
