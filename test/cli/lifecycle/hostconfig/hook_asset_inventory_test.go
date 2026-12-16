package cli_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func matchingSharedGuard(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	path := hookAssetStatePath("guard", hookAssetHash(installedGuard, true))
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	testkit.WriteFile(t, root, "daem.toml", hookAssetManifest("{hook_file:guard} --check"))
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	testkit.WriteFile(t, root, path, installedGuard)
	return root, manifest, path
}

func TestHookAssetHandoffPreparesFileUntilFirstAcceptance(t *testing.T) {
	root, manifest, path := matchingSharedGuard(t)

	adopt := []string{"adopt", "hook_asset", "guard", "--manifest", manifest, "--json"}
	preview, _ := runHookAssetCLI(t, append(adopt, "--dry-run"), 0)
	plan := clijson.DecodePlan(t, []byte(preview))
	if plan.Handoff == nil || !slices.Equal(plan.Handoff.Resources, []string{"hook_asset/guard"}) || len(plan.HookAssetUses) != 1 {
		t.Fatalf("expected only the file handoff: %+v", plan)
	}
	both := []string{"claude-code", "codex"}
	row := plan.HookAssetUses[0]
	if row.Before != nil || row.After == nil || !slices.Equal(row.After.PreparedTargets, both) ||
		row.FileWork == nil || row.FileWork.Kind != "adopt" || row.FileWork.Dependency != "independent" || len(row.Hooks) != 0 {
		t.Fatalf("expected file-only preparation: %+v", row)
	}

	written, _ := runHookAssetCLI(t, append(adopt, "--yes"), 0)
	if result := clijson.DecodeApplyResult(t, []byte(written)); !reflect.DeepEqual(result.HookAssetUses, plan.HookAssetUses) {
		t.Fatalf("adoption differed from the preview: %+v", result.HookAssetUses)
	}
	list := []string{"list", "outputs", "--manifest", manifest}
	prepared := readHookAssetInventory(t, list)
	assertHookAssetInventoryRow(t, prepared.Managed, path, "", both...)
	if !slices.Equal(prepared.Managed[0].PreparedTargets, both) || len(prepared.Managed[0].SubstitutionTargets) != 0 {
		t.Fatalf("preparation invented a handler: %+v", prepared.Managed)
	}

	applied, _ := runHookAssetCLI(t, []string{"apply", "--target", "codex", "--manifest", manifest, "--yes", "--json"}, 0)
	changes := clijson.DecodeApplyResult(t, []byte(applied)).HookAssetUses
	if len(changes) != 1 || changes[0].FileWork != nil || len(changes[0].Hooks) != 1 || !changes[0].Hooks[0].AcceptsRequest || len(changes[0].WithdrawTargets) != 0 {
		t.Fatalf("expected reuse without withdrawal: %+v", changes)
	}
	fulfilled := readHookAssetInventory(t, list)
	assertHookAssetInventoryRow(t, fulfilled.Managed, path, "", "codex")
	if got := fulfilled.Managed[0]; len(got.PreparedTargets) != 0 || !slices.Equal(got.SubstitutionTargets, []string{"codex"}) || !slices.Equal(got.ReferencingTargets, []string{"codex"}) {
		t.Fatalf("first acceptance did not replace the whole preparation: %+v", got)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, ".claude", "settings.json"))
}

func TestScriptWithdrawalDisclosesUnchangedFileCondition(t *testing.T) {
	root, manifest, path := matchingSharedGuard(t)
	runHookAssetCLI(t, []string{"adopt", "hook_asset", "guard", "--manifest", manifest, "--yes"}, 0)
	testkit.WriteFile(t, root, "daem.toml", "version=1\ntargets=['codex','claude-code']\n")
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

	testkit.WriteFile(t, root, path, "local edits")
	exit, status, diagnostic := testkit.RunCapturedCLI("status", "--manifest", manifest, "--target", "codex")
	if exit != 0 || !strings.Contains(status, "differs") {
		t.Errorf("withdrawal hid local edits: %s %s", status, diagnostic)
	}

	if err := os.Remove(filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
	exit, result, diagnostic := testkit.RunCapturedCLI("apply", "--yes", "--manifest", manifest, "--target", "codex")
	if exit != 0 || !strings.Contains(result, "missing") {
		t.Errorf("withdrawal hid the missing file: %s %s", result, diagnostic)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, path))
}

func TestListOutputsIncludesRecordedHookAssetConsumers(t *testing.T) {
	root, manifest, asset := installSharedGuard(t)
	writeOldGuardConsumerRecord(t, root)
	testkit.WriteFile(t, root, "daem.toml", "version = 1\ntargets = ['codex', 'claude-code']\n")
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

	claude := filepath.Join(root, ".claude", "settings.json")
	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, ".daem", "state.json")
	before := nativefixture.SnapshotRecoveryPaths(t, state, asset, claude)
	destination := filepath.ToSlash(hookAssetStatePath("guard", hookAssetHash(installedGuard, true)))
	for _, selected := range []string{"claude-code", "codex"} {
		args := []string{"list", "outputs", "--manifest", manifest, "--target", selected}
		inventory := readHookAssetInventory(t, args)
		assertHookAssetInventoryRow(t, inventory.Managed, destination, "", "claude-code", "codex")

		human, _ := runHookAssetCLI(t, args, 0)
		lineCount := 0
		for line := range strings.SplitSeq(human, "\n") {
			if strings.HasPrefix(line, "managed ") && strings.Contains(line, `resource="hook_asset/guard"`) &&
				strings.Contains(line, "targets=claude-code,codex") && strings.Contains(line, fmt.Sprintf("path=%q", destination)) {
				lineCount++
			}
		}
		if lineCount != 1 {
			t.Fatalf("expected one managed guard with both targets under %s:\n%s", selected, human)
		}
	}
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, state, asset, claude)) {
		t.Fatal("list outputs changed a host file or its management record")
	}
}

func TestListOutputsDoesNotCountLockOnlyHookAssetUse(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	shared := hookAssetManifest("{hook_file:guard} --check")
	onlyCodex := strings.Replace(shared, "targets = [\"codex\", \"claude-code\"]\ntimeout", "targets = [\"codex\"]\ntimeout", 1)
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	testkit.WriteFile(t, root, "daem.toml", onlyCodex)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--manifest", manifest, "--yes"}, 0)
	testkit.WriteFile(t, root, "daem.toml", shared)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	if err := os.Remove(filepath.Join(root, "hooks", "guard.sh")); err != nil {
		t.Fatal(err)
	}

	destination := filepath.ToSlash(hookAssetStatePath("guard", hookAssetHash(installedGuard, true)))
	args := []string{"list", "outputs", "--manifest", manifest}
	codex := readHookAssetInventory(t, append(slices.Clone(args), "--target", "codex"))
	assertHookAssetInventoryRow(t, codex.Managed, destination, "", "codex")
	claude := readHookAssetInventory(t, append(slices.Clone(args), "--target", "claude-code"))
	if len(claude.Managed) != 0 || len(claude.Unmanaged) != 0 {
		t.Fatalf("a lock-only hook changed the managed asset's inventory: %+v", claude)
	}
}

func TestListOutputsSeparatesRecordedAndProspectiveHookAssetPaths(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	testkit.SetDefaultRootEnv(t, root)

	manifest := filepath.Join(root, "daem.toml")
	source := filepath.Join(root, "hooks", "guard.sh")
	shared := fmt.Sprintf(`version = 1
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
targets = ["codex", "claude-code"]
timeout = 5
`, source)
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	testkit.WriteFile(t, root, "daem.toml", shared)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--manifest", manifest, "--yes"}, 0)
	writeOldGuardConsumerRecord(t, root)

	resolved, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	globalPath := func(script string) (string, string) {
		path := filepath.ToSlash(hookAssetStatePath("guard", hookAssetHash(script, true)))
		rel := strings.TrimPrefix(path, ".daem/")
		return "@data/" + rel, filepath.Join(resolved.DataDir, filepath.FromSlash(rel))
	}
	oldDestination, oldFile := globalPath(installedGuard)
	forgetFixtureAssetClaim(t, resolved.OwnershipRegistryPath, oldFile)
	if err := os.Remove(oldFile); err != nil {
		t.Fatal(err)
	}

	const updated = "#!/bin/sh\n: updated script\n"
	nextDestination, nextFile := globalPath(updated)
	onlyCodex := strings.Replace(shared, "targets = [\"codex\", \"claude-code\"]\ntimeout", "targets = [\"codex\"]\ntimeout", 1)
	testkit.WriteFile(t, root, "hooks/guard.sh", updated)
	testkit.WriteFile(t, root, "daem.toml", onlyCodex)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	testkit.WriteFile(t, filepath.Dir(nextFile), filepath.Base(nextFile), "host-owned output\n")
	watched := []string{resolved.StatefilePath, resolved.OwnershipRegistryPath, oldFile, nextFile}
	before := nativefixture.SnapshotRecoveryPaths(t, watched...)

	args := []string{"list", "outputs", "--manifest", manifest, "--target", "claude-code"}
	claude := readHookAssetInventory(t, args)
	assertHookAssetInventoryRow(t, claude.Managed, oldDestination, "", "claude-code", "codex")
	assertHookAssetInventoryRow(t, claude.Blocked, oldDestination, string(reconcile.ReasonOwnershipClaimMissing), "claude-code", "codex")
	if len(claude.Unmanaged) != 0 {
		t.Fatalf("Claude Code selection included a prospective Codex-only path: %+v", claude.Unmanaged)
	}

	both := readHookAssetInventory(t, append(slices.Clone(args), "--target", "codex"))
	assertHookAssetInventoryRow(t, both.Managed, oldDestination, "", "claude-code", "codex")
	assertHookAssetInventoryRow(t, both.Blocked, oldDestination, string(reconcile.ReasonOwnershipClaimMissing), "claude-code", "codex")
	assertHookAssetInventoryRow(t, both.Unmanaged, nextDestination, string(reconcile.ReasonUnmanagedOutputExists), "codex")
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
		t.Fatal("list outputs changed the recorded or prospective asset or its ownership")
	}
}

type hookAssetInventoryRow struct {
	ResourceID          string   `json:"resource_id"`
	Path                string   `json:"path"`
	Reason              string   `json:"reason"`
	Targets             []string `json:"targets"`
	PreparedTargets     []string `json:"prepared_targets"`
	SubstitutionTargets []string `json:"substitution_targets"`
	ReferencingTargets  []string `json:"referencing_targets"`
}

type hookAssetInventory struct {
	Managed   []hookAssetInventoryRow
	Unmanaged []hookAssetInventoryRow
	Blocked   []hookAssetInventoryRow
}

func readHookAssetInventory(t *testing.T, args []string) hookAssetInventory {
	t.Helper()
	stdout, _ := runHookAssetCLI(t, append(slices.Clone(args), "--json"), 0)
	var result hookAssetInventory
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode output inventory: %v\n%s", err, stdout)
	}
	isOtherResource := func(row hookAssetInventoryRow) bool { return row.ResourceID != "hook_asset/guard" }
	result.Managed = slices.DeleteFunc(result.Managed, isOtherResource)
	result.Unmanaged = slices.DeleteFunc(result.Unmanaged, isOtherResource)
	result.Blocked = slices.DeleteFunc(result.Blocked, isOtherResource)
	return result
}

func assertHookAssetInventoryRow(t *testing.T, rows []hookAssetInventoryRow, path, reason string, targets ...string) {
	t.Helper()
	if len(rows) != 1 || rows[0].Path != path || rows[0].Reason != reason || !slices.Equal(rows[0].Targets, targets) {
		t.Fatalf("guard rows = %+v, want one at %q (%s) for %v", rows, path, reason, targets)
	}
}

func forgetFixtureAssetClaim(t *testing.T, registryPath, asset string) {
	t.Helper()
	store, err := ownershipstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	address, err := ownership.NewManagedAddress(testkit.MustObservedPathAuthority(t, asset), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, found := registry.Exact(address)
	if !found {
		t.Fatalf("missing initial fixture claim for %q", asset)
	}
	if _, err := store.RemoveClaim(t.Context(), claim); err != nil {
		t.Fatal(err)
	}
}
