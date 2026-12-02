//go:build darwin || linux

package skillrepair

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
)

type fixture struct {
	root    string
	host    string
	source  string
	options Options
}

func setup(t *testing.T, installed []string, host, desired map[string]string) fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{root: root, host: filepath.Join(root, "skill"), source: filepath.Join(root, "source")}
	for _, dir := range []string{f.host, f.source} {
		if err := os.Mkdir(dir, 0o700); err != nil {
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
	logical, err := output.NewDestination(output.RootProject, "skill")
	if err != nil {
		t.Fatal(err)
	}
	bound, err := space.Resolve(target.ScopeProject, logical)
	if err != nil {
		t.Fatal(err)
	}
	f.options = Options{Namespace: space, Destination: bound, Installed: members, Source: view, Desired: identity, Filesystem: commit.Adapter{}}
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
	plan, err := Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "cache/live", "edited after preview")
	if err := plan.Execute(t.Context()); err != nil {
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
	if err := Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement()); err != nil {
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
			plan, err := Prepare(t.Context(), f.options)
			if err != nil {
				t.Fatal(err)
			}
			put(t, f.host, collision, "extra")
			if err := plan.Execute(t.Context()); err == nil || !strings.Contains(err.Error(), "newly shipped") {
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
			if _, err := Prepare(t.Context(), f.options); err == nil {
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
	plan, err := Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.host, f.host+"-displaced"); err != nil {
		t.Fatal(err)
	}
	put(t, f.host, "SKILL.md", "drift")
	if err := plan.Execute(t.Context()); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("cloned root accepted: %v", err)
	}
	want(t, f.host, "SKILL.md", "drift")
}

func TestSkillReplacementStreamsUnchangedMemberLargerThanJournalPayload(t *testing.T) {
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
	plan, err := Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	if effects := plan.Placement().Effects; len(effects) != 1 || effects[0].Path != "SKILL.md" {
		t.Fatalf("unexpected changed members: %d", len(effects))
	}
	if err := os.Truncate(filepath.Join(f.host, "data"), size+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(t.Context(), f.options); err == nil || !strings.Contains(err.Error(), "journal envelope") {
		t.Fatalf("oversized displaced member = %v", err)
	}
	want(t, f.host, "SKILL.md", "drift")
}

func TestSkillReplacementRecreatesMissingRootAndRollsBackQualifiedAbsence(t *testing.T) {
	f := setup(t, []string{"SKILL.md"}, nil, map[string]string{"SKILL.md": "locked", "dir/deeper/name": "nested"})
	if err := os.Remove(f.host); err != nil {
		t.Fatal(err)
	}
	plan, err := Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := plan.RequirePublished(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "dir/deeper/name", "nested")
	if err := Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement()); err != nil {
		t.Fatal(err)
	}
	missing(t, f.root, "skill")
}

func TestSkillReplacementAndRollbackReverseQualifiedKindChanges(t *testing.T) {
	f := setup(t, []string{"directory/", "directory/nested/", "directory/nested/body", "file"}, map[string]string{"directory/nested/body": "old tree", "file": "old file"}, map[string]string{"directory": "new file", "file/nested/body": "new tree"})
	plan, err := Prepare(t.Context(), f.options)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "directory", "new file")
	want(t, f.host, "file/nested/body", "new tree")
	if err := Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement()); err != nil {
		t.Fatal(err)
	}
	want(t, f.host, "file", "old file")
	want(t, f.host, "directory/nested/body", "old tree")
}
