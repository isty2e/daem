package cli_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestListOutputsKeepsRecordedInventoryWhenHookAssetTargetsChange(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	testkit.SetDefaultRootEnv(t, root)

	owner := filepath.Join(root, "owner", "daem.toml")
	testkit.WriteFile(t, filepath.Dir(owner), "daem.toml", `version = 1
targets = ["claude-code"]

[[hook]]
name = "other"
event = "Stop"
scope = "global"
command = "true"
targets = ["claude-code"]
`)
	runHookAssetCLI(t, []string{"lock", "--manifest", owner}, 0)
	runHookAssetCLI(t, []string{"apply", "--manifest", owner, "--yes"}, 0)

	manifest := filepath.Join(root, "daem.toml")
	source := filepath.Join(root, "hooks", "guard.sh")
	writeGuard := func(host string) {
		testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version = 1
targets = ["codex", "claude-code"]

[hook_asset.guard]
source = %q
scope = "global"
kind = "file"
executable = true

[[hook]]
name = "protect"
event = "Stop"
scope = "global"
command = "{hook_file:guard} --check"
targets = [%q]
`, source, host))
	}
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	writeGuard("codex")
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--manifest", manifest, "--yes"}, 0)

	writeGuard("claude-code")
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	hashSegment := strings.ReplaceAll(hookAssetHash(installedGuard, true), ":", "-")
	assetPath := filepath.Join(paths.DataDir, "hook-assets", "guard", hashSegment, "asset")
	testkit.AssertFileContent(t, assetPath, installedGuard)
	watched := []string{
		paths.StatefilePath, paths.OwnershipRegistryPath, assetPath,
		filepath.Join(home, ".codex", "hooks.json"), filepath.Join(home, ".claude", "settings.json"),
	}
	before := nativefixture.SnapshotRecoveryPaths(t, watched...)
	lockBefore := nativefixture.SnapshotRecoveryPaths(t, paths.LockfilePath)

	list := []string{"list", "outputs", "--manifest", manifest}
	for _, selected := range []string{"", "codex", "claude-code"} {
		args := slices.Clone(list)
		if selected != "" {
			args = append(args, "--target", selected)
		}
		inventory := readHookLockInventory(t, args)
		if selected == "claude-code" {
			if len(inventory.Managed) != 0 {
				t.Fatalf("new target acquired managed outputs before apply: %+v", inventory.Managed)
			}
		} else {
			assertCodexGuardInventory(t, inventory)
		}
		if len(inventory.Unmanaged) != 0 {
			t.Fatalf("selection %q reports unqualified occupancy: %+v", selected, inventory.Unmanaged)
		}
		if selected == "codex" {
			if len(inventory.Blocked) != 0 {
				t.Fatalf("Codex selection included a Claude Code conflict: %+v", inventory.Blocked)
			}
		} else if len(inventory.Blocked) != 1 || inventory.Blocked[0].ResourceID != "hook/protect" ||
			inventory.Blocked[0].Reason != string(reconcile.ReasonOwnershipConflict) ||
			!slices.Equal(inventory.Blocked[0].Targets, []string{"claude-code"}) {
			t.Fatalf("selection %q lost the observable Claude Code ownership conflict: %+v", selected, inventory.Blocked)
		}
	}
	human, _ := runHookAssetCLI(t, append(slices.Clone(list), "--target", "claude-code"), 0)
	assertInventoryRelockHint(t, human, manifest, true)
	human, _ = runHookAssetCLI(t, append(slices.Clone(list), "--target", "codex"), 0)
	assertInventoryRelockHint(t, human, manifest, false)
	if !maps.Equal(lockBefore, nativefixture.SnapshotRecoveryPaths(t, paths.LockfilePath)) {
		t.Fatal("list outputs changed the lockfile")
	}

	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	human, _ = runHookAssetCLI(t, list, 0)
	assertInventoryRelockHint(t, human, manifest, false)
	assertCodexGuardInventory(t, readHookLockInventory(t, list))
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
		t.Fatal("inspection or relocking changed host files or management records")
	}
}

func TestListOutputsKeepsRecordedInventoryWhenHookAssetIsNotLocked(t *testing.T) {
	root, manifest, asset := installSharedGuard(t)
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, root, "daem.toml", hookAssetManifest("{hook_file:guard} --check")+`

[hook_asset.new-guard]
source = "hooks/not-resolved-by-inventory.sh"
kind = "file"

[[hook]]
name = "new-hook"
event = "Stop"
command = "{hook_file:new-guard}"
targets = ["codex"]
`)
	watched := []string{paths.StatefilePath, paths.OwnershipRegistryPath, asset, filepath.Join(root, ".codex", "hooks.json")}
	before := nativefixture.SnapshotRecoveryPaths(t, watched...)
	list := []string{"list", "outputs", "--manifest", manifest, "--target", "codex"}

	for _, missingLock := range []bool{false, true} {
		if missingLock {
			if err := os.Remove(paths.LockfilePath); err != nil {
				t.Fatal(err)
			}
		}
		lockBefore := nativefixture.SnapshotRecoveryPaths(t, paths.LockfilePath)
		inventory := readHookLockInventory(t, list)
		assertGuardRecords(t, inventory, "claude-code", "codex")
		if len(inventory.Unmanaged) != 0 || len(inventory.Blocked) != 0 {
			t.Fatalf("missing lock=%t: unqualified path appeared as an output row: %+v", missingLock, inventory)
		}
		human, _ := runHookAssetCLI(t, list, 0)
		assertInventoryRelockHint(t, human, manifest, true)
		if !maps.Equal(lockBefore, nativefixture.SnapshotRecoveryPaths(t, paths.LockfilePath)) {
			t.Fatal("list outputs created or changed a lockfile")
		}
	}
	testkit.WriteFile(t, root, "daem.toml", `version = 1
targets = ["codex", "claude-code"]
[[unmanaged]]
resources = ["hook/protect"]
scope = "project"
targets = ["codex"]
`)
	assertGuardRecords(t, readHookLockInventory(t, list), "claude-code", "codex")
	testkit.AssertPathMissing(t, paths.LockfilePath)
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
		t.Fatal("list outputs changed host files or management records")
	}
}

func TestApplyBlocksHookWhoseSharedAssetTargetsChanged(t *testing.T) {
	root, manifest, asset := installSharedGuard(t)
	narrowed := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
		"targets = [\"codex\", \"claude-code\"]\ntimeout", "targets = [\"claude-code\"]\ntimeout", 1)
	testkit.WriteFile(t, root, "daem.toml", narrowed)

	watched := []string{
		filepath.Join(root, ".daem", "state.json"), asset,
		filepath.Join(root, ".codex", "hooks.json"), filepath.Join(root, ".claude", "settings.json"),
	}
	before := nativefixture.SnapshotRecoveryPaths(t, watched...)
	args := []string{"apply", "--manifest", manifest, "--target", "claude-code"}
	stdout, _ := runHookAssetCLI(t, append(slices.Clone(args), "--dry-run", "--json"), 1)
	preview := clijson.DecodePlan(t, []byte(stdout))
	blocked := false
	for _, action := range preview.Actions {
		if action.ResourceID == "hook/protect" && action.Reason == string(reconcile.ReasonStaleLock) {
			blocked = true
			break
		}
	}
	if !blocked {
		t.Fatalf("preview did not block the dependent hook with stale_lock:\n%s", stdout)
	}
	runHookAssetCLI(t, append(slices.Clone(args), "--yes"), 1)
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
		t.Fatal("a blocked apply changed the hook, asset, or management record")
	}
}

func TestListOutputsDoesNotMatchUnexpandedStaleHook(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	const command = "{hook_file:guard} --check"
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	shared := hookAssetManifest(command)
	testkit.WriteFile(t, root, "daem.toml", shared)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

	testkit.WriteFile(t, root, "daem.toml", strings.Replace(shared,
		"targets = [\"codex\", \"claude-code\"]\ntimeout", "targets = [\"claude-code\"]\ntimeout", 1))
	testkit.WriteFile(t, root, ".claude/settings.json", `{
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "{hook_file:guard} --check", "timeout": 5}]}]}
}`)

	inventory := readHookLockInventory(t, []string{"list", "outputs", "--manifest", manifest, "--target", "claude-code"})
	if len(inventory.Unmanaged) != 0 {
		t.Fatalf("an unexpanded command matched an unmanaged hook: %+v", inventory.Unmanaged)
	}
}

func readHookLockInventory(t *testing.T, args []string) hookAssetInventory {
	t.Helper()
	stdout, stderr := runHookAssetCLI(t, append(slices.Clone(args), "--json"), 0)
	var payload struct {
		Version int `json:"schema_version"`
		hookAssetInventory
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("decode inventory: %v\n%s", err, stdout)
	}
	if payload.Version != 9 || stderr != "" {
		t.Fatalf("expected an ordinary v9 inventory without prose on stderr: v%d, %q", payload.Version, stderr)
	}
	return payload.hookAssetInventory
}

func assertCodexGuardInventory(t *testing.T, inventory hookAssetInventory) {
	t.Helper()
	assertGuardRecords(t, inventory, "codex")
	for _, row := range inventory.Managed {
		if row.ResourceID == "hook/protect" && !slices.Equal(row.Targets, []string{"codex"}) {
			t.Fatalf("recorded hook targets = %v, want only Codex", row.Targets)
		}
	}
}

func assertGuardRecords(t *testing.T, inventory hookAssetInventory, assetTargets ...string) {
	t.Helper()
	classes := map[string]int{}
	for _, row := range inventory.Managed {
		classes[row.ResourceID]++
		if row.ResourceID == "hook_asset/guard" && !slices.Equal(row.Targets, assetTargets) {
			t.Fatalf("recorded asset targets = %v, want %v", row.Targets, assetTargets)
		}
	}
	if classes["hook_asset/guard"] != 1 || classes["hook/protect"] != 1 || len(classes) != 2 {
		t.Fatalf("managed rows = %+v, want only the recorded hook and asset", inventory.Managed)
	}
}

func assertInventoryRelockHint(t *testing.T, human, manifest string, want bool) {
	t.Helper()
	hint := "daem lock --manifest " + manifest
	if strings.Contains(human, hint) != want {
		t.Fatalf("relock command %q present=%t, want %t:\n%s", hint, !want, want, human)
	}
}
