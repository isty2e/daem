package status

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/reconcile"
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

func TestStatusKeepsIndependentRowsWhenCodexInventoryIsUnreadable(t *testing.T) {
	const (
		malformed = iota
		directory
		openDenied
	)
	for _, tc := range []struct {
		name         string
		failure      int
		retainedKeys bool
	}{
		{name: "malformed TOML"},
		{name: "directory", failure: directory},
		{name: "retained Native keys and a directory", failure: directory, retainedKeys: true},
		{name: "permission denied", failure: openDenied},
		{name: "retained Native keys and permission denied", failure: openDenied, retainedKeys: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, path := range map[string]string{
				"HOME": root, "CODEX_HOME": "",
				"XDG_DATA_HOME": filepath.Join(root, "data"), "XDG_CONFIG_HOME": filepath.Join(root, "config"),
				"XDG_STATE_HOME": filepath.Join(root, "state"), "XDG_CACHE_HOME": filepath.Join(root, "cache"),
				"CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
			} {
				t.Setenv(name, path)
			}
			config := filepath.Join(root, ".codex", "config.toml")
			switch tc.failure {
			case directory:
				if err := os.MkdirAll(config, 0o700); err != nil {
					t.Fatal(err)
				}
			case openDenied:
				writeTestFile(t, root, ".codex/config.toml", "model='local'\n")
				if err := os.Chmod(config, 0); err != nil {
					t.Fatal(err)
				}
				file, err := os.Open(config)
				if err == nil {
					_ = file.Close()
					t.Skip("platform or executing identity does not enforce the mode restriction")
				}
				if !errors.Is(err, os.ErrPermission) {
					t.Fatal(err)
				}
			default:
				writeTestFile(t, root, ".codex/config.toml", "[plugins.\n")
			}

			project := filepath.Join(root, "project")
			manifest := filepath.Join(project, "daem.toml")
			declaration := `version = 1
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
`
			if tc.retainedKeys {
				source := filepath.Join(project, "preferences.toml")
				writeTestFile(t, project, "preferences.toml", "model='local'\n")
				declaration += fmt.Sprintf(`
[[agent_config]]
id = "preferences"
targets = ["codex"]
scope = "global"
path = "config.toml"
source = %q
ownership = "keys"
`, source)
			}
			writeTestFile(t, project, "daem.toml", declaration)
			if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
				t.Fatal(err)
			}
			result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
			if err != nil {
				t.Fatal(err)
			}

			assertStatusMCPPlanSubject(t, result.Reconciliation.Aggregates(), "only-claude")
			blockedDocuments := 0
			for _, action := range result.Reconciliation.Aggregates() {
				if action.DocumentAddress().Target() != target.TargetCodex {
					continue
				}
				if action.IsBlocked() || len(action.BlockedSubjects()) != 0 {
					blockedDocuments++
				}
				if action.MutatesHost() || action.MutatesState() {
					t.Fatalf("unreadable Codex config produced an effect: %s %v", action.Kind(), action.Subjects())
				}
			}
			if blockedDocuments == 0 {
				t.Fatal("selected Codex document work did not report a blocker")
			}
			if tc.failure != malformed {
				found := false
				for _, row := range result.MCPProjections {
					if row.Target() == target.TargetCodex {
						found = row.Current().Projection.Reason == mcpobserve.ReasonConfigUnavailable
					}
				}
				if !found {
					t.Fatal("Codex MCP projection did not report the failed document read")
				}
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
		})
	}
}

func TestStatusRetainsLocatedCodexClaimAwayFromItsHome(t *testing.T) {
	root := t.TempDir()
	for name, path := range map[string]string{
		"HOME": root, "XDG_DATA_HOME": filepath.Join(root, "data"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"), "XDG_STATE_HOME": filepath.Join(root, "state"),
		"XDG_CACHE_HOME": filepath.Join(root, "cache"),
	} {
		t.Setenv(name, path)
	}
	original, other := filepath.Join(root, "original"), filepath.Join(root, "other")
	for _, dir := range []string{original, other} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	project := filepath.Join(root, "project")
	manifest := filepath.Join(project, "daem.toml")
	writeTestFile(t, project, "daem.toml", `version = 1
targets = ["codex"]

[[extension]]
id = "documents"
carrier = "codex-plugin"
scope = "global"
source = { marketplace = "documents@official" }
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	locked, _ := statusCodexPluginExtensionLockfile(t, "documents", "documents@official")
	pending := relationPendingForLockedRecord(t, project, locked.Locked.Subjects()[0])
	home, err := pathauthority.NewReference(mustObservedPathAuthority(t, original), original)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := relationClaimForPending(t, pending).WithCodexHome(home)
	if err != nil {
		t.Fatal(err)
	}
	writeStatusCarrierClaims(t, manifest, claim)

	t.Setenv("CODEX_HOME", other)
	result, err := Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	actions := result.Reconciliation.Relations()
	if len(actions) != 1 || actions[0].Kind() != reconcile.ActionRetain ||
		actions[0].CorrelationState() != relationobserve.StateMissing ||
		actions[0].InvokesHostRoute() || result.Reconciliation.HasErrors() {
		t.Fatalf("an empty selected home created work for the retained claim: %v", actions)
	}

	writeTestFile(t, original, "config.toml", "[plugins.\"documents@official\"]\nenabled = true\n")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(original, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", alias)
	result, err = Run(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	actions = result.Reconciliation.Relations()
	if len(actions) != 1 || actions[0].Kind() != reconcile.ActionNoOp || actions[0].InvokesHostRoute() ||
		actions[0].CorrelationState() != relationobserve.StateExactCorrelation {
		t.Fatalf("same-place alias was treated as a different home: %v", actions)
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
