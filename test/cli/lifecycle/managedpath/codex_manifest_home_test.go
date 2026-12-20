package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestManifestCodexHomePreservesOrdinaryPlacementIdentity(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	workspace := filepath.Join(root, "workspace")
	first := filepath.Join(home, ".codex")
	other := filepath.Join(root, "other")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", first)
	testkit.SetDefaultRootEnv(t, root)
	for _, dir := range []string{home, first, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const resources = `targets = ["codex", "claude-code"]

[instructions.codex-global]
source = %q
scope = "global"
targets = ["codex"]

[instructions.codex-project]
source = "project.md"
targets = ["codex"]
scope = "project"

[instructions.claude-global]
source = %q
scope = "global"
targets = ["claude-code"]

[[mcp_server]]
name = "search"
targets = ["codex"]
scope = "global"
transport = "stdio"
command = "node"
args = ["search.js"]

[[skill]]
name = "shared"
source = { path = %q, mode = "vendor" }
scope = "global"
targets = ["codex"]

[[hook]]
name = "notify"
targets = ["codex"]
scope = "global"
event = "Stop"
command = "echo done"
`
	writeManifest := func(selector string) {
		t.Helper()
		header := "version = 1\n"
		if selector != "" {
			header += fmt.Sprintf("codex_home = %q\n", selector)
		}
		testkit.WriteFile(t, workspace, "daem.toml", header+fmt.Sprintf(
			resources, filepath.Join(workspace, "codex.md"), filepath.Join(workspace, "claude.md"), filepath.Join(workspace, "skill"),
		))
	}
	testkit.WriteFile(t, workspace, "codex.md", "codex global\n")
	testkit.WriteFile(t, workspace, "project.md", "codex project\n")
	testkit.WriteFile(t, workspace, "claude.md", "claude global\n")
	const skill = "---\nname: shared\ndescription: Shared fixture skill\n---\n"
	testkit.WriteFile(t, workspace, "skill/SKILL.md", skill)
	writeManifest("")

	manifest := filepath.Join(workspace, "daem.toml")
	run := func(expected int, args ...string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := testkit.RunVerboseCLI(append(args, "--manifest", manifest), &stdout, &stderr); code != expected {
			t.Fatalf("%v: exit=%d stdout=%s stderr=%s", args, code, &stdout, &stderr)
		}
		return stdout.Bytes()
	}
	run(0, "lock")
	run(0, "apply", "--yes")
	testkit.AssertFileContent(t, filepath.Join(first, "AGENTS.md"), "codex global\n")
	testkit.AssertFileContent(t, filepath.Join(workspace, "AGENTS.md"), "codex project\n")
	testkit.AssertFileContent(t, filepath.Join(home, ".claude", "CLAUDE.md"), "claude global\n")
	testkit.AssertFileContent(t, filepath.Join(home, ".agents", "skills", "shared", "SKILL.md"), skill)
	testkit.AssertPathMissing(t, filepath.Join(first, "skills", "shared"))
	expected := make(map[string][]byte)
	for _, name := range []string{"AGENTS.md", "config.toml", "hooks.json"} {
		expected[name] = testkit.ReadFile(t, filepath.Join(first, name))
	}
	lockfile := filepath.Join(workspace, "daem.lock.toml")
	lockBytes := testkit.ReadFile(t, lockfile)

	// Model the previous writer: at the historical default, the physical
	// claims and installed facts exist but the State has no home yet.
	statePath := filepath.Join(workspace, ".daem", "state.json")
	installed, err := statefile.Load(t.Context(), statePath)
	if err != nil || installed.OrdinaryCodexHome().IsZero() {
		t.Fatalf("first apply did not record the home: %v", err)
	}
	legacy, err := durable.NewSnapshot(durable.SnapshotInput{
		ManagedPaths: installed.ManagedPaths(), ManagedAggregates: installed.ManagedAggregates(),
	})
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteStatefile(t, statePath, legacy)
	stateBytes := testkit.ReadFile(t, statePath)
	t.Setenv("CODEX_HOME", "")
	run(0, "apply", "--yes")
	if !bytes.Equal(stateBytes, testkit.ReadFile(t, statePath)) {
		t.Fatal("same-home apply rewrote legacy State without any effects")
	}

	t.Setenv("CODEX_HOME", other)
	relative, err := filepath.Rel(workspace, first)
	if err != nil {
		t.Fatal(err)
	}
	writeManifest(filepath.ToSlash(relative))
	run(0, "status", "--check", "--json")
	writeManifest("~/.codex")
	run(0, "apply", "--yes")
	if !bytes.Equal(stateBytes, testkit.ReadFile(t, statePath)) {
		t.Fatal("an unchanged alias selection rewrote legacy State")
	}
	if !bytes.Equal(lockBytes, testkit.ReadFile(t, lockfile)) {
		t.Fatal("changing selector source rewrote the lockfile")
	}
	for name, want := range expected {
		if !bytes.Equal(want, testkit.ReadFile(t, filepath.Join(first, name))) {
			t.Errorf("same-home selection changed %s", name)
		}
		testkit.AssertPathMissing(t, filepath.Join(other, name))
	}

	writeManifest("")
	report := clijson.DecodePlan(t, run(1, "status", "--check", "--json"))
	if report.CheckClean == nil || *report.CheckClean {
		t.Fatal("status --check accepted a different physical Codex home")
	}
	found := 0
	for _, action := range report.Actions {
		if action.Kind != "error" || action.Reason != "ownership_conflict" {
			continue
		}
		if !strings.Contains(action.Detail, first) || !strings.Contains(action.Detail, other) ||
			strings.Contains(action.Detail, filepath.Join(workspace, "AGENTS.md")) {
			t.Errorf("status did not identify the two homes for %s: %s", action.Destination, action.Detail)
		}
		found++
	}
	if found != len(expected) {
		t.Errorf("status marked %d outputs in conflict, want %d", found, len(expected))
	}
	run(1, "apply", "--yes", "--json")
	for name, want := range expected {
		if !bytes.Equal(want, testkit.ReadFile(t, filepath.Join(first, name))) {
			t.Errorf("retargeting changed %s at the recorded home", name)
		}
		testkit.AssertPathMissing(t, filepath.Join(other, name))
	}
}

// Both outputs intentionally start with identical text. State ownership and a
// matching installed hash do not make Pi's file a Codex file.
func TestManifestCodexHomeCannotBorrowAnotherHostClaim(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	codex := filepath.Join(root, "managed-codex")
	pi := filepath.Join(home, ".pi", "agent")
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	testkit.SetDefaultRootEnv(t, root)

	const baseline = "same initial instructions\n"
	testkit.WriteFile(t, workspace, "codex.md", baseline)
	testkit.WriteFile(t, workspace, "pi.md", baseline)
	resources := fmt.Sprintf(`targets = ["codex", "pi"]
[instructions.codex]
scope = "global"
targets = ["codex"]
source = %q
[instructions.pi]
scope = "global"
targets = ["pi"]
source = %q
`, filepath.Join(workspace, "codex.md"), filepath.Join(workspace, "pi.md"))
	writeManifest := func(selector string) {
		t.Helper()
		header := "version = 1\n"
		if selector != "" {
			header += fmt.Sprintf("codex_home = %q\n", selector)
		}
		testkit.WriteFile(t, workspace, "daem.toml", header+resources)
	}
	run := func(want int, args ...string) {
		t.Helper()
		code, out, stderr := testkit.RunCapturedCLI(append(args, "--manifest", manifest)...)
		if code != want {
			t.Fatalf("%v: exit=%d want=%d stdout=%s stderr=%s", args, code, want, out, stderr)
		}
	}

	writeManifest(codex)
	run(0, "lock")
	run(0, "apply", "--yes")
	testkit.AssertFileContent(t, filepath.Join(codex, "AGENTS.md"), baseline)
	testkit.AssertFileContent(t, filepath.Join(pi, "AGENTS.md"), baseline)
	testkit.WriteFile(t, workspace, "codex.md", "Codex-only update\n")
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(root, "another-pi-home"))
	writeManifest(pi)
	run(0, "lock")
	run(1, "apply", "--target", "codex", "--dry-run", "--json")
	run(1, "apply", "--target", "codex", "--yes")
	testkit.AssertFileContent(t, filepath.Join(codex, "AGENTS.md"), baseline)
	testkit.AssertFileContent(t, filepath.Join(pi, "AGENTS.md"), baseline)

	writeManifest(codex)
	run(0, "apply", "--target", "codex", "--yes")
	testkit.AssertFileContent(t, filepath.Join(codex, "AGENTS.md"), "Codex-only update\n")
	testkit.AssertFileContent(t, filepath.Join(pi, "AGENTS.md"), baseline)

	testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf("version=1\ntargets=['codex']\ncodex_home=%q\n", codex))
	run(0, "lock")
	run(0, "apply", "--target", "codex", "--yes")
	testkit.AssertPathMissing(t, filepath.Join(codex, "AGENTS.md"))

	newHome := filepath.Join(root, "next-codex")
	writeManifest(newHome)
	run(0, "lock")
	run(0, "apply", "--target", "codex", "--yes")
	testkit.AssertFileContent(t, filepath.Join(newHome, "AGENTS.md"), "Codex-only update\n")
	testkit.AssertFileContent(t, filepath.Join(pi, "AGENTS.md"), baseline)
}

func TestUnavailableOrdinaryHomeKeepsIndependentResults(t *testing.T) {
	root := t.TempDir()
	testkit.SetDefaultRootEnv(t, root)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "blocked"))
	testkit.WriteFile(t, root, "blocked", "not a directory")
	testkit.WriteFile(t, root, "guide.md", "# Guide\n")
	testkit.WriteFile(t, root, "skill/SKILL.md", "---\nname: shared\ndescription: Shared skill\n---\n")
	testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version=1
targets=["codex","opencode"]
[instructions.global]
targets=["codex"]
source=%q

[[mcp_server]]
name="search"
scope="global"
targets=["codex"]
transport="stdio"
command="node"

[[mcp_server]]
name="other"
scope="project"
targets=["opencode"]
transport="stdio"
command="node"

[[skill]]
name="shared"
source={path=%q, mode="vendor"}
scope="global"
targets=["codex"]
`, filepath.Join(root, "guide.md"), filepath.Join(root, "skill")))
	run := func(want int, args ...string) string {
		t.Helper()
		code, out, stderr := testkit.RunCapturedCLI(append(args, "--manifest", filepath.Join(root, "daem.toml"))...)
		if code != want {
			t.Fatalf("%v: exit=%d: %s %s", args, code, out, stderr)
		}
		return out
	}
	run(0, "lock")
	plan := clijson.DecodePlan(t, []byte(run(1, "status", "--check", "--json")))
	blocked, independent := 0, 0
	for _, action := range plan.Actions {
		switch action.Reason {
		case "ownership_conflict":
			if strings.Contains(action.Detail, "Codex home") {
				blocked++
			}
		case "missing_output":
			independent++
		}
	}
	if blocked != 2 || independent != 2 {
		t.Fatalf("home failure must cover just the two global members: %+v", plan.Actions)
	}
	var inventory struct {
		Blocked []struct{ Path, Reason string }
	}
	if err := json.Unmarshal([]byte(run(0, "list", "outputs", "--json")), &inventory); err != nil {
		t.Fatal(err)
	}
	if len(inventory.Blocked) != 2 {
		t.Fatalf("inventory conflicts: %+v", inventory.Blocked)
	}
	for _, row := range inventory.Blocked {
		if row.Reason != "ownership_conflict" || (row.Path != "~/.codex/AGENTS.md" && row.Path != "~/.codex/config.toml") {
			t.Fatalf("unexpected home conflict: %+v", row)
		}
	}
	run(1, "apply", "--yes", "--ignore", "--json")
	testkit.AssertPathMissing(t, filepath.Join(root, "opencode.json"))
	testkit.AssertFileContent(t, filepath.Join(root, "blocked"), "not a directory")
}

func TestCodexHomeMismatchKeepsIndependentResults(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("CODEX_HOME", "")
	testkit.SetDefaultRootEnv(t, root)

	workspace := filepath.Join(root, "workspace")
	recorded, selected := filepath.Join(root, "original"), filepath.Join(root, "selected")
	for _, path := range []string{recorded, selected} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const body = `version = 1
codex_home = %q
targets = ["codex", "claude-code"]
[instructions.project]
source = "claude-source.md"
targets = ["claude-code"]

[[mcp_server]]
name = "search"
targets = ["codex"]
scope = "global"
transport = "stdio"
command = "node"
[[agent_config]]
id = "preferences"
targets = ["codex"]
scope = "global"
path = "config.toml"
source = %q
`
	testkit.WriteFile(t, workspace, "claude-source.md", "independent project instructions\n")
	source := filepath.Join(workspace, "preferences.toml")
	testkit.WriteFile(t, workspace, "preferences.toml", "model = 'fixture'\n")
	testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(body, recorded, source))
	run := func(want int, args ...string) string {
		t.Helper()
		code, out, stderr := testkit.RunCapturedCLI(append(args, "--manifest", filepath.Join(workspace, "daem.toml"))...)
		if code != want {
			t.Fatalf("%v: exit=%d want=%d stdout=%s stderr=%s", args, code, want, out, stderr)
		}
		return out
	}
	run(0, "lock")
	run(0, "apply", "--yes")
	config := filepath.Join(recorded, "config.toml")
	before := testkit.ReadFile(t, config)

	testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(body, selected, source))
	plan := clijson.DecodePlan(t, []byte(run(1, "status", "--check", "--json")))
	var explained, independent, bindingConflict bool
	for _, action := range plan.Actions {
		switch action.Reason {
		case "ownership_conflict":
			explained = strings.Contains(action.Detail, recorded) && strings.Contains(action.Detail, selected)
		case "already_current":
			independent = action.Resource.Kind == "instruction"
		case "ownership_state_conflict":
			bindingConflict = action.Resource.Kind == "agent-config"
		}
	}
	if !explained || !independent || !bindingConflict {
		t.Fatalf("incomplete home mismatch: %+v", plan.Actions)
	}
	run(0, "status", "--check", "--target", "claude-code")
	testkit.AssertFileContent(t, config, string(before))
	testkit.AssertPathMissing(t, filepath.Join(selected, "config.toml"))
}
