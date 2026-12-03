//go:build unix

package tooling

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCIPackagePartitionsPreserveCompleteTestLanes(t *testing.T) {
	root := findRepoRoot(t)
	packages := func(lane string) []string {
		t.Helper()
		command := exec.CommandContext(t.Context(), filepath.Join(root, "tools", "test.sh"), "packages", lane)
		command.Dir = root
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("select %s packages: %v\n%s", lane, err, output)
		}
		return strings.Fields(string(output))
	}

	barrier := packages("state-barrier")
	if len(barrier) == 0 {
		t.Fatal("the named State Barrier job lost its test cohort")
	}
	for _, lane := range []string{"full", "race"} {
		t.Run(lane, func(t *testing.T) {
			whole := packages(lane)
			remainder := packages(lane + "-without-state-barrier")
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
