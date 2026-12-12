//go:build unix

package tooling

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPackageLaneMembership(t *testing.T) {
	root := findRepoRoot(t)
	packages := func(t *testing.T, lane string) []string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, filepath.Join(root, "tools", "test.sh"), "packages", lane)
		command.Dir = root
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("select %s packages: %v\n%s", lane, err, output)
		}
		return strings.Fields(string(output))
	}

	const installer = "github.com/isty2e/daem/test/install"
	t.Run("core", func(t *testing.T) {
		if slices.Contains(packages(t, "core"), installer) {
			t.Fatal("the core lane includes installer journeys")
		}
	})

	checkPartition := func(t *testing.T, whole, first, second []string) {
		t.Helper()
		if len(first) == 0 || len(second) == 0 {
			t.Fatalf("empty CI partition: %d + %d packages", len(first), len(second))
		}

		combined := slices.Concat(first, second)
		slices.Sort(combined)
		if unique := slices.Compact(combined); len(unique) != len(combined) {
			t.Fatalf("CI split repeats %d packages", len(combined)-len(unique))
		}
		slices.Sort(whole)
		if !slices.Equal(whole, combined) {
			t.Fatalf("CI split must run each package exactly once: expected %d packages, got %d + %d", len(whole), len(first), len(second))
		}
	}

	barrier := packages(t, "state-barrier")
	for _, lane := range []string{"full", "race"} {
		t.Run(lane, func(t *testing.T) {
			whole := packages(t, lane)
			if !slices.Contains(whole, installer) {
				t.Errorf("the %s lane omits installer journeys", lane)
			}

			remainder := packages(t, lane+"-without-state-barrier")
			checkPartition(t, whole, barrier, remainder)
			checkPartition(t, remainder, packages(t, lane+"-ci-extensions"), packages(t, lane+"-ci-rest"))
		})
	}
}
