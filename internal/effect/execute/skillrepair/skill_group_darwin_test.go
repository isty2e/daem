//go:build darwin

package skillrepair_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
)

func observedGroup(t *testing.T, name string) int {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.Sys().(*syscall.Stat_t).Gid)
}

func TestSkillDarwinGroupInheritanceAndRollbackGuard(t *testing.T) {
	for _, test := range []struct {
		name                 string
		replace, alterParent bool
	}{
		{name: "ordinary parent group reconstructed"},
		{name: "same kind replacement preserves group", replace: true},
		{name: "changed parent group blocks restore", alterParent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			wantFiles := map[string]string{"SKILL.md": "unchanged"}
			if test.replace {
				wantFiles["guide"] = "locked guide"
			}
			f := setup(t, []string{"SKILL.md", "guide"}, map[string]string{"SKILL.md": "unchanged", "guide": "old"}, wantFiles)
			groups, err := os.Getgroups()
			if err != nil {
				t.Fatal(err)
			}
			base := observedGroup(t, f.host)
			other := -1
			for _, group := range groups {
				if group != base && group != os.Getegid() && os.Chown(f.host, -1, group) == nil {
					other = group
					break
				}
			}
			if other < 0 {
				t.Skip("fixture requires a second group assignable by the invoking user")
			}
			name := filepath.Join(f.host, "guide")
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			put(t, f.host, "guide", "old")
			if got := observedGroup(t, name); got != other {
				t.Fatalf("fixture did not inherit an ordinary parent's gid: %d vs %d", got, other)
			}
			plan, err := skillrepair.Prepare(t.Context(), f.options)
			if err != nil {
				t.Fatal(err)
			}
			active := publishPlan(t, f, plan)
			if err := plan.Execute(t.Context(), active); err != nil {
				t.Fatal(err)
			}
			if test.replace && observedGroup(t, name) != other {
				t.Fatal("replacement changed ordinary group")
			}
			if test.alterParent {
				if err := os.Chown(f.host, -1, base); err != nil {
					t.Fatal(err)
				}
				if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement(), active); err == nil {
					t.Fatal("rollback would assign a different group")
				}
				missing(t, f.host, "guide")
				return
			}
			if err := skillrepair.Rollback(t.Context(), f.options.Namespace, f.options.Destination, f.options.Filesystem, plan.Placement(), active); err != nil {
				t.Fatal(err)
			}
			want(t, f.host, "guide", "old")
			if got := observedGroup(t, name); got != other {
				t.Fatalf("restored group = %d; want %d", got, other)
			}
		})
	}
}
