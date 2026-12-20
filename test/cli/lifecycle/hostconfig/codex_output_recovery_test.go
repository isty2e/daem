package cli_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestApplyRetiresMissingSkillWithProjectSettings(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	fixture := nativefixture.RecoveryFixture{
		Manifest:    filepath.Join(workspace, "daem.toml"),
		Destination: filepath.Join(workspace, ".codex", "config.toml"),
		Kind:        "absent",
	}
	source := filepath.Join(workspace, "src", "bravo")
	const content = "---\nname: bravo\ndescription: sample\n---\n"
	testkit.WriteFile(t, source, "SKILL.md", content)
	testkit.WriteFile(t, workspace, "daem.toml", codexProjectHeader+fmt.Sprintf("[[skill]]\nname='bravo'\nscope='global'\nsource={path=%q,mode='vendor'}\n", source))
	nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "apply", "--yes")
	skill := filepath.Join(os.Getenv("HOME"), ".agents", "skills", "bravo")
	testkit.AssertFileContent(t, filepath.Join(skill, "SKILL.md"), content)
	testkit.AssertOwnershipClaimCount(t, fixture.Manifest, 1)
	if err := os.RemoveAll(skill); err != nil {
		t.Fatal(err)
	}

	nativefixture.WriteRecoveryDesired(t, fixture, "after-model", "")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
	fixture.Paths, err = paths.Resolve(fixture.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	tracked := []string{skill, fixture.Destination, fixture.Paths.StatefilePath, fixture.Paths.OwnershipRegistryPath}
	before := nativefixture.SnapshotRecoveryPaths(t, tracked...)
	if code, out, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "before-state", "apply", "--yes"); code != nativefixture.RecoveryExit {
		t.Fatalf("apply did not reach the state commit boundary: %d %s %s", code, out, stderr)
	}
	testkit.AssertPathMissing(t, skill)
	nativefixture.RequireRecoveryDryRun(t, fixture, "needs_rollback")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "recover", "--yes")
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, tracked...)) {
		t.Fatal("rollback must restore state and ownership while leaving both outputs absent")
	}

	nativefixture.RunRecoveryCommand(t, fixture, "none", "apply", "--yes")
	nativefixture.RequireRecoveryDesired(t, fixture)
	testkit.AssertPathMissing(t, skill)
	testkit.AssertOwnershipClaimCount(t, fixture.Manifest, 1)
}

func TestRecoverKeepsRecordedOrdinaryCodexPlacement(t *testing.T) {
	for _, useManifestHome := range []bool{false, true} {
		name := "historical-default"
		if useManifestHome {
			name = "explicit-home"
		}
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nativefixture.SetRecoveryEnvironment(t, root)
			workspace := filepath.Join(root, "workspace")
			manifest := filepath.Join(workspace, "daem.toml")
			recorded := filepath.Join(os.Getenv("HOME"), ".codex")
			other := os.Getenv("CODEX_HOME")
			selector := ""
			if useManifestHome {
				t.Setenv("CODEX_HOME", "")
				recorded = filepath.Join(root, "recorded")
				selector = fmt.Sprintf("codex_home = %q\n", recorded)
			} else {
				// The process fixture supplies CODEX_HOME. Make its locator an
				// alias of the historical default at capture.
				if err := os.MkdirAll(recorded, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(other); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(recorded, other); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			source := filepath.Join(workspace, "rules.md")
			const declaration = "version=1\n%stargets=['codex']\n[instructions.global]\nscope='global'\nsource=%q\n"
			writeManifest := func(homeSelector string) {
				t.Helper()
				testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(declaration, homeSelector, source))
			}
			run := func(args ...string) (int, string, string) {
				t.Helper()
				return testkit.RunCapturedCLI(append(args, "--manifest", manifest)...)
			}
			testkit.WriteFile(t, workspace, "rules.md", "captured instructions\n")
			writeManifest(selector)
			if code, out, stderr := run("lock"); code != 0 {
				t.Fatalf("lock: %d %s %s", code, out, stderr)
			}
			recordedOutput := filepath.Join(recorded, "AGENTS.md")
			fixture := nativefixture.RecoveryFixture{Manifest: manifest, Destination: recordedOutput}
			if code, out, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "ordinary-before-state", "apply", "--yes"); code != nativefixture.RecoveryExit {
				t.Fatalf("apply did not reach the state commit boundary: %d %s %s", code, out, stderr)
			}
			testkit.AssertFileContent(t, recordedOutput, "captured instructions\n")

			if useManifestHome {
				code, out, stderr := run("recover", "--dry-run")
				if code == 0 || !strings.Contains(stderr, "CODEX_HOME") || !strings.Contains(stderr, "daem recover --dry-run") {
					t.Fatalf("manifest-only recovery did not explain how to select the original home: %d %s %s", code, out, stderr)
				}
			}

			other = filepath.Join(root, "different")
			writeManifest(fmt.Sprintf("codex_home = %q\n", other))
			t.Setenv("CODEX_HOME", other)
			testkit.WriteFile(t, other, "AGENTS.md", "unrelated instructions\n")
			if useManifestHome {
				if code, out, _ := run("recover", "--yes"); code == 0 {
					t.Fatalf("recovery accepted another home: %s", out)
				}
				testkit.AssertFileContent(t, recordedOutput, "captured instructions\n")
				// A configured original home must not depend on the unused default.
				testkit.WriteFile(t, os.Getenv("HOME"), ".codex", "not a directory\n")
				t.Setenv("CODEX_HOME", recorded)
			}
			if code, out, stderr := run("recover", "--yes"); code != 0 {
				t.Fatalf("recovery at recorded destination: %d %s %s", code, out, stderr)
			}
			testkit.AssertPathMissing(t, recordedOutput)
			testkit.AssertFileContent(t, filepath.Join(other, "AGENTS.md"), "unrelated instructions\n")
			testkit.AssertNoRecoveryArtifacts(t, workspace)
		})
	}
}
