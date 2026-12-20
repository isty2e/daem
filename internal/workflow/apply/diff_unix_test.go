//go:build darwin || linux

package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
	"github.com/isty2e/daem/internal/workflow/readiness"
	"github.com/isty2e/daem/test/outputtest"
)

func TestDryRunDiffReadsOnlyThePlannedInstruction(t *testing.T) {
	root := t.TempDir()
	paths := isolatedApplyTestPaths(t, root)
	writeApplyManifestFile(t, paths.ManifestPath)
	source := filepath.Join(root, "instructions", "AGENTS.md")
	writeApplyFile(t, source, "selected\n")
	writeApplyLockfile(t, paths.LockfilePath, applyInstructionLockfile(t, "project", "local:instructions/AGENTS.md?mode=vendor", hashApplyPath(t, source)))
	plan, err := PlanDryRun(t.Context(), CommandInput{ManifestPath: paths.ManifestPath, LockfilePath: paths.LockfilePath})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := BuildDiffs(ctx, plan); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled collection: %v", err)
	}
	got, err := BuildDiffs(t.Context(), plan)
	if err != nil || len(got.Diffs) != 1 || string(got.Diffs[0].DesiredContent) != "selected\n" {
		t.Fatalf("verified copy: %+v, error %v", got, err)
	}

	writeApplyFile(t, source, "changed!\n")
	got, err = BuildDiffs(t.Context(), plan)
	if err == nil || len(got.Diffs) != 0 {
		t.Fatalf("changed source disclosed: %+v, error %v", got, err)
	}
}

func planReplacementDiff(t *testing.T, base, first, next string) DryRunPlan {
	t.Helper()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	root := filepath.Join(base, "project")
	manifest := filepath.Join(root, "daem.toml")
	input := CommandInput{ManifestPath: manifest}
	lock := func(declaration, content string) {
		t.Helper()
		writeApplyFile(t, manifest, "version=1\ntargets=['codex']\n"+declaration)
		writeApplyFile(t, filepath.Join(root, "source"), content)
		if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
			t.Fatal(err)
		}
	}
	lock(first, "value=1\n")
	write, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), write, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	lock(next, "value=2\n")
	plan, err := PlanDryRun(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { plan.Close() })
	return plan
}

func requireReplacementDiff(t *testing.T, base, declaration string) DryRunPlan {
	t.Helper()
	plan := planReplacementDiff(t, base, declaration, declaration)
	got, err := BuildDiffs(t.Context(), plan)
	if err != nil || len(got.Diffs) != 1 || string(got.Diffs[0].CurrentContent) != "value=1\n" || string(got.Diffs[0].DesiredContent) != "value=2\n" {
		t.Fatalf("replacement: %+v, error %v", got, err)
	}
	return plan
}

const diffDocument = "[[agent_config]]\nid='prefs'\npath='extension/prefs.toml'\nsource='./source'\nownership='document'\n"

func TestDryRunDiffShowsTheVacantSideOfADocumentMove(t *testing.T) {
	plan := planReplacementDiff(t, t.TempDir(), diffDocument, strings.Replace(diffDocument, "prefs.toml", "moved.toml", 1))
	got, err := BuildDiffs(t.Context(), plan)
	if err != nil || len(got.Diffs) != 1 || got.Diffs[0].CurrentLabel != "/dev/null" || len(got.Diffs[0].CurrentContent) != 0 ||
		!strings.HasSuffix(got.Diffs[0].Destination, "/moved.toml") || string(got.Diffs[0].DesiredContent) != "value=2\n" {
		t.Fatalf("copy to vacant destination: %+v, error %v", got, err)
	}
}

func TestDryRunDiffKeepsTheSelectedEntry(t *testing.T) {
	t.Run("native document", func(t *testing.T) {
		base := t.TempDir()
		plan := requireReplacementDiff(t, base, diffDocument)
		requireChangedEntryRefused(t, plan, filepath.Join(base, "project", ".codex", "extension"))
	})
	t.Run("global instructions", func(t *testing.T) {
		base := t.TempDir()
		home := filepath.Join(base, "agent")
		t.Setenv("CODEX_HOME", home)
		plan := requireReplacementDiff(t, base, fmt.Sprintf("[instructions.global]\nsource=%q\n", filepath.Join(base, "project", "source")))
		requireChangedEntryRefused(t, plan, home)
	})
}

func requireChangedEntryRefused(t *testing.T, plan DryRunPlan, parent string) {
	t.Helper()
	if err := os.Rename(parent, parent+".saved"); err != nil {
		t.Fatal(err)
	}
	// The same bytes now resolve through a different directory entry.
	if err := os.Symlink(parent+".saved", parent); err != nil {
		t.Fatal(err)
	}
	got, err := BuildDiffs(t.Context(), plan)
	if err == nil || len(got.Diffs) != 0 {
		t.Fatalf("compared a different entry with equal contents: %+v, error %v", got, err)
	}
}

func plannedDiffEntry(t *testing.T, destination string, hash artifact.ContentHash) readiness.CopyBaseline {
	t.Helper()
	entry, err := mutation.ObserveDirectoryEntryAuthority(destination)
	if err != nil {
		t.Fatal(err)
	}
	exact, ok := entry.Exact()
	if !ok {
		t.Fatal("expected existing file")
	}
	return readiness.CopyBaseline{Entry: exact, Hash: hash}
}

func TestReadManagedFileForDiffRejectsPostPlanReplacement(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		replace func(*testing.T, string, string)
	}{
		{
			name: "regular file",
			replace: func(t *testing.T, destination string, _ string) {
				t.Helper()
				if err := os.WriteFile(destination, []byte("private replacement\n"), 0o600); err != nil {
					t.Fatalf("replace destination: %v", err)
				}
			},
		},
		{
			name: "symlink",
			replace: func(t *testing.T, destination string, secret string) {
				t.Helper()
				if err := os.Remove(destination); err != nil {
					t.Fatalf("remove destination: %v", err)
				}
				if err := os.Symlink(secret, destination); err != nil {
					t.Fatalf("replace destination with symlink: %v", err)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			destination := filepath.Join(root, "AGENTS.md")
			secret := filepath.Join(root, "secret.txt")
			before := []byte("planned content\n")
			if err := os.WriteFile(destination, before, 0o600); err != nil {
				t.Fatalf("write destination: %v", err)
			}
			if err := os.WriteFile(secret, []byte("private replacement\n"), 0o600); err != nil {
				t.Fatalf("write secret: %v", err)
			}
			captured, err := rootedpath.CaptureRoot(root)
			if err != nil {
				t.Fatalf("capture root: %v", err)
			}
			defer captured.Close()

			baseline := plannedDiffEntry(t, destination, artifact.HashFileContent(before))
			test.replace(t, destination, secret)
			reader := diffReader{project: captured, budget: physicalwork.NewPathBudget()}
			content, omitted, err := reader.readManagedFileForDiff(
				t.Context(),
				target.ScopeProject,
				outputtest.Parse(t, "AGENTS.md"),
				baseline,
				MaximumDryRunDiffInputBytes,
			)
			if err == nil {
				t.Fatal("readManagedFileForDiff returned nil error after replacement")
			}
			if omitted {
				t.Fatal("readManagedFileForDiff classified replacement as oversized")
			}
			if len(content) != 0 {
				t.Fatalf("readManagedFileForDiff returned replaced content %q", content)
			}
			if strings.Contains(err.Error(), "private replacement") {
				t.Fatalf("replacement content leaked through diagnostic: %v", err)
			}
		})
	}
}

func TestReadManagedFileForDiffPreservesExecutableIdentityClass(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	before := []byte("planned content\n")
	destination := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(destination, before, 0o700); err != nil {
		t.Fatalf("write executable destination: %v", err)
	}
	if err := os.Chmod(destination, 0o700); err != nil {
		t.Fatalf("set executable destination mode: %v", err)
	}
	captured, err := rootedpath.CaptureRoot(root)
	if err != nil {
		t.Fatalf("capture root: %v", err)
	}
	defer captured.Close()

	reader := diffReader{project: captured, budget: physicalwork.NewPathBudget()}
	content, omitted, err := reader.readManagedFileForDiff(
		t.Context(),
		target.ScopeProject,
		outputtest.Parse(t, "AGENTS.md"),
		plannedDiffEntry(t, destination, artifact.HashFileContentWithExecutable(before, true)),
		MaximumDryRunDiffInputBytes,
	)
	if err != nil {
		t.Fatalf("readManagedFileForDiff rejected unchanged executable identity: %v", err)
	}
	if omitted {
		t.Fatal("readManagedFileForDiff omitted unchanged bounded content")
	}
	if string(content) != string(before) {
		t.Fatalf("readManagedFileForDiff content = %q, want %q", content, before)
	}
}

func TestReadManagedFileForDiffOmitsBeforeRetainingOversizedContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	content := []byte(strings.Repeat("x", 65))
	destination := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(destination, content, 0o600); err != nil {
		t.Fatalf("write destination: %v", err)
	}
	captured, err := rootedpath.CaptureRoot(root)
	if err != nil {
		t.Fatalf("capture root: %v", err)
	}
	defer captured.Close()

	reader := diffReader{project: captured, budget: physicalwork.NewPathBudget()}
	got, omitted, err := reader.readManagedFileForDiff(
		t.Context(),
		target.ScopeProject,
		outputtest.Parse(t, "AGENTS.md"),
		plannedDiffEntry(t, destination, artifact.HashFileContent(content)),
		64,
	)
	if err != nil {
		t.Fatalf("readManagedFileForDiff returned error: %v", err)
	}
	if !omitted {
		t.Fatal("readManagedFileForDiff retained oversized content")
	}
	if len(got) != 0 {
		t.Fatalf("readManagedFileForDiff content length = %d, want 0", len(got))
	}
}
