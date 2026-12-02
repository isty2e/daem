//go:build darwin || linux

package skillrepair_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type fixture struct {
	root    string
	host    string
	source  string
	options skillrepair.Options
	budget  *physicalwork.Budget
}

func setup(t *testing.T, installed []string, host, desired map[string]string) fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{root: root, host: filepath.Join(root, ".agents/skills/format"), source: filepath.Join(root, "source")}
	for _, dir := range []string{f.host, f.source} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range host {
		put(t, f.host, name, body)
	}
	for name, body := range desired {
		put(t, f.source, name, body)
	}
	view, err := access.OpenNoFollowView(f.source)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := view.Hash(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	identity, err := artifact.NewExactIdentity("test:skill", "", artifact.ArtifactKindDirectory, hash)
	if err != nil {
		t.Fatal(err)
	}
	members, err := artifact.NewTreeMembers(installed)
	if err != nil {
		t.Fatal(err)
	}
	budget := physicalwork.NewCaptureBudget(nil)
	phase, err := physicalwork.NewTraversalPhase(budget)
	if err != nil {
		t.Fatal(err)
	}
	space, err := mutationnamespace.New(func(output.Destination, rootedpath.PhysicalTraversalBudget) (string, error) { return f.host, nil }, phase)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = space.Close() })
	captured, err := rootedpath.CaptureRootBounded(root, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = captured.Close() })
	if err := space.BindProject(captured, nil); err != nil {
		t.Fatal(err)
	}
	logical, err := output.NewDestination(output.RootProject, ".agents/skills/format")
	if err != nil {
		t.Fatal(err)
	}
	bound, err := space.Resolve(target.ScopeProject, logical)
	if err != nil {
		t.Fatal(err)
	}
	f.budget = budget
	f.options = skillrepair.Options{Namespace: space, Destination: bound, Installed: members, Source: view, Desired: identity, Filesystem: commit.Adapter{}}
	return f
}

func put(t *testing.T, root, name, body string) {
	t.Helper()
	value := filepath.Join(root, filepath.FromSlash(name))
	if strings.HasSuffix(name, "/") {
		if err := os.MkdirAll(value, 0o700); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(value), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(value, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSkillRepairRejectsAlternateSpellingOfInstalledDirectory(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, map[string]string{"SKILL.md": "local"}, map[string]string{"SKILL.md": "locked"})
	alternate := filepath.Join(filepath.Dir(f.host), "FORMAT")
	if err := os.Rename(f.host, alternate); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.host); errors.Is(err, fs.ErrNotExist) {
		t.Skip("case-sensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	if _, err := skillrepair.Prepare(t.Context(), f.options); err == nil || !strings.Contains(err.Error(), "spelling") {
		t.Fatalf("expected exact spelling refusal, got %v", err)
	}
	want(t, alternate, "SKILL.md", "local")
}

func want(t *testing.T, root, name, body string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || string(content) != body {
		t.Fatalf("%s = %q, %v; want %q", name, content, err, body)
	}
}

func missing(t *testing.T, root, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s still present: %v", name, err)
	}
}

func TestSkillReplacementAndRollbackPreserveDisjointExtras(t *testing.T) {
	f := setup(t, []string{"SKILL.md", "removed/", "removed/shipped", "retired/", "retired/shipped"}, map[string]string{
		"SKILL.md": "drift", "removed/shipped": "back up", "retired/shipped": "also back up", "retired/local": "note", "cache/live": "original",
	}, map[string]string{"SKILL.md": "locked", "newdir/child": "created"})
	if err := os.Chmod(filepath.Join(f.host, "SKILL.md"), 0o640); err != nil {
		t.Fatal(err)
	}
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, plan)
	put(t, f.host, "cache/live", "edited after preview")
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "SKILL.md", "locked")
	want(t, f.host, "cache/live", "edited after preview")
	want(t, f.host, "retired/local", "note")
	want(t, f.host, "newdir/child", "created")
	missing(t, f.host, "removed")
	missing(t, f.host, "retired/shipped")
	if st, err := os.Stat(filepath.Join(f.host, "SKILL.md")); err != nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("ordinary mode not preserved: %v, %v", st, err)
	}
	put(t, f.host, "cache/live", "edited after forward")
	put(t, f.host, "retired/local", "edited before rollback")
	if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "SKILL.md", "drift")
	want(t, f.host, "cache/live", "edited after forward")
	want(t, f.host, "retired/local", "edited before rollback")
	want(t, f.host, "removed/shipped", "back up")
	want(t, f.host, "retired/shipped", "also back up")
	missing(t, f.host, "newdir")
}

func TestSkillReplacementRefusesLateFileOrDirectoryCollision(t *testing.T) {
	for _, collision := range []string{"new", "new/"} {
		t.Run(collision, func(t *testing.T) {
			f := setup(t, []string{"SKILL.md"}, map[string]string{"SKILL.md": "drift"}, map[string]string{"SKILL.md": "locked", "new/child": "planned"})
			plan, err := skillrepair.Prepare(t.Context(), f.options)
			if err != nil {
				t.Fatal(err)
			}
			active := publishPlan(t, f, plan)
			put(t, f.host, collision, "extra")
			if err := plan.Execute(t.Context(), active); err == nil || !strings.Contains(err.Error(), "newly shipped") {
				t.Fatalf("late collision = %v", err)
			}
			want(t, f.host, "SKILL.md", "drift")
		})
	}
}

func TestSkillReplacementRefusesMissingMembershipAndUnsafeTopology(t *testing.T) {
	for _, test := range []struct {
		name          string
		installed     []string
		host, desired map[string]string
		alter         func(*testing.T, fixture)
	}{
		{name: "unknown installed membership", host: map[string]string{"SKILL.md": "host"}, desired: map[string]string{"SKILL.md": "locked"}},
		{name: "wrong installed kind", installed: []string{"SKILL.md"}, host: map[string]string{"SKILL.md/": ""}, desired: map[string]string{"SKILL.md": "locked"}},
		{name: "extra under kind-changing retired subtree", installed: []string{"retired/", "retired/deep/", "retired/deep/shipped"}, host: map[string]string{"retired/deep/shipped": "old", "retired/deep/cache": "keep"}, desired: map[string]string{"retired": "new file"}},
		{name: "case alias", installed: []string{"name"}, host: map[string]string{"NAME": "extra"}, desired: map[string]string{"name": "locked"}},
		{name: "hardlink alias", installed: []string{"SKILL.md"}, host: map[string]string{"other": "outside"}, desired: map[string]string{"SKILL.md": "locked"}, alter: func(t *testing.T, f fixture) {
			if err := os.Link(filepath.Join(f.host, "other"), filepath.Join(f.host, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink alias", installed: []string{"SKILL.md"}, host: map[string]string{"other": "outside"}, desired: map[string]string{"SKILL.md": "locked"}, alter: func(t *testing.T, f fixture) {
			if err := os.Symlink("other", filepath.Join(f.host, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := setup(t, test.installed, test.host, test.desired)
			if test.alter != nil {
				test.alter(t, f)
			}
			if _, err := skillrepair.Prepare(t.Context(), f.options); err == nil {
				t.Fatal("Prepare accepted unsafe topology")
			}
			for name, body := range test.host {
				if !strings.HasSuffix(name, "/") {
					want(t, f.host, name, body)
				}
			}
		})
	}
}

func TestSkillReplacementRefusesClonedRootAfterPreview(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, map[string]string{"SKILL.md": "drift"}, map[string]string{"SKILL.md": "locked"})
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, plan)
	if err := os.Rename(f.host, f.host+"-displaced"); err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "SKILL.md", "drift")
	if err := plan.Execute(t.Context(), active); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("cloned root accepted: %v", err)
	}
	want(t, f.host, "SKILL.md", "drift")
}

func TestSkillReplacementStreamsUnchangedMemberRegardlessOfJournalBlobSize(t *testing.T) {
	f := setup(t, []string{"SKILL.md", "data"}, map[string]string{"SKILL.md": "drift", "data": ""}, map[string]string{"SKILL.md": "locked", "data": ""})
	const size = 49 << 20
	for _, root := range []string{f.host, f.source} {
		if err := os.Truncate(filepath.Join(root, "data"), size); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := f.options.Source.Hash(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.options.Desired, err = artifact.NewExactIdentity("test:skill", "", artifact.ArtifactKindDirectory, hash)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	if effects := plan.Placement().Effects; len(effects) != 1 || effects[0].Path != "SKILL.md" {
		t.Fatalf("unexpected changed members: %d", len(effects))
	}
	active := publishPlan(t, f, plan)
	journal, ok := active.Record().Skill()
	if !ok || len(journal.Blobs()) != 2 {
		t.Fatal("unchanged file must have no staged blob")
	}
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}

	want(t, f.host, "SKILL.md", "locked")
}

func TestSkillReplacementRecreatesMissingRootAndRollsBackQualifiedAbsence(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, nil, map[string]string{"SKILL.md": "locked", "dir/deeper/name": "nested"})
	if err := os.Remove(f.host); err != nil {
		t.Fatal(err)
	}
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, plan)
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	if err := plan.RequirePublished(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "dir/deeper/name", "nested")
	if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement(), active); err != nil {
		t.Fatal(err)
	}
	missing(t, filepath.Dir(f.host), filepath.Base(f.host))
}

func TestSkillReplacementAndRollbackReverseQualifiedKindChanges(t *testing.T) {
	f := setup(t, []string{"directory/", "directory/nested/", "directory/nested/body", "file"}, map[string]string{"directory/nested/body": "old tree", "file": "old file"}, map[string]string{"directory": "new file", "file/nested/body": "new tree"})
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, plan)
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "directory", "new file")
	want(t, f.host, "file/nested/body", "new tree")
	if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "file", "old file")
	want(t, f.host, "directory/nested/body", "old tree")
}

func publishPlan(t *testing.T, f fixture, p skillrepair.Plan) inventory.ActiveJournal {
	t.Helper()
	id, err := entity.New(entity.KindSkill, "format")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, "skill.project.agents")
	if err != nil {
		t.Fatal(err)
	}
	state := func(members artifact.TreeMembers) durable.Snapshot {
		path, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, f.options.Destination.Logical(), artifact.InstalledFileHash([]byte("fixture")), realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
		if err != nil {
			t.Fatal(err)
		}
		path, err = path.WithTreeMembers(members)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{path}})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	op := publication.OperationID(time.Unix(0, 0))
	journal, err := record.NewSkill(op, state(f.options.Installed), state(p.Membership()), []record.SkillPlacement{p.Placement()}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	budget := physicalwork.NewCaptureBudget(nil)
	captured, err := rootedpath.CaptureRootBounded(f.root, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer captured.Close()
	root := filepath.Join(f.root, "recovery")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(captured, f.root, filepath.Join(root, op), physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	active, err := publication.CaptureSkill(t.Context(), publication.Paths{RecoveryDir: root}, journal, publication.SkillPublicationOptions{OperationAuthority: entry, Filesystem: commit.Adapter{}, Budget: budget, Plans: []skillrepair.Plan{p}})
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func TestSkillReplacementRefusesRestrictiveAncestorBeforeEffects(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "planned restrictive parent"
		installed := []string{"SKILL.md"}
		if existing {
			name = "retained restrictive parent"
			installed = append(installed, "readonly/")
		}
		t.Run(name, func(t *testing.T) {
			if existing && os.Geteuid() == 0 {
				t.Skip("root can write read-only directories")
			}
			f := setup(t, installed, map[string]string{"SKILL.md": "drift", "extras/note": "preserve"}, map[string]string{"SKILL.md": "locked", "readonly/child": "wanted"})
			restrict := filepath.Join(f.source, "readonly")
			if existing {
				put(t, f.host, "readonly/", "")
				restrict = filepath.Join(f.host, "readonly")
			}
			if err := os.Chmod(restrict, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(restrict, 0o700) })
			hash, err := f.options.Source.Hash(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			f.options.Desired, err = artifact.NewExactIdentity("test:skill", "", artifact.ArtifactKindDirectory, hash)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := skillrepair.Prepare(t.Context(), f.options); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("restrictive ancestor was not refused before publication: %v", err)
			}
			want(t, f.host, "SKILL.md", "drift")
			want(t, f.host, "extras/note", "preserve")
			if !existing {
				missing(t, f.host, "readonly")
			} else {
				st, err := os.Stat(restrict)
				if err != nil || st.Mode().Perm() != 0o555 {
					t.Fatalf("retained ancestor was modified: %v, %v", st, err)
				}
			}
		})
	}
}

func TestSkillRollbackKeepsNewNestedContainersForDisjointExtras(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, map[string]string{"SKILL.md": "drift"}, map[string]string{"SKILL.md": "locked", "new/deep/owned": "shipped"})
	p, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, p)
	if err := p.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "new/deep/extra", "edited after publish")
	if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, p.Placement(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "SKILL.md", "drift")
	want(t, f.host, "new/deep/extra", "edited after publish")
	missing(t, f.host, "new/deep/owned")
	undo, err := skillrepair.PrepareRollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, p.Placement())
	if err != nil || len(undo) != 0 {
		t.Fatalf("completed rollback did not requalify: %v %v", undo, err)
	}
}

func TestSkillRollbackRefusesExtraWhenFileMustReplaceDirectory(t *testing.T) {
	f := setup(t, []string{"change"}, map[string]string{"change": "original file"}, map[string]string{"change/owned": "published member"})
	p, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, p)
	if err := p.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "change/disjoint", "extra")
	if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, p.Placement(), active); err == nil {
		t.Fatal("rollback admitted deletion of a disjoint extra")
	}
	want(t, f.host, "change/owned", "published member")
	want(t, f.host, "change/disjoint", "extra")
}

func TestSkillPublicationDoesNotRelistOneParentPerMember(t *testing.T) {
	var names []string
	host, source := map[string]string{}, map[string]string{}
	for i := range 110 {
		name := fmt.Sprintf("file-%04d", i)
		names = append(names, name)
		host[name], source[name] = "displaced", "locked"
	}
	slices.Sort(names)
	f := setup(t, names, host, source)
	plan, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, plan)
	// Enough for a fixed number of full listings, not 110 scans of the
	// same parent. Use the existing allocation rather than a fixture FS.
	if err := f.budget.AdmitPhysicalWork(0, f.budget.RemainingEntries()-5000, 0); err != nil {
		t.Fatal(err)
	}
	if err := plan.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	if err := plan.RequirePublished(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSkillRecoveryListingWorkRefreshesDisjointGrowth(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, map[string]string{"SKILL.md": "old"}, map[string]string{"SKILL.md": "locked"})
	p, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "after-preview", "unrelated contents")
	fresh, err := p.QualifyRecoveryListingWork(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if fresh <= p.RecoveryListingWork() {
		t.Fatal("fresh recovery topology did not charge added disjoint name")
	}
	active := publishPlan(t, f, p)
	if err := p.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "after-preview", "unrelated contents")
}

func TestSkillRecoveryListingWorkIncludesRetiredNamesRestoredByUndo(t *testing.T) {
	f := setup(t, []string{"SKILL.md", "retired/", "retired/shipped"}, map[string]string{"SKILL.md": "same", "retired/shipped": "old"}, map[string]string{"SKILL.md": "same"})
	p, err := skillrepair.Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	active := publishPlan(t, f, p)
	if err := p.Execute(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	_, work, err := skillrepair.PrepareRollbackWithWork(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, p.Placement())
	if err != nil {
		t.Fatal(err)
	}
	if work != p.RecoveryListingWork() {
		t.Fatalf("undo inventory after retirement = %d; before = %d", work, p.RecoveryListingWork())
	}
}
