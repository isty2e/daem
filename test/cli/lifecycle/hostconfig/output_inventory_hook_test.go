package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

const (
	inventoryCodex = "version = 1\ntargets = ['codex']\n"
	inventoryAlpha = `
[[hook]]
name = "alpha"
event = "Stop"
command = "alpha"
scope = "global"
targets = ["codex"]
`
	inventoryBeta = `
[[hook]]
name = "beta"
event = "Stop"
command = "beta"
scope = "global"
targets = ["codex"]
`
	excludeAlpha = `
[[unmanaged]]
resources = ["hook/alpha"]
scope = "global"
targets = ["codex"]
`
	liveAlphaBeta = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"alpha"},{"type":"command","command":"beta"}]}]}}`
	liveBeta      = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"beta"}]}]}}`
)

func TestListOutputsPendingGlobalHookClaim(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.SetRecoveryEnvironment(t, t.TempDir())
	host := os.Getenv("CODEX_HOME")
	files := []string{filepath.Join(host, "hooks.json")}
	paths, err := daempaths.Resolve(p.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.root, "daem.toml", inventoryCodex+inventoryAlpha)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install alpha", "apply", "--manifest", p.manifestPath, "--yes")
	state := testkit.ReadFile(t, paths.StatefilePath)
	const pending = inventoryCodex + inventoryAlpha + excludeAlpha + inventoryBeta
	testkit.WriteFile(t, p.root, "daem.toml", pending)
	runMCPLock(t, p)
	testkit.WriteFile(t, host, "hooks.json", liveAlphaBeta)

	alpha, beta := []string{"hook/alpha"}, []string{"hook/beta"}
	requireInventory(t, inventoryAt(t, p, files), alpha, beta, nil)
	if err := os.Remove(paths.StatefilePath); err != nil {
		t.Fatal(err)
	}
	orphan := inventoryAt(t, p, files)
	requireInventory(t, orphan, nil, nil, beta)
	if orphan.Blocked[0].Reason != "ownership_state_conflict" {
		t.Fatalf("claim without State: %+v", orphan.Blocked)
	}
	testkit.WriteFile(t, filepath.Dir(paths.StatefilePath), "state.json", string(state))

	// Restore the original local record and both handlers against another owner's claim.
	runMCPCLIExpect(t, 0, "release alpha", "release", "hook", "alpha", "--manifest", p.manifestPath, "--yes")
	other := t.TempDir()
	owner := filepath.Join(other, "daem.toml")
	testkit.WriteFile(t, other, "daem.toml", inventoryCodex+inventoryBeta)
	runMCPCLIExpect(t, 0, "lock second workspace", "lock", "--manifest", owner)
	testkit.WriteFile(t, host, "hooks.json", liveBeta)
	runMCPCLIExpect(t, 0, "adopt beta elsewhere", "apply", "--manage-existing", "--yes", "--manifest", owner)
	testkit.WriteFile(t, host, "hooks.json", liveAlphaBeta)
	testkit.WriteFile(t, filepath.Dir(paths.StatefilePath), "state.json", string(state))

	for _, locked := range []bool{true, false} {
		if !locked {
			if err := os.Remove(p.lockfilePath); err != nil {
				t.Fatal(err)
			}
		}
		conflict := inventoryAt(t, p, files)
		requireInventory(t, conflict, alpha, nil, []string{"hook/alpha", "hook/beta"})
		for _, row := range conflict.Blocked {
			if row.Reason != "ownership_conflict" || !strings.Contains(row.Detail, owner) || strings.Contains(row.Detail, "command") {
				t.Fatalf("foreign claim locked=%t: %+v", locked, row)
			}
		}
	}
}

func TestListOutputsHookNameAndHandlerAreIndependent(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.SetRecoveryEnvironment(t, t.TempDir())
	manifest := "version=1\ntargets=['codex','opencode']\n" + inventoryOther
	testkit.WriteFile(t, p.root, "daem.toml", manifest+inventoryAlpha)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install", "apply", "--manifest", p.manifestPath, "--yes")
	host := os.Getenv("CODEX_HOME")
	files := []string{filepath.Join(host, "hooks.json"), filepath.Join(p.root, "opencode.json")}
	testkit.WriteFile(t, host, "hooks.json", liveAlphaBeta)
	replacement := strings.Replace(inventoryBeta, `name = "beta"`, `name = "alpha"`, 1)
	testkit.WriteFile(t, p.root, "daem.toml", manifest+replacement)
	runMCPLock(t, p)
	const other = "projection/opencode.project.mcp-server/other"
	records := []string{"hook/alpha", other}
	requireInventory(t, inventoryAt(t, p, files), records, []string{"hook/alpha"}, nil)

	testkit.WriteFile(t, p.root, "daem.toml", manifest+inventoryAlpha+excludeAlpha+inventoryBeta)
	runMCPLock(t, p)
	testkit.WriteFile(t, host, "hooks.json", liveBeta)
	requireInventory(t, inventoryAt(t, p, files), records, nil, nil)
	runMCPCLIExpect(t, 0, "release possible edit", "release", "hook", "alpha", "--manifest", p.manifestPath, "--yes")
	testkit.AssertFileContent(t, files[0], liveBeta)
	requireInventory(t, inventoryAt(t, p, files), []string{other}, []string{"hook/beta"}, nil)
}

func TestListOutputsHookSupplyIsPerRequest(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.SetRecoveryEnvironment(t, t.TempDir())
	testkit.WriteFile(t, p.root, "daem.toml", inventoryCodex+inventoryBeta+inventoryAlpha)
	runMCPLock(t, p)
	host := os.Getenv("CODEX_HOME")
	files := []string{filepath.Join(host, "hooks.json")}
	testkit.WriteFile(t, host, "hooks.json", liveAlphaBeta)

	// Alpha is still a concrete contender even though its locked command differs.
	stale := strings.Replace(inventoryAlpha, `command = "alpha"`, `command = "beta"`, 1)
	testkit.WriteFile(t, p.root, "daem.toml", inventoryCodex+inventoryBeta+stale)
	requireInventory(t, inventoryAt(t, p, files), nil, nil, nil)

	unresolved := strings.Replace(inventoryAlpha, `command = "alpha"`, `command = "{hook_file:guard}"`, 1) + `
[hook_asset.guard]
source = "` + filepath.ToSlash(filepath.Join(p.root, "hooks/not-resolved.sh")) + `"
scope = "global"
kind = "file"
`
	testkit.WriteFile(t, p.root, "daem.toml", inventoryCodex+inventoryBeta+unresolved)
	requireInventory(t, inventoryAt(t, p, files), nil, []string{"hook/beta"}, nil)
	assertInventoryRelockHint(t, inspectOutputs(t, p, files, 0), p.manifestPath, true)
}
