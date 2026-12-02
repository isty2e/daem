package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/pelletier/go-toml/v2"
)

func TestNativeKeyReplacementCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	workspace := filepath.Join(root, `a\workspace`)
	manifest := filepath.Join(workspace, "daem.toml")
	destination := filepath.Join(workspace, ".codex", "config.toml")
	testkit.WriteFile(t, workspace, "daem.toml", `version = 1
targets = ["codex"]

[[agent_config]]
id = "preferences"
path = "config.toml"
source = "./preferences.toml"
ownership = "keys"
`)
	const desired = `a\model`
	testkit.WriteFile(t, workspace, "preferences.toml", "model = '"+desired+"'\n[ tui ]\nnotifications = false\n")
	testkit.WriteFile(t, workspace, ".codex/config.toml", "# keep me\nmodel = \"local\"\nunmanaged = 1\n")
	if code, stdout, stderr := testkit.RunCapturedCLI("lock", "--manifest", manifest); code != 0 {
		t.Fatalf("lock failed: %d %s %s", code, stdout, stderr)
	}
	read := func() []byte {
		t.Helper()
		content, err := os.ReadFile(destination)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	name := "preferences"
	preview := func() string {
		t.Helper()
		code, stdout, stderr := testkit.RunCapturedCLI("replace", "agent-config", name, "--manifest", manifest, "--key", "/model", "--dry-run", "--json")
		if code != 0 {
			t.Fatalf("replacement preview failed: %d %s %s", code, stdout, stderr)
		}
		var result struct {
			SchemaVersion int    `json:"schema_version"`
			Declaration   string `json:"declaration"`
			Keys          []struct {
				File, Desired string
				KeyPath       []string `json:"key_path"`
			} `json:"keys"`
			Command     string `json:"command"`
			Fingerprint string `json:"fingerprint"`
		}
		if err := json.Unmarshal([]byte(stdout), &result); err != nil || result.SchemaVersion != 2 || result.Command != "replace agent-config" || result.Declaration != name || !strings.HasPrefix(result.Fingerprint, "v1:") {
			t.Fatalf("invalid replacement preview: %s %v", stdout, err)
		}
		if len(result.Keys) != 1 || result.Keys[0].File != destination || !slices.Equal(result.Keys[0].KeyPath, []string{"model"}) {
			t.Fatalf("wrong selected host key: %s", stdout)
		}
		var snippet struct{ Model string }
		if err := toml.Unmarshal([]byte("model = "+result.Keys[0].Desired), &snippet); err != nil || snippet.Model != desired {
			t.Fatalf("invalid host value %q: %v", result.Keys[0].Desired, err)
		}
		name = result.Declaration
		return result.Fingerprint
	}
	code, unowned, detail := testkit.RunCapturedCLI("status", "--manifest", manifest, "--diff")
	if code != 0 || strings.Contains(unowned, `"local"`) || !strings.Contains(unowned, "not recorded") {
		t.Fatalf("unowned status: %d %s %s", code, unowned, detail)
	}
	before := string(read())
	fingerprint := preview()
	if string(read()) != before {
		t.Fatal("preview modified the host document")
	}
	if code, _, _ := testkit.RunCapturedCLI("replace", "agent-config", "preferences", "--manifest", manifest, "--key", "/model", "--yes"); code == 0 || string(read()) != before {
		t.Fatal("bare yes authorized an unreviewed replacement")
	}
	// Fresh unrelated edits must survive and must not invalidate selected consent.
	testkit.WriteFile(t, workspace, ".codex/config.toml", "# fresh comment\nmodel = \"local\"\nunmanaged = 2\n")
	if fresh := preview(); fresh != fingerprint {
		t.Fatal("unrelated content changed replacement consent")
	}
	if code, stdout, stderr := testkit.RunCapturedCLI("replace", "agent-config", name, "--manifest", manifest, "--key", "/model", "--yes", "--expect-plan", fingerprint, "--json"); code != 0 {
		t.Fatalf("explicit takeover failed: %d %s %s", code, stdout, stderr)
	}
	var values struct {
		Model     string
		Unmanaged int
		TUI       map[string]any `toml:"tui"`
	}
	if err := toml.Unmarshal(read(), &values); err != nil || values.Model != desired || values.Unmanaged != 2 || len(values.TUI) != 0 || !strings.Contains(string(read()), "# fresh comment") {
		t.Fatalf("replacement exceeded scope or lost fresh unrelated content: %s %v", read(), err)
	}
	testkit.WriteFile(t, workspace, ".codex/config.toml", "# fresh comment\nmodel = \"later-local\"\nunmanaged = 2\n")
	if code, _, _ := testkit.RunCapturedCLI("replace", "agent-config", name, "--manifest", manifest, "--whole-document", "--dry-run"); code == 0 {
		t.Fatal("whole-document mode accepted a declaration that owns only keys")
	}

	if code, _, _ := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes"); code == 0 {
		t.Fatal("ordinary apply overwrote managed drift")
	}
	code, report, detail := testkit.RunCapturedCLI("status", "--manifest", manifest, "--check", "--diff")
	if code != 1 || !strings.Contains(report, "later-local") || !strings.Contains(report, "matches desired only") || !strings.Contains(report, "desired:") || !strings.Contains(report, "qualified file: ") {
		t.Fatalf("status drift comparison: %d %s %s", code, report, detail)
	}
	if code, out, _ := testkit.RunCapturedCLI("status", "--manifest", manifest, "--json", "--diff"); code == 0 || strings.Contains(out, "later-local") {
		t.Fatalf("unexpected JSON diff: %s", out)
	}

	fingerprint = preview()
	testkit.WriteFile(t, workspace, ".codex/config.toml", "model = \"third\"\nunmanaged = 2\n")
	if code, _, _ := testkit.RunCapturedCLI("replace", "agent-config", "preferences", "--manifest", manifest, "--key", "/model", "--yes", "--expect-plan", fingerprint); code == 0 {
		t.Fatal("changed selected value accepted stale consent")
	}
	fingerprint = preview()
	if code, stdout, stderr := testkit.RunCapturedCLI("replace", "agent-config", "preferences", "--manifest", manifest, "--key", "/model", "--yes", "--expect-plan", fingerprint); code != 0 {
		t.Fatalf("managed drift replacement failed: %d %s %s", code, stdout, stderr)
	}
	if err := toml.Unmarshal(read(), &values); err != nil || values.Model != desired {
		t.Fatal("managed replacement did not restore declared value", err)
	}
}
