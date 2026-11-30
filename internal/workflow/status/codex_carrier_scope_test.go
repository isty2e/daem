package status

import (
	"os"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/target"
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

	result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	assertStatusMCPPlanSubject(t, result.Reconciliation.Aggregates(), "only-claude")
	if actions := result.Reconciliation.Relations(); len(actions) != 0 {
		t.Fatalf("unrelated carrier decisions: %v", actions)
	}
}

func TestStatusKeepsIndependentRowsWhenCodexInventoryIsUnreadable(t *testing.T) {
	root := t.TempDir()
	for name, path := range map[string]string{
		"HOME": root, "CODEX_HOME": "",
		"XDG_DATA_HOME": filepath.Join(root, "data"), "XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME": filepath.Join(root, "state"), "XDG_CACHE_HOME": filepath.Join(root, "cache"),
		"CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
	} {
		t.Setenv(name, path)
	}
	writeTestFile(t, root, ".codex/config.toml", "[plugins.\n")

	project := filepath.Join(root, "project")
	manifest := filepath.Join(project, "daem.toml")
	writeTestFile(t, project, "daem.toml", `version = 1
targets = ["claude-code", "codex"]

[[extension]]
id = "documents"
carrier = "codex-plugin"
targets = ["codex"]
scope = "global"
source = { marketplace = "documents@official" }

[[mcp_server]]
name = "only-claude"
targets = ["claude-code"]
transport = "stdio"
command = "local-fixture"

[[mcp_server]]
name = "codex-global"
targets = ["codex"]
scope = "global"
transport = "stdio"
command = "local-fixture"
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	assertStatusMCPPlanSubject(t, result.Reconciliation.Aggregates(), "only-claude")
	blockedDocument := false
	for _, action := range result.Reconciliation.Aggregates() {
		if action.DocumentAddress().Target() == target.TargetCodex {
			blockedDocument = action.IsBlocked() || len(action.BlockedSubjects()) != 0
			if action.MutatesHost() {
				t.Fatalf("unreadable Codex config produced a mutating plan: %s, %v, plan %v", action.Kind(), action.DocumentAddress(), action.Subjects())
			}
		}
	}
	if !blockedDocument {
		t.Fatal("a Codex MCP write was admitted despite unreadable shared config")
	}
	action, blocked := result.Reconciliation.FirstBlockedRelation()
	if !blocked || action.CorrelationState() != relationobserve.StateUnavailableEvidence {
		t.Fatalf("unreadable Codex config did not leave an unavailable selected relation: %v", result.Reconciliation.Relations())
	}

	selected, err := Run(t.Context(), CommandInput{ManifestPath: manifest, TargetValues: []string{"codex"}})
	if err != nil {
		t.Fatal(err)
	}
	if selected.CheckClean() {
		t.Fatal("Codex status --check reported clean despite unreadable config")
	}
}
