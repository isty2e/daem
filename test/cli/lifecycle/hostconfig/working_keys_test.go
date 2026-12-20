package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestWorkingKeysApproval(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	live := filepath.Join(root, ".codex", "config.toml")
	named := []string{"--only", "agent-config/preferences", "--key", "/model"}
	preview := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--manifest", manifest, "--dry-run", "--json"}, named...)...)
	approval := clijson.DecodePlan(t, []byte(preview)).Fingerprint
	if approval == "" {
		t.Fatal("no approval for selected setting")
	}

	testkit.WriteFile(t, root, "preferences.toml", "timeout=10\nmodel = \"independent\"\n")
	nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--manifest", manifest, "--yes", "--expect-plan", approval}, named...)...)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--check")
	content := testkit.ReadFile(t, live)
	nativefixture.RequireSharedValues(t, configdocument.TOML, content, "model='independent'", true)
	nativefixture.RequireSharedValues(t, configdocument.TOML, content, "timeout=10", false)

	// Once locked, a changed sibling matters for full apply, not for --key.
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	testkit.WriteFile(t, root, "preferences.toml", "model='independent'\ntimeout=20\n")
	report := nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--json")
	reasons := make(map[string]string)
	for _, row := range clijson.DecodePlan(t, []byte(report)).Actions {
		if len(row.KeyPath) == 1 {
			reasons[row.KeyPath[0]] = row.Reason
		}
	}
	if reasons["timeout"] != "stale_lock" || reasons["model"] != "aggregate_lock_blocked" {
		t.Fatalf("wrong source diagnostics: %s", report)
	}
	nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--manifest", manifest, "--dry-run"}, named...)...)
	if code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code != 1 {
		t.Fatalf("changed locked value: %d %s%s", code, stdout, stderr)
	}
	testkit.WriteFile(t, root, "preferences.toml", "timeout=10\n")
	if code, stdout, stderr := testkit.RunCapturedCLI(append([]string{"apply", "--manifest", manifest, "--yes"}, named...)...); code != 1 {
		t.Fatalf("missing selected key: %d %s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, live, string(content))
}

func TestWorkingKeysEmptySelection(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	testkit.WriteFile(t, root, "preferences.toml", "# empty\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	testkit.WriteFile(t, root, "preferences.toml", "timeout=10\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	testkit.AssertPathMissing(t, filepath.Join(root, ".codex", "config.toml"))
	if err := os.Remove(filepath.Join(root, "preferences.toml")); err != nil {
		t.Fatal(err)
	}
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--check")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--dry-run")
}

func TestWorkingKeysRemoval(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	live := filepath.Join(root, ".codex", "config.toml")
	testkit.WriteFile(t, root, "preferences.toml", "ui.model='was managed'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	before := testkit.ReadFile(t, live)

	testkit.WriteFile(t, root, "preferences.toml", "# dropped\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	preview := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--dry-run", "--only", "agent-config/preferences", "--json")
	approval := clijson.DecodePlan(t, []byte(preview)).Fingerprint
	if approval == "" {
		t.Fatal("no approval for removal")
	}

	for _, changed := range []string{"ui.model='returned'", "ui='parent'", "ui.model.name='descendant'", "ui = ["} {
		testkit.WriteFile(t, root, "preferences.toml", changed+"\n")
		if code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes", "--only", "agent-config/preferences", "--expect-plan", approval); code != 1 {
			t.Fatalf("removal after %q: %d %s%s", changed, code, stdout, stderr)
		}
		if code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes", "--ignore"); code != 1 {
			t.Fatalf("--ignore after %q: %d %s%s", changed, code, stdout, stderr)
		}
		testkit.AssertFileContent(t, live, string(before))
	}

	testkit.WriteFile(t, root, "preferences.toml", "ui.models='sibling'\n'ui.model'='literal'\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes", "--only", "agent-config/preferences", "--expect-plan", approval)
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--check")
}

func TestWorkingKeysRemovalChecksOtherRecipe(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	live := filepath.Join(root, ".codex", "config.toml")
	before := testkit.ReadFile(t, live)
	if err := os.Symlink(".", filepath.Join(root, ".codex", "alias")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, root, "preferences.toml", "timeout=10\n")
	testkit.WriteFile(t, root, "other.toml", "# empty\n")
	testkit.WriteFile(t, root, "daem.toml", string(testkit.ReadFile(t, manifest))+
		"[[agent_config]]\nid='other'\npath='alias/config.toml'\nsource='other.toml'\nownership='keys'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--dry-run", "--only", "agent-config/preferences")

	testkit.WriteFile(t, root, "other.toml", "model='returned'\n")
	if code, out, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes", "--only", "agent-config/preferences"); code != 1 {
		t.Fatalf("unexpected named removal through another declaration: %d %s%s", code, out, stderr)
	}
	testkit.AssertFileContent(t, live, string(before))

	testkit.WriteFile(t, root, "other.toml", "independent=true\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes", "--only", "agent-config/preferences")
	content := testkit.ReadFile(t, live)
	nativefixture.RequireSharedValues(t, configdocument.TOML, content, "timeout=10", true)
	nativefixture.RequireSharedValues(t, configdocument.TOML, content, "independent=true\nmodel='returned'", false)
}

func TestWorkingKeysUnselectedAndReleasedUseNeedsNoReturnCheck(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	run := func(command string, args ...string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, append([]string{command, "--manifest", manifest}, args...)...)
	}
	run("apply", "--yes")
	live := filepath.Join(root, ".codex", "config.toml")
	before := string(testkit.ReadFile(t, live))
	testkit.WriteFile(t, root, "preferences.toml", "# no longer supplied\n")
	run("lock")
	if err := os.Remove(filepath.Join(root, "preferences.toml")); err != nil {
		t.Fatal(err)
	}

	run("apply", "--yes", "--only", "instruction/project")
	testkit.AssertFileContent(t, live, before)
	if code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code != 1 {
		t.Fatalf("deletion without source: %d %s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, live, before)

	testkit.WriteFile(t, root, "daem.toml", string(testkit.ReadFile(t, manifest))+
		"[[unmanaged]]\nresources=['agent-config/preferences']\nscope='project'\ntargets=['codex']\nkeys=['/model']\n")
	out := run("release", "agent-config", "preferences", "--key", "/model", "--yes", "--json")
	if result := clijson.DecodeApplyResult(t, []byte(out)); result.ActionCount != 1 {
		t.Fatalf("expected release of the retained key: %+v", result)
	}
	testkit.AssertFileContent(t, live, before)
}

func TestWorkingKeysAlreadyAbsent(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	testkit.WriteFile(t, root, "preferences.toml", "# dropped\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	for _, path := range []string{"preferences.toml", ".codex/config.toml"} {
		if err := os.Remove(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--check")
}

func TestWorkingKeysMovedRecipe(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")

	moved := strings.Replace(string(testkit.ReadFile(t, manifest)), "path='config.toml'", "path='copy.toml'", 1)
	testkit.WriteFile(t, root, "daem.toml", moved)
	testkit.WriteFile(t, root, "preferences.toml", "# dropped before moving\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	testkit.WriteFile(t, root, "preferences.toml", "model='returned'\n")
	if code, out, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code != 1 {
		t.Fatalf("the same key returned after moving: %d %s%s", code, out, stderr)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, ".codex", "copy.toml"))

	// A different key in the new file does not overlap the old file.
	testkit.WriteFile(t, root, "preferences.toml", "model.name='successor'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	live := testkit.ReadFile(t, filepath.Join(root, ".codex", "copy.toml"))
	nativefixture.RequireSharedValues(t, configdocument.TOML, live, "model.name='successor'", true)
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--check")
}

func TestWorkingKeysRecheckOutsideTarget(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	live := filepath.Join(root, ".codex", "config.toml")
	before := testkit.ReadFile(t, live)
	if err := os.Symlink(".codex", filepath.Join(root, ".claude")); err != nil {
		t.Fatal(err)
	}

	config := strings.Replace(string(testkit.ReadFile(t, manifest)), "targets=['codex']", "targets=['codex','claude-code']", 1)
	config = strings.Replace(config, "id='preferences'", "id='preferences'\ntargets=['codex']", 1)
	testkit.WriteFile(t, root, "daem.toml", config+
		"[[agent_config]]\nid='other'\ntargets=['claude-code']\npath='config.toml'\nsource='other.toml'\n")
	testkit.WriteFile(t, root, "preferences.toml", "# dropped\n")
	testkit.WriteFile(t, root, "other.toml", "# empty\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	prepared, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{
		ManifestPath: manifest, TargetValues: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()

	// Only Codex was selected, but Claude Code can supply the same physical key.
	testkit.WriteFile(t, root, "other.toml", "model='returned'\n")
	result, err := applyworkflow.ExecuteWithOptions(t.Context(), prepared, applyworkflow.ExecuteOptions{PlanWasDisclosed: true})
	if err == nil || result.ExecutionAttempted {
		t.Fatalf("prepared deletion ignored a returning key in another target: %v", err)
	}
	testkit.AssertFileContent(t, live, string(before))

	testkit.WriteFile(t, root, "other.toml", "other='new'\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--target", "codex", "--manifest", manifest, "--yes")
}
