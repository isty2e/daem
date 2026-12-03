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

	barrier := packages(t, "state-barrier")
	if len(barrier) == 0 {
		t.Fatal("the named State Barrier job lost its test cohort")
	}
	for _, lane := range []string{"full", "race"} {
		t.Run(lane, func(t *testing.T) {
			whole := packages(t, lane)
			if !slices.Contains(whole, installer) {
				t.Errorf("the %s lane omits installer journeys", lane)
			}

			remainder := packages(t, lane+"-without-state-barrier")
			for _, subject := range barrier {
				if slices.Contains(remainder, subject) {
					t.Errorf("%s still duplicates the named test of %s", lane, subject)
				}
			}
			pairs := append(slices.Clone(barrier), remainder...)
			slices.Sort(whole)
			slices.Sort(pairs)
			if !slices.Equal(whole, pairs) {
				t.Fatalf("%s split does not run the full cohort: expected %d packages, got %d", lane, len(whole), len(pairs))
			}
		})
	}
}
