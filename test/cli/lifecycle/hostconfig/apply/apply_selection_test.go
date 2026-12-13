package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestNamedApplyUpdatesPiInstructionsWithoutRepairingPreference(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	piHome := filepath.Join(root, "pi")
	workspace := filepath.Join(root, "workspace")
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", piHome)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))

	manifest := filepath.Join(workspace, "daem.toml")
	instructions := filepath.Join(workspace, "AGENTS.md")
	settings := filepath.Join(piHome, "settings.json")
	testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(`version = 1
targets = ["pi"]

[instructions.project]
source = "guide.md"

[[agent_config]]
id = "ui"
scope = "global"
path = "settings.json"
source = %q
ownership = "keys"
`, filepath.Join(workspace, "ui.json")))
	testkit.WriteFile(t, workspace, "guide.md", "# Before\n")
	testkit.WriteFile(t, workspace, "ui.json", `{"quietStartup":false}`)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	drifted := "{\"quietStartup\":true}\n"
	testkit.WriteFile(t, piHome, "settings.json", drifted)
	testkit.WriteFile(t, workspace, "guide.md", "# After\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--target", "pi", "--yes", "--manifest", manifest)
	if code != 1 {
		t.Fatalf("whole-target apply exit = %d, want blocked:\n%s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, instructions, "# Before\n")

	nativefixture.RunLifecycleCommand(t, "apply", "--only", "instruction/project", "--target", "pi", "--yes", "--manifest", manifest)
	testkit.AssertFileContent(t, instructions, "# After\n")
	testkit.AssertFileContent(t, settings, drifted)

	requireApplySelectionDrift(t, manifest, "quietStartup")
}

func TestNamedApplySelectsIndependentKeyInSharedDocument(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a='declared'\nb='before'\n", "foreign='keep'\n")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	before := "foreign='keep'\na='host'\nb='before'\n# keep this comment\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), before)
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "a='declared'\nb='after'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	scope := []string{"--only", "agent-config/preferences", "--key", "/b", "--manifest", manifest}
	code, stdout, stderr := testkit.RunCapturedCLI(append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	if code != 0 {
		t.Fatalf("selected preview failed: %d\n%s%s", code, stdout, stderr)
	}
	plan := clijson.DecodePlan(t, []byte(stdout))
	if plan.HasErrors || plan.Selection != "named" || plan.Fingerprint == "" || len(plan.Actions) != 1 || plan.Actions[0].Kind != "update" || !slices.Equal(plan.Actions[0].KeyPath, []string{"b"}) {
		t.Fatalf("preview did not isolate the selected key:\n%s", stdout)
	}
	testkit.AssertFileContent(t, fixture.Destination, before)

	approved := append([]string{"apply", "--yes", "--json", "--expect-plan", plan.Fingerprint}, scope...)
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "a='declared'\nb='different'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	code, stdout, stderr = testkit.RunCapturedCLI(approved...)
	if code != 1 {
		t.Fatalf("approval accepted a changed selected effect: %d\n%s%s", code, stdout, stderr)
	}
	result := clijson.DecodeApplyResult(t, []byte(stdout))
	if len(result.Errors) != 1 || result.Errors[0].Code != "stale_plan" {
		t.Fatalf("changed approval did not report a stale plan:\n%s", stdout)
	}
	testkit.AssertFileContent(t, fixture.Destination, before)

	fresh := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	plan = clijson.DecodePlan(t, []byte(fresh))
	// The host may publish an unrelated edit by replacing the file atomically.
	pendingSave := filepath.Join(filepath.Dir(fixture.Destination), "host-save.toml")
	testkit.WriteFile(t, filepath.Dir(pendingSave), filepath.Base(pendingSave),
		"foreign='keep'\na='later-host'\nb='before'\n# keep this comment\n")
	if err := os.Rename(pendingSave, fixture.Destination); err != nil {
		t.Fatal(err)
	}
	applied := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--yes", "--json", "--expect-plan", plan.Fingerprint}, scope...)...)
	result = clijson.DecodeApplyResult(t, []byte(applied))
	if result.Selection != "named" || result.ActionCount != 1 || result.HasErrors {
		t.Fatalf("named apply result did not describe the chosen work:\n%s", applied)
	}
	after := testkit.ReadFile(t, fixture.Destination)
	nativefixture.RequireSharedValues(t, configdocument.TOML, after, "foreign='keep'\na='later-host'\nb='different'\n", true)
	if !bytes.Contains(after, []byte("# keep this comment")) {
		t.Fatalf("selected edit lost the unowned comment: %s", after)
	}

	requireApplySelectionDrift(t, manifest, "a")
}

func TestNamedApplyRefusesKeyOverlappingUnselectedManagedAncestor(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "tree='declared'\n", "")
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", fixture.Manifest)
	workspace := filepath.Dir(fixture.Manifest)
	testkit.WriteFile(t, workspace, "preferences.toml", "[tree]\nchild='next'\n")
	host := "[tree]\nsibling='host'\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), host)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)

	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--yes", "--manifest", fixture.Manifest,
		"--only", "agent-config/preferences", "--key", "/tree/child")
	if code != 1 {
		t.Fatalf("child selection crossed an unselected managed ancestor: %d\n%s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, fixture.Destination, host)
}

func requireApplySelectionDrift(t *testing.T, manifest, key string) {
	t.Helper()
	code, stdout, stderr := testkit.RunCapturedCLI("status", "--check", "--json", "--manifest", manifest)
	if code != 1 {
		t.Fatalf("whole status = %d, want remaining drift:\n%s%s", code, stdout, stderr)
	}
	status := clijson.DecodePlan(t, []byte(stdout))
	for _, row := range status.Actions {
		if slices.Equal(row.KeyPath, []string{key}) && row.Reason == "drifted_output" {
			return
		}
	}
	t.Fatalf("unselected key %q was no longer tracked as drift:\n%s", key, stdout)
}
