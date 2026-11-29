package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestApplyRecoversAnAbsentGlobalMCPRetirement(t *testing.T) {
	for _, tc := range []struct {
		name, boundary, recovery string
		version                  int
		mixed                    bool
	}{
		{"ordinary", "ordinary-after-state", "needs_finalize", 23, false},
		{"with a native whole file", "native-ordinary-host", "needs_rollback", 24, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nativefixture.SetRecoveryEnvironment(t, root)
			workspace := filepath.Join(root, "workspace")
			project := mcpCLIProject{root: workspace, manifestPath: filepath.Join(workspace, "daem.toml")}
			mcpPath := filepath.Join(os.Getenv("HOME"), ".claude.json")
			prefsPath := filepath.Join(workspace, ".claude", "prefs.json")
			const preferences = `
[[agent_config]]
id = "prefs"
path = "prefs.json"
source = "./prefs.json"
ownership = "document"
`
			writeMCPManifest(t, workspace, mcpManifestSpec{
				Target: "claude-code", Scope: "global", Command: "node", Args: []string{"server.js"},
			})
			retainedClaims := 0
			if tc.mixed {
				retainedClaims = 1
				manifest := string(testkit.ReadFile(t, project.manifestPath))
				testkit.WriteFile(t, workspace, "daem.toml", manifest+preferences)
				testkit.WriteFile(t, workspace, "prefs.json", `{"theme":"before"}`)
			}
			writeClaudeGlobalMCPConfigWithSiblings(t, mcpPath, "")
			run := func(args ...string) string {
				t.Helper()
				return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", project.manifestPath)...)
			}
			run("lock")
			run("apply", "--yes")
			testkit.AssertOwnershipClaimCount(t, project.manifestPath, 1+retainedClaims)

			writeClaudeGlobalMCPConfigWithSiblings(t, mcpPath, "")
			before := testkit.ReadFile(t, mcpPath)
			beforeInfo, err := os.Stat(mcpPath)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.mixed {
				writeMCPManifest(t, workspace, mcpManifestSpec{
					Target: "claude-code", Scope: "project", Command: "node", Args: []string{"server.js"},
				})
				run("lock")
				code, out, stderr := testkit.RunCapturedCLI("apply", "--manifest", project.manifestPath, "--dry-run", "--json")
				plan := clijson.DecodePlan(t, []byte(out))
				if code == 0 || !plan.HasErrors {
					t.Fatalf("changing the scope must not turn a missing prior entry into a retirement: %s %s", out, stderr)
				}
			}
			writeMCPManifestWithoutServers(t, workspace)
			if tc.mixed {
				if err := os.Chmod(prefsPath, 0o640); err != nil {
					t.Fatal(err)
				}
				manifest := string(testkit.ReadFile(t, project.manifestPath))
				testkit.WriteFile(t, workspace, "daem.toml", manifest+preferences)
				testkit.WriteFile(t, workspace, "prefs.json", `{"theme":"after"}`)
			}
			run("lock")
			if !tc.mixed {
				status := clijson.DecodePlan(t, []byte(run("status", "--json")))
				if status.HasErrors || len(status.Actions) != 1 ||
					status.Actions[0].Kind != "record" || status.Actions[0].Reason != "removed_from_manifest" {
					t.Fatalf("status should show management-only retirement, got %+v", status)
				}
			}

			resolved, err := paths.Resolve(project.manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			fixture := nativefixture.RecoveryFixture{Manifest: project.manifestPath, Paths: resolved, Destination: prefsPath}
			if code, out, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, tc.boundary, "apply", "--yes"); code != nativefixture.RecoveryExit {
				t.Fatalf("apply did not reach the interruption boundary: %d %s %s", code, out, stderr)
			}
			entries, err := os.ReadDir(resolved.RecoveryDir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("expected one interrupted operation: %v (%v)", entries, err)
			}
			var record struct {
				Version int `json:"version"`
			}
			if err := json.Unmarshal(testkit.ReadFile(t, filepath.Join(resolved.RecoveryDir, entries[0].Name(), "journal.json")), &record); err != nil || record.Version != tc.version {
				t.Fatalf("want journal v%d, got v%d (%v)", tc.version, record.Version, err)
			}
			nativefixture.RequireRecoveryDryRun(t, fixture, tc.recovery)
			run("recover", "--yes")
			if tc.mixed {
				testkit.AssertFileContent(t, prefsPath, `{"theme":"before"}`)
				nativefixture.RequireSharedMode(t, prefsPath, 0o640)
				testkit.AssertOwnershipClaimCount(t, project.manifestPath, 1+retainedClaims)
				run("apply", "--yes")
				testkit.AssertFileContent(t, prefsPath, `{"theme":"after"}`)
			}

			testkit.AssertFileContent(t, mcpPath, string(before))
			afterInfo, err := os.Stat(mcpPath)
			if err != nil || !os.SameFile(beforeInfo, afterInfo) {
				t.Fatalf("retirement replaced the shared document: %v", err)
			}
			assertClaudeGlobalMCPStateSubjectMissing(t, loadMCPStatefile(t, workspace), "context7")
			testkit.AssertOwnershipClaimCount(t, project.manifestPath, retainedClaims)
			testkit.AssertNoRecoveryArtifacts(t, workspace)

			plan := clijson.DecodePlan(t, []byte(run("apply", "--dry-run", "--json")))
			if plan.HasErrors {
				t.Fatalf("repeat plan was blocked after retirement: %+v", plan)
			}
			for _, action := range plan.Actions {
				if action.Kind != "noop" {
					t.Fatalf("unexpected work after retirement: %+v", action)
				}
			}
		})
	}
}

func TestApplyRetiresAnAbsentHookAndPreservesItsContainer(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	profile := os.Getenv("CLAUDE_CONFIG_DIR")
	path := filepath.Join(profile, "settings.json")
	run := func(args ...string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
	}

	first := claudeStopHook{"first", "echo first"}
	second := claudeStopHook{"second", "echo second"}
	writeClaudeHookKeyManifest(t, workspace, "global", "before", first, second)
	run("lock")
	run("apply", "--yes")
	testkit.AssertOwnershipClaimCount(t, manifest, 2)
	writeClaudeHookKeyManifest(t, workspace, "global", "before", second)
	run("lock")

	const edited = `{"model":"before","hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo edited"}]},{"hooks":[{"type":"command","command":"echo second"}]}]}}`
	testkit.WriteFile(t, profile, "settings.json", edited)
	if code, _, _ := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code == 0 {
		t.Fatal("applied retirement despite an unexplained change to the Hooks projection")
	}
	testkit.AssertFileContent(t, path, edited)
	testkit.AssertOwnershipClaimCount(t, manifest, 2)

	const onlySecond = `{ "model":"before", "hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo second"}]}]} }`
	testkit.WriteFile(t, profile, "settings.json", onlySecond)
	writeClaudeHookKeyManifest(t, workspace, "global", "before", claudeStopHook{"second", "echo changed"})
	run("lock")
	if code, _, _ := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code == 0 {
		t.Fatal("an absent hook authorized changing the remaining Hooks projection")
	}
	testkit.AssertFileContent(t, path, onlySecond)
	testkit.AssertOwnershipClaimCount(t, manifest, 2)

	writeClaudeHookKeyManifest(t, workspace, "global", "before", second)
	run("lock")
	run("apply", "--yes")
	testkit.AssertFileContent(t, path, onlySecond)
	testkit.AssertOwnershipClaimCount(t, manifest, 2)
	if state := loadMCPStatefile(t, workspace); len(state.ManagedAggregates()) != 2 {
		t.Fatalf("expected the surviving hook and settings key, got %v", state.ManagedAggregates())
	}

	testkit.WriteFile(t, profile, "settings.json", `{"model":"before","unmanaged":true,"hooks":{"Stop":[]}}`)
	writeClaudeHookKeyManifest(t, workspace, "global", "after")
	run("lock")
	run("apply", "--yes")
	var settings struct {
		Model     string                       `json:"model"`
		Unmanaged bool                         `json:"unmanaged"`
		Hooks     map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, path), &settings); err != nil {
		t.Fatal(err)
	}
	groups, retained := settings.Hooks["Stop"]
	if settings.Model != "after" || !settings.Unmanaged || !retained || groups == nil || len(groups) != 0 {
		t.Fatalf("independent native edit did not preserve the empty Hooks container: %+v", settings)
	}
	testkit.AssertOwnershipClaimCount(t, manifest, 1)
	if state := loadMCPStatefile(t, workspace); len(state.ManagedAggregates()) != 1 {
		t.Fatalf("only the settings key should remain managed, got %v", state.ManagedAggregates())
	}
}

func TestRecoverAbsentOrdinaryHookWithAnEmptyContainer(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	profile := os.Getenv("CLAUDE_CONFIG_DIR")
	path := filepath.Join(profile, "settings.json")
	run := func(args ...string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
	}

	writeClaudeHookKeyManifest(t, workspace, "global", "", claudeStopHook{"retire", "echo retiring"})
	run("lock")
	run("apply", "--yes")
	testkit.AssertOwnershipClaimCount(t, manifest, 1)

	const empty = `{ "hooks": { "Stop": [] }, "unmanaged": true }`
	testkit.WriteFile(t, profile, "settings.json", empty)
	writeClaudeHookKeyManifest(t, workspace, "global", "")
	run("lock")

	resolved, err := paths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	fixture := nativefixture.RecoveryFixture{Manifest: manifest, Paths: resolved, Destination: path}
	if code, out, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "ordinary-after-state", "apply", "--yes"); code != nativefixture.RecoveryExit {
		t.Fatalf("apply did not reach the interruption boundary: %d %s %s", code, out, stderr)
	}
	nativefixture.RequireRecoveryDryRun(t, fixture, "needs_finalize")
	run("recover", "--yes")
	testkit.AssertFileContent(t, path, empty)
	testkit.AssertOwnershipClaimCount(t, manifest, 0)
	testkit.AssertNoRecoveryArtifacts(t, workspace)
}
