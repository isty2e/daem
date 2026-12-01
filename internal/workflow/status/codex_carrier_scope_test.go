package status

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/reconcile"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestStatusDoesNotObserveCodexForAnotherWorkspacesClaim(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "missing-codex-home"))

	project := filepath.Join(root, "project")
	manifest := filepath.Join(project, "daem.toml")
	writeTestFile(t, project, "daem.toml", `version = 1
targets = ["claude-code"]

[[mcp_server]]
name = "only-claude"
transport = "stdio"
command = "local-fixture"
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(root, "other")
	if err := os.MkdirAll(filepath.Join(other, ".daem"), 0o700); err != nil {
		t.Fatal(err)
	}
	locked, _ := statusCodexPluginExtensionLockfile(t, "documents", "documents@official")
	pending := relationPendingForLockedRecord(t, other, locked.Locked.Subjects()[0])
	claim := relationClaimForPending(t, pending)
	writeStatusCarrierClaims(t, manifest, claim)

	result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	assertStatusMCPPlanSubject(t, result.Reconciliation.Aggregates(), "only-claude")
	if actions := result.Reconciliation.Relations(); len(actions) != 0 {
		t.Fatalf("unrelated carrier decisions: %v", actions)
	}
}

func writeStatusCarrierClaims(t *testing.T, manifest string, claim durablecarrier.ManagedCarrierClaim) {
	t.Helper()
	registry, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{claim})
	if err != nil {
		t.Fatal(err)
	}
	content, err := carrierclaimstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	path := resolveTestPaths(t, manifest).CarrierClaimRegistryPath
	writeTestFile(t, filepath.Dir(path), filepath.Base(path), string(content))
}

func TestStatusPlansOnlyCurrentlyDeclaredCodexExtensions(t *testing.T) {
	root := t.TempDir()
	for name, path := range map[string]string{
		"HOME": root, "CODEX_HOME": filepath.Join(root, "unavailable-codex-home"),
		"XDG_DATA_HOME": filepath.Join(root, "data"), "XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME": filepath.Join(root, "state"), "XDG_CACHE_HOME": filepath.Join(root, "cache"),
	} {
		t.Setenv(name, path)
	}
	project := filepath.Join(root, "project")
	manifest := filepath.Join(project, "daem.toml")
	const base = "version = 1\ntargets = [\"codex\"]\n"
	const declaration = `
[[extension]]
id = "documents"
carrier = "codex-plugin"
scope = "global"
source = { marketplace = %q }
`
	writeTestFile(t, project, "daem.toml", base+fmt.Sprintf(declaration, "documents@official"))
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, project, "daem.toml", base)
	result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil || len(result.Reconciliation.Relations()) != 0 || len(result.Reconciliation.CarrierAdoptions()) != 0 {
		t.Fatalf("old lock manufactured work after the declaration was removed: %v, %v", result.Reconciliation.Relations(), err)
	}

	writeTestFile(t, project, "daem.toml", base+fmt.Sprintf(declaration, "documents@other"))
	result, err = Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	action, blocked := result.Reconciliation.FirstBlockedRelation()
	if !blocked || action.Reason() != reconcile.ReasonCarrierLockStale ||
		action.InvokesHostRoute() || result.CheckClean() || len(result.Reconciliation.CarrierAdoptions()) != 0 {
		t.Fatalf("stale lock did not block only the declared relation: %v", result.Reconciliation.Relations())
	}

	if err := os.Remove(result.LockfilePath); err != nil {
		t.Fatal(err)
	}
	result, err = Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	action, blocked = result.Reconciliation.FirstBlockedRelation()
	if !blocked || action.Reason() != reconcile.ReasonCarrierLockMissing || action.InvokesHostRoute() {
		t.Fatalf("unlocked declaration was not reported: %v", result.Reconciliation.Relations())
	}
}
