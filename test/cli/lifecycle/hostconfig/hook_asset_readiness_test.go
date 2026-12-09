package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestApplyDoesNotConfuseHookAssetsFromDifferentProjects(t *testing.T) {
	root, manifest, old := installSharedGuard(t)
	_, _, peer := installSharedGuard(t)
	onlyCodex := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
		"targets = [\"codex\", \"claude-code\"]\ntimeout = 5", "targets = [\"codex\"]\ntimeout = 5", 1)
	separateClaude := "\n[[hook]]\nname = 'peer'\nevent = 'Stop'\ncommand = " + strconv.Quote("sh '"+peer+"' --check") + "\ntargets = ['claude-code']\n"
	testkit.WriteFile(t, root, "daem.toml", onlyCodex+separateClaude)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--yes", "--manifest", manifest}, 0)

	claude := filepath.Join(root, ".claude", "settings.json")
	claudeBefore := string(testkit.ReadFile(t, claude))
	if !strings.Contains(claudeBefore, peer) || strings.Contains(claudeBefore, old) {
		t.Fatalf("fixture has not switched Claude to the other project: %s", claudeBefore)
	}
	const replacement = "#!/bin/sh\n: next\n"
	testkit.WriteFile(t, root, "hooks/guard.sh", replacement)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 0)

	testkit.AssertPathMissing(t, old)
	testkit.AssertFileContent(t, peer, installedGuard)
	testkit.AssertFileContent(t, claude, claudeBefore)
}

func TestStatusInspectsMissingAssetUsedBySelectedHook(t *testing.T) {
	root, manifest, path := installSharedGuard(t)
	literalHook := "version = 1\ntargets = ['codex', 'claude-code']\n\n[[hook]]\nname = 'protect'\nevent = 'Stop'\ncommand = " +
		strconv.Quote(path+" --check") + "\ntargets = ['codex', 'claude-code']\ntimeout = 5\n"
	testkit.WriteFile(t, root, "daem.toml", literalHook)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	out, _ := runHookAssetCLI(t, []string{"status", "--target", "codex", "--check", "--json", "--manifest", manifest}, 1)
	plan := clijson.DecodePlan(t, []byte(out))
	found := false
	for _, row := range plan.Actions {
		if row.Resource.Kind == "hook_asset" && row.Resource.Name == "guard" && row.Reason == "missing_output" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("status did not report the selected hook's missing asset: %s", out)
	}

	onlyClaude := strings.Replace(literalHook, "targets = ['codex', 'claude-code']\ntimeout", "targets = ['claude-code']\ntimeout", 1)
	writeSharedGuardInstruction(t, root, onlyClaude)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 0)
	testkit.AssertPathMissing(t, filepath.Join(root, ".codex", "hooks.json"))
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
	assertGuardConsumers(t, root, installedGuard, []string{"claude-code", "codex"})
}

func TestApplyIgnoreContinuesAfterLateHookAssetConflict(t *testing.T) {
	for _, test := range []struct {
		name    string
		targets []string
		actions int
	}{
		{name: "selected target", targets: []string{"codex"}, actions: 1},
		{name: "independent hook still uses the asset", actions: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			testLateHookAssetConflict(t, test.targets, test.actions)
		})
	}
}

func testLateHookAssetConflict(t *testing.T, targets []string, actions int) {
	t.Helper()

	root, manifest, previous := installSharedGuard(t)
	onlyClaude := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
		"targets = [\"codex\", \"claude-code\"]\ntimeout = 5", "targets = [\"claude-code\"]\ntimeout = 5", 1)
	addition := `
[hook_asset.next]
source = 'hooks/next.sh'
kind = 'file'
executable = true

[[hook]]
name = 'newcodex'
event = 'Stop'
command = '{hook_file:next} --check'
targets = ['codex']
timeout = 5
`
	const newScript = "#!/bin/sh\n: next\n"
	testkit.WriteFile(t, root, "hooks/next.sh", newScript)
	if len(targets) == 0 {
		onlyClaude = strings.Replace(onlyClaude, "timeout = 5", "timeout = 13", 1)
	}
	writeSharedGuardInstruction(t, root, onlyClaude+addition)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	next := hookAssetDestination(root, "next", hookAssetHash(newScript, true))
	if err := os.MkdirAll(filepath.Dir(next), 0o700); err != nil {
		t.Fatal(err)
	}
	codexFile := filepath.Join(root, ".codex", "hooks.json")
	codexBefore := string(testkit.ReadFile(t, codexFile))

	ctx := t.Context()
	prepared, err := applyworkflow.PlanWrite(ctx, applyworkflow.CommandInput{
		ManifestPath: manifest, ConflictPolicy: applyworkflow.IgnoreConflicts, TargetValues: targets,
	})
	defer prepared.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.DeferredOutputs) != 0 {
		t.Fatalf("initial plan has %d deferrals", len(prepared.DeferredOutputs))
	}
	testkit.WriteFile(t, filepath.Dir(next), filepath.Base(next), "independently created output\n")
	applied, err := applyworkflow.ExecuteWithOptions(ctx, prepared, applyworkflow.ExecuteOptions{})
	testkit.AssertFileContent(t, previous, installedGuard)
	testkit.AssertFileContent(t, codexFile, codexBefore)
	if err != nil {
		testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))
		t.Fatal(err)
	}
	if applied.ActionCount != actions {
		t.Fatalf("independent actions applied = %d, want %d", applied.ActionCount, actions)
	}
	if len(targets) == 0 {
		assertClaudeGuardTimeout(t, root, previous, 13)
		testkit.AssertFileContent(t, filepath.Join(root, "CLAUDE.md"), "# Independent instructions\n")
	}
	if len(applied.DeferredOutputs) == 0 {
		t.Fatal("the conflict was not reported")
	}
	for _, deferral := range applied.DeferredOutputs {
		if !deferral.Late {
			t.Fatalf("the previously clean plan should report only late deferrals: %+v", deferral)
		}
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
	testkit.AssertFileContent(t, next, "independently created output\n")
	assertGuardConsumers(t, root, installedGuard, []string{"claude-code", "codex"})
}

func assertClaudeGuardTimeout(t *testing.T, root, guardPath string, timeout int) {
	t.Helper()
	content := testkit.ReadFile(t, filepath.Join(root, ".claude", "settings.json"))
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Timeout int
			}
		}
	}
	if err := json.Unmarshal(content, &settings); err != nil {
		t.Fatal(err)
	}
	groups := settings.Hooks["Stop"]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 ||
		groups[0].Hooks[0].Command != guardPath+" --check" || groups[0].Hooks[0].Timeout != timeout {
		t.Fatalf("the selected Claude hook did not update while keeping its asset: %s", content)
	}
}
