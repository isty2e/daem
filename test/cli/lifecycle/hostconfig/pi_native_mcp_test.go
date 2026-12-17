package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/test/testkit"
)

func TestPiMCPApplyConvergesAndRemovesWithMissingPi(t *testing.T) {
	project := newMCPCLIProject(t)
	log := installPiVersionFixture(t, project.root, "1.0.2")
	unsetEnvForMCPDelegateTest(t, "SOURCE_TOKEN")
	testkit.WriteFile(t, project.root, "daem.toml", piMCPManifest("project"))
	testkit.WriteFile(t, project.root, aggregate.PiProjectMCPConfigPath, `{"unmanaged":true,"mcpServers":{"manual":{"command":"echo","env":{"TOKEN":"host-only"}}}}`)
	runMCPLock(t, project)
	exit, stdout, stderr := runMCPCLI(t, "apply", "--manifest", project.manifestPath, "--yes")
	if exit != 0 {
		t.Fatalf("Pi MCP apply = %d, %s, %s", exit, stdout, stderr)
	}
	configPath := filepath.Join(project.root, aggregate.PiProjectMCPConfigPath)
	var config struct {
		Unmanaged bool `json:"unmanaged"`
		Servers   map[string]struct {
			Command  string            `json:"command"`
			Args     []string          `json:"args"`
			Env      map[string]string `json:"env"`
			Enabled  *bool             `json:"enabled"`
			Exposure string            `json:"exposure"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, configPath), &config); err != nil {
		t.Fatal(err)
	}
	managed := config.Servers["context7"]
	if !config.Unmanaged || len(config.Servers) != 2 || managed.Command != "node" || managed.Enabled != nil || managed.Exposure != "" || managed.Env["TOKEN"] != "${SOURCE_TOKEN}" {
		t.Fatalf("Pi MCP config = %#v", config)
	}
	testkit.AssertPathMissing(t, log)

	testkit.WriteFile(t, project.root, "daem.toml", "version = 1\ntargets = [\"pi\"]\n")
	t.Setenv("PATH", t.TempDir())
	runMCPLock(t, project)
	exit, stdout, stderr = runMCPCLI(t, "apply", "--manifest", project.manifestPath, "--yes")
	if exit != 0 {
		t.Fatalf("stored Pi removal with missing Pi = %d, %s, %s", exit, stdout, stderr)
	}
	config.Servers = nil
	if err := json.Unmarshal(testkit.ReadFile(t, configPath), &config); err != nil {
		t.Fatal(err)
	}
	if !config.Unmanaged || len(config.Servers) != 1 || config.Servers["manual"].Env["TOKEN"] != "host-only" {
		t.Fatalf("removal changed unmanaged config = %#v", config)
	}
}

func piMCPManifest(scope string) string {
	return "version = 1\ntargets = [\"pi\"]\n\n[[mcp_server]]\nname = \"context7\"\ntargets = [\"pi\"]\nscope = \"" + scope + "\"\ntransport = \"stdio\"\ncommand = \"node\"\nargs = [\"server.js\"]\nenv = { TOKEN = { from_env = \"SOURCE_TOKEN\" } }\n"
}

func installPiVersionFixture(t *testing.T, root string, version string) string {
	t.Helper()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "pi-calls.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$DAEM_PI_TEST_LOG\"\n[ \"$1\" = --version ] || exit 97\nprintf '%s\\n' '" + version + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("DAEM_PI_TEST_LOG", log)
	return log
}

func TestPiMCPGlobalRemovalWithMissingPi(t *testing.T) {
	project := newMCPCLIProject(t)
	t.Setenv("HOME", filepath.Join(project.root, "home"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	installPiVersionFixture(t, project.root, "1.0.2")
	t.Setenv("SOURCE_TOKEN", "fixture-runtime-secret")
	testkit.WriteFile(t, project.root, "daem.toml", piMCPManifest("global"))
	runMCPLock(t, project)
	exit, stdout, stderr := runMCPCLI(t, "apply", "--manifest", project.manifestPath, "--yes")
	if exit != 0 {
		t.Fatalf("global Pi MCP apply = %d, %s, %s", exit, stdout, stderr)
	}
	globalPath := filepath.Join(project.root, "home", ".pi", "agent", "mcp.json")
	if _, err := os.Stat(globalPath); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, project.root, "daem.toml", "version = 1\ntargets = [\"pi\"]\n")
	t.Setenv("PATH", t.TempDir())
	runMCPLock(t, project)
	exit, stdout, stderr = runMCPCLI(t, "apply", "--manifest", project.manifestPath, "--yes")
	if exit != 0 {
		t.Fatalf("stored global retirement = %d, %s, %s", exit, stdout, stderr)
	}
	var retired struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, globalPath), &retired); err != nil || len(retired.Servers) != 0 {
		t.Fatalf("global contribution was not removed: %#v, %v", retired, err)
	}
}
