package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	daempaths "github.com/isty2e/daem/internal/paths"
)

func prepareAgentConfigUnmanageCLI(t *testing.T) (daempaths.Paths, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, variable := range []string{"CODEX_HOME", "PI_CODING_AGENT_DIR", "CLAUDE_CONFIG_DIR", "OPENCODE_CONFIG_DIR"} {
		t.Setenv(variable, "")
	}
	for _, variable := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(variable, filepath.Join(home, variable))
	}
	manifest := filepath.Join(home, "daem.toml")
	source := filepath.Join(home, "preferences.toml")
	if err := os.WriteFile(source, []byte("model='declared'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("version=1\ntargets=['codex']\n[[agent_config]]\nid='preferences'\nscope='global'\npath='config.toml'\nsource=%q\nownership='keys'\n", filepath.ToSlash(source))
	if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return paths, source, filepath.Join(home, ".codex", "config.toml")
}

func runAgentConfigUnmanageCLI(t *testing.T, args ...string) (int, []byte) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunWithOptions(args, RunOptions{Stdout: &stdout, Stderr: &stderr})
	if code != 0 {
		t.Logf("exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	return code, stdout.Bytes()
}

func TestCLIUnmanageAgentConfigKeepsItsDiagnosticPrefixWhenJSONDeliveryFails(t *testing.T) {
	paths, _, _ := prepareAgentConfigUnmanageCLI(t)
	var stderr bytes.Buffer
	code := RunWithOptions([]string{"unmanage", "agent-config", "preferences", "--manifest", paths.ManifestPath, "--json"}, RunOptions{
		Stdout: errorWriter{err: errors.New("private transport detail")}, Stderr: &stderr,
	})
	if code != 1 || !strings.Contains(stderr.String(), "unmanage failed: write json: ") || strings.Contains(stderr.String(), "private transport detail") {
		t.Fatal("JSON delivery lost command context or exposed transport details", code, stderr.String())
	}
}

func TestCLIManagementRoundTrip(t *testing.T) {
	paths, source, host := prepareAgentConfigUnmanageCLI(t)
	run := func(want int, args ...string) []byte {
		t.Helper()
		got, data := runAgentConfigUnmanageCLI(t, append(args, "--manifest", paths.ManifestPath)...)
		if got != want {
			t.Fatalf("%q: exit %d, want %d; %s", args, got, want, data)
		}
		return data
	}
	run(0, "lock")
	run(0, "apply", "--yes")
	state := readCLIUnmanageFile(t, paths.StatefilePath)
	original := readCLIUnmanageFile(t, paths.ManifestPath)
	locked := readCLIUnmanageFile(t, paths.LockfilePath)
	drift := []byte("model='mine'\nforeign=true\n")
	writeCLIUnmanageFile(t, host, drift)

	policy := func(command, mode, status string) {
		t.Helper()
		args := []string{command, "agent-config", "--key", "/model", "preferences", "--json"}
		if mode == "dry-run" {
			args = append(args, "--dry-run")
		}
		data := run(0, args...)
		var reply struct {
			Command, Mode, Policy, Management, Host string
			NextStep                                string `json:"next_step"`
			Changes                                 []struct{ Key string }
			Lockfile                                struct{ Status string }
			Selected                                []struct{ Key, Scope, Target string }
		}
		if err := json.Unmarshal(data, &reply); err != nil || reply.Command != command || reply.Mode != mode || reply.Policy != status || reply.Management != "unchanged" || reply.Host != "unchanged" || reply.NextStep == "" || len(reply.Selected) != 1 || reply.Selected[0].Key != "/model" || reply.Selected[0].Target != "codex" || reply.Selected[0].Scope != "global" {
			t.Fatalf("policy response: %s (%v)", data, err)
		}
		if status == "unchanged" {
			if len(reply.Changes) != 0 || reply.Lockfile.Status != "unchanged" {
				t.Fatal(string(data))
			}
		} else if len(reply.Changes) != 1 || reply.Changes[0].Key != "/model" || reply.Lockfile.Status == "unchanged" {
			t.Fatal(string(data))
		}
	}

	policy("unmanage", "dry-run", "proposed")
	assertCLIUnmanageFile(t, paths.ManifestPath, original)
	assertCLIUnmanageFile(t, paths.LockfilePath, locked)
	policy("unmanage", "write", "written")
	policy("unmanage", "write", "unchanged")
	assertCLIUnmanageFile(t, paths.StatefilePath, state)
	assertCLIUnmanageFile(t, host, drift)
	excluded := readCLIUnmanageFile(t, paths.ManifestPath)
	contracted := readCLIUnmanageFile(t, paths.LockfilePath)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths.LockfilePath); err != nil {
		t.Fatal(err)
	}

	handoff := func(command, flag string) []byte {
		t.Helper()
		data := run(0, command, "agent-config/preferences", "--key", "/model", flag, "--json")
		var reply struct {
			Command, Mode string
			Actions       []json.RawMessage
			Lockfile      *struct {
				Path    string
				Missing bool
			}
			LockOnly struct{ Skills, Hooks []json.RawMessage } `json:"lock_only"`
			Handoff  struct {
				Key            string
				ChangeRequired bool `json:"change_required"`
			}
		}
		if err := json.Unmarshal(data, &reply); err != nil || reply.Command != command || reply.Mode != map[string]string{"--yes": "write", "--dry-run": "dry-run"}[flag] || len(reply.Actions) == 0 {
			t.Fatalf("%s: %s (%v)", command, data, err)
		}
		if flag == "--dry-run" && command == "adopt" {
			if reply.Lockfile == nil || reply.Lockfile.Path != paths.LockfilePath || reply.Lockfile.Missing {
				t.Fatalf("adoption preview lost the selected lock: %s", data)
			}
		} else if reply.Lockfile != nil {
			t.Fatalf("unexpected lock observation: %s", data)
		}
		if reply.Handoff.Key != "/model" || !reply.Handoff.ChangeRequired || reply.LockOnly.Skills == nil || reply.LockOnly.Hooks == nil {
			t.Fatalf("invalid handoff selection or lock-only arrays: %s", data)
		}
		return data
	}
	handoff("release", "--dry-run")
	run(1, "release", "agent-config", "preferences", "--key", "/model")
	assertCLIUnmanageFile(t, paths.StatefilePath, state)
	data := handoff("release", "--yes")
	if !bytes.Contains(data, []byte("settled")) {
		t.Fatal(string(data))
	}
	released := readCLIUnmanageFile(t, paths.StatefilePath)
	if bytes.Equal(released, state) {
		t.Fatal("did not give up management")
	}
	run(0, "release", "agent-config", "preferences", "--key", "/model", "--yes")
	assertCLIUnmanageFile(t, paths.StatefilePath, released)
	assertCLIUnmanageFile(t, paths.ManifestPath, excluded)
	assertCLIUnmanageFile(t, host, drift)
	if _, err := os.Stat(paths.LockfilePath); !os.IsNotExist(err) {
		t.Fatal("release recreated lock")
	}
	writeCLIUnmanageFile(t, source, []byte("model='declared'\n"))
	writeCLIUnmanageFile(t, paths.LockfilePath, contracted)
	policy("manage", "write", "written")
	run(1, "adopt", "agent-config", "preferences", "--key", "/model", "--yes")
	assertCLIUnmanageFile(t, paths.StatefilePath, released)
	assertCLIUnmanageFile(t, host, drift)
	exact := []byte("model='declared'\nforeign=true\n")
	writeCLIUnmanageFile(t, host, exact)
	handoff("adopt", "--dry-run")
	run(1, "adopt", "agent-config", "preferences", "--key", "/model")
	assertCLIUnmanageFile(t, paths.StatefilePath, released)
	handoff("adopt", "--yes")
	if bytes.Equal(released, readCLIUnmanageFile(t, paths.StatefilePath)) {
		t.Fatal("did not adopt")
	}
	assertCLIUnmanageFile(t, host, exact)
}

func managementCommands(t *testing.T, manifest string) func(...string) {
	t.Helper()
	return func(args ...string) {
		t.Helper()
		if code, _ := runAgentConfigUnmanageCLI(t, append(args, "--manifest", manifest)...); code != 0 {
			t.Fatal(args, code)
		}
	}
}

func TestReleasedKeyStaysUnmanagedAcrossRelockAndApply(t *testing.T) {
	paths, source, host := prepareAgentConfigUnmanageCLI(t)
	run := managementCommands(t, paths.ManifestPath)
	initial := []byte("model='declared'\nscale=1\n")
	writeCLIUnmanageFile(t, source, initial)
	run("lock")
	run("apply", "--yes")
	installed := readCLIUnmanageFile(t, host)

	run("unmanage", "agent-config", "preferences", "--key", "/model")
	run("release", "agent-config", "preferences", "--key", "/model", "--yes")
	assertCLIUnmanageFile(t, source, initial)
	assertCLIUnmanageFile(t, host, installed)
	released := readCLIUnmanageFile(t, paths.StatefilePath)

	run("lock")
	run("apply", "--manage-existing", "--yes")
	assertCLIUnmanageFile(t, paths.StatefilePath, released)
	assertCLIUnmanageFile(t, host, installed)

	writeCLIUnmanageFile(t, host, []byte("model='mine'\nscale=1\n"))
	updated := []byte("model='upstream'\nscale=2\n")
	writeCLIUnmanageFile(t, source, updated)
	run("lock")
	run("apply", "--yes")
	run("status", "--check")
	assertCLIUnmanageFile(t, source, updated)
	var config struct {
		Model string
		Scale int
	}
	data := readCLIUnmanageFile(t, host)
	if err := toml.Unmarshal(data, &config); err != nil || config.Model != "mine" || config.Scale != 2 {
		t.Fatalf("expected local model and updated sibling, got %s (%v)", data, err)
	}
}

func TestLocalReleaseRechecksExclusionAfterPrompt(t *testing.T) {
	paths, _, host := prepareAgentConfigUnmanageCLI(t)
	run := managementCommands(t, paths.ManifestPath)
	run("lock")
	run("apply", "--yes")
	before := readCLIUnmanageFile(t, paths.StatefilePath)
	contents := readCLIUnmanageFile(t, host)
	run("unmanage", "agent-config", "preferences", "--key", "/model")

	var stdout, stderr bytes.Buffer
	args := []string{"release", "agent-config", "preferences", "--key", "/model", "--manifest", paths.ManifestPath}
	input := &beforeReadApplyConfirmation{
		reader: strings.NewReader("yes\n"),
		beforeRead: func() error {
			assertCLIUnmanageFile(t, paths.StatefilePath, before)
			if !strings.Contains(stdout.String(), "/model") {
				t.Errorf("missing key in preview: %s", &stdout)
			}
			run("manage", "agent-config", "preferences", "--key", "/model")
			return nil
		},
	}
	if code := RunWithOptions(args, interactiveRunOptions(input, &stdout, &stderr)); code != 1 || !input.read {
		t.Fatalf("release exit=%d prompted=%t stdout=%s stderr=%s", code, input.read, &stdout, &stderr)
	}
	assertCLIUnmanageFile(t, paths.StatefilePath, before)
	assertCLIUnmanageFile(t, host, contents)
	run("status", "--check")
}

func TestCLIManagementArguments(t *testing.T) {
	for _, command := range []string{"manage", "unmanage", "adopt", "release"} {
		bad := [][]string{nil, {"skill"}, {"skill", "my", "--key", "/x"}, {"agent-config", "a", "b", "--key", "/x"}, {"agent-config", "a", "--key="}, {"agent-config", "a", "--key", "/x", "--key", "/y"}}
		if command == "manage" || command == "unmanage" {
			bad = append(bad, []string{"extension", "example", "--yes"}, []string{"skill", "my", "--diff"})
		} else {
			for _, flag := range []string{"--only=skill/oracle", "--ignore", "--manage-existing", "--expect-plan=abc", "--dry-run"} {
				bad = append(bad, []string{"skill", "my", "--yes", flag})
			}
			bad = append(bad, []string{"extension", "example"})
		}
		for _, args := range bad {
			code, data := runAgentConfigUnmanageCLI(t, append(append([]string{command}, args...), "--json")...)
			var failure struct {
				Command string
				Error   json.RawMessage
			}
			if code != 2 || json.Unmarshal(data, &failure) != nil || failure.Command != command || len(failure.Error) == 0 {
				t.Fatalf("%q %q: exit %d %s", command, args, code, data)
			}
		}
	}
}
