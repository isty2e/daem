package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestSelectedHookRecoveryUsesRecordedProfileAndPreservesPeers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	profile := os.Getenv("CLAUDE_CONFIG_DIR")
	fixture := nativefixture.RecoveryFixture{Manifest: filepath.Join(workspace, "daem.toml"), Destination: filepath.Join(profile, "settings.json")}
	run := func(args ...string) string {
		t.Helper()
		_, out, _ := nativefixture.RunRecoveryCommand(t, fixture, "none", args...)
		return out
	}
	declare := func(command string) {
		t.Helper()
		testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(`version=1
targets=["claude-code"]
[[hook]]
name="selected"
scope="global"
event="Stop"
command=%q
`, command))
		run("lock")
	}
	declare("echo installed")
	run("apply", "--yes")
	declare("echo locked")
	args := []string{"replace", "hook", "selected"}
	var preview struct {
		Fingerprint string
		Outputs     []struct{ Action string }
	}
	raw := run(append(args, "--dry-run", "--json")...)
	if err := json.Unmarshal([]byte(raw), &preview); err != nil || len(preview.Outputs) != 1 || preview.Outputs[0].Action != "replace" || strings.Contains(raw, "echo locked") {
		t.Fatalf("incorrect preview: %s (%v)", raw, err)
	}
	code, out, detail := nativefixture.InvokeRecoveryCommand(t, fixture, "selected-host", append(args, "--yes", "--expect-plan", preview.Fingerprint)...)
	if code != nativefixture.RecoveryExit {
		t.Fatalf("did not interrupt after selected host publication: %d %s %s", code, out, detail)
	}
	// A replacement has no authority over a peer added after the interruption.
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(fixture.Destination)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(read()), &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(), "echo locked") {
		t.Fatal("selected hook was not published")
	}
	doc["hooks"].(map[string]any)["SessionStart"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "peer-later"}}}}
	updated, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, profile, "settings.json", string(updated))
	other := filepath.Join(root, "different-profile")
	testkit.WriteFile(t, other, "settings.json", "{}\n")
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	var stdout, stderr bytes.Buffer
	if code := testkit.RunVerboseCLI([]string{"recover", "--manifest", fixture.Manifest, "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("recover: %d %s %s", code, stdout.String(), stderr.String())
	}
	result := read()
	if strings.Contains(result, "echo locked") || !strings.Contains(result, "echo installed") || !strings.Contains(result, "peer-later") {
		t.Fatalf("recovery did not preserve the fresh peer: %s", result)
	}
	testkit.AssertFileContent(t, filepath.Join(other, "settings.json"), "{}\n")
	testkit.AssertNoRecoveryArtifacts(t, workspace)
}
