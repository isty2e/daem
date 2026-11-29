package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lockfile"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestPiSharedMCPPublishesWithoutRuntimeQualification(t *testing.T) {
	for _, test := range []struct {
		name            string
		scope           string
		placement       aggregate.MCPPlacementID
		providerSource  string
		providerVersion string
	}{
		{"external Adapter with builtin disabled", "global", aggregate.MCPPlacementPiGlobal, "", ""},
		{"declared Adapter prerelease", "project", aggregate.MCPPlacementPiProject, "npm:pi-mcp-adapter@3.0.0-rc.1", "3.0.0-rc.1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			home := filepath.Join(project.root, "home")
			t.Setenv("HOME", home)
			t.Setenv("PI_CODING_AGENT_DIR", "")
			log := installNativeVersionFixture(t, project.root, "4.2.0")
			settings := `{"extensions":["!builtin:mcp"],"packages":["npm:pi-mcp-adapter@4.0.1"]}`
			if test.providerSource == "" {
				testkit.WriteFile(t, home, ".pi/agent/settings.json", settings)
			}
			manifest := fmt.Sprintf(`version = 1
targets = ["pi"]

[[mcp_server]]
name = "context7"
scope = %q
backend = "shared"
transport = "stdio"
command = "node"
args = ["server.js", "--flag"]
env = { TOKEN = { from_env = "SOURCE_TOKEN" } }
`, test.scope)
			if test.providerSource != "" {
				manifest += fmt.Sprintf(`
[[extension]]
id = "adapter"
carrier = "pi-package"
scope = "project"
source = { host_source = %q }
`, test.providerSource)
			}
			testkit.WriteFile(t, project.root, "daem.toml", manifest)
			runMCPLock(t, project)
			locked, err := lockfile.Load(t.Context(), project.lockfilePath)
			if err != nil {
				t.Fatal(err)
			}
			var shared bool
			for _, subject := range locked.Locked.Subjects() {
				if subject.EntityID().Name() == "context7" {
					if _, mediated := subject.MCPProviderContribution(); mediated {
						t.Fatal("shared projection depends on a locked provider")
					}
					shared = testkit.LockedManagedAggregateContribution(t, subject).CodecContractID() == aggregate.MCPCodecPiSharedStdio
				}
			}
			if !shared {
				t.Fatal("lock lacks shared MCP contribution")
			}

			placement, _ := aggregate.MCPPlacementForCodec(test.placement, aggregate.MCPCodecPiSharedStdio)
			stdout := runMCPPublicExampleApply(t, project, home, placement, mcpPublicExampleCase{
				providerSource: test.providerSource, providerVersion: test.providerVersion,
			})
			if strings.Contains(stdout, string(aggregate.MCPCodecPiAdapterStdio)) {
				t.Fatal("publishing a shared entry claimed an Adapter codec")
			}
			content := testkit.ReadFile(t, mcpPublicExampleAgentConfigPath(t, project.root, home, placement))
			var config struct {
				Servers map[string]map[string]json.RawMessage `json:"mcpServers"`
			}
			if err := json.Unmarshal(content, &config); err != nil {
				t.Fatal(err)
			}
			entry := config.Servers["context7"]
			if len(entry) != 3 || string(entry["command"]) != `"node"` {
				t.Fatalf("unexpected shared entry: %s", content)
			}
			var args []string
			var env map[string]string
			if json.Unmarshal(entry["args"], &args) != nil || !slices.Equal(args, []string{"server.js", "--flag"}) ||
				json.Unmarshal(entry["env"], &env) != nil || len(env) != 1 || env["TOKEN"] != "${SOURCE_TOKEN}" {
				t.Fatalf("args or symbolic env changed: %s", content)
			}
			testkit.AssertPathMissing(t, log)
			if test.providerSource == "" {
				testkit.AssertFileContent(t, filepath.Join(home, ".pi", "agent", "settings.json"), settings)
			}
		})
	}
}

func TestPiSharedMCPAdoptionAndUpdatesRespectOwnershipAndReaderOptions(t *testing.T) {
	project := newMCPCLIProject(t)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(project.root, "agent"))
	manifest := strings.Replace(nativePiManifest("project"), `backend = "native"`, `backend = "shared"`, 1)
	testkit.WriteFile(t, project.root, "daem.toml", manifest)
	runMCPLock(t, project)

	const matching = `{"mcpServers":{"context7":{"command":"node","args":["server.js"],"env":{"TOKEN":"${SOURCE_TOKEN}"},"lifecycle":"eager","exposure":"direct"}}}`
	conflict := strings.Replace(matching, `"server.js"`, `"manual.js"`, 1)
	testkit.WriteFile(t, project.root, ".pi/mcp.json", conflict)
	path := filepath.Join(project.root, ".pi", "mcp.json")
	apply := []string{"apply", "--manifest", project.manifestPath, "--yes", "--json"}
	adopt := append(slices.Clone(apply), "--manage-existing")
	runMCPCLIExpect(t, 1, "refuse a different unmanaged same-name entry", adopt...)
	testkit.AssertFileContent(t, path, conflict)
	testkit.AssertPathMissing(t, filepath.Join(project.root, ".daem", "state.json"))

	testkit.WriteFile(t, project.root, ".pi/mcp.json", matching)
	runMCPCLIExpect(t, 0, "adopt matching configured stdio values", adopt...)
	testkit.AssertFileContent(t, path, matching)

	// An independent edit to a reader option does not make the declared stdio
	// fields drift, and it must survive a later update to those fields.
	testkit.WriteFile(t, project.root, ".pi/mcp.json", strings.Replace(matching, `"direct"`, `"codemode"`, 1))
	testkit.WriteFile(t, project.root, "daem.toml", strings.Replace(manifest, `"server.js"`, `"new.js"`, 1))
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "update only the managed stdio fields", apply...)
	var config struct {
		Servers map[string]struct {
			Args      []string `json:"args"`
			Lifecycle string   `json:"lifecycle"`
			Exposure  string   `json:"exposure"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, path), &config); err != nil {
		t.Fatal(err)
	}
	updated := config.Servers["context7"]
	if !slices.Equal(updated.Args, []string{"new.js"}) || updated.Lifecycle != "eager" || updated.Exposure != "codemode" {
		t.Fatalf("unexpected managed fields or retained options: %#v", updated)
	}
}

func TestPiMCPTransitionRecordsSharedFormWithoutWritingTheConfig(t *testing.T) {
	for _, backend := range []string{"native", "adapter"} {
		t.Run(backend, func(t *testing.T) {
			var project mcpCLIProject
			var path string
			if backend == "adapter" {
				project = newManagedPiAdapterForBackendChange(t)
				path = filepath.Join(project.root, ".pi", "mcp.json")
			} else {
				project = newMCPCLIProject(t)
				agent := filepath.Join(project.root, "agent")
				installNativeVersionFixture(t, project.root, "1.0.2")
				t.Setenv("PI_CODING_AGENT_DIR", agent)
				testkit.WriteFile(t, project.root, "daem.toml", nativePiManifest("global"))
				runMCPLock(t, project)
				runMCPCLIExpect(t, 0, "write legacy Native entry", "apply", "--manifest", project.manifestPath, "--yes")
				path = filepath.Join(agent, "mcp.json")
			}
			priorConfig := testkit.ReadFile(t, path)
			priorStatePath := filepath.Join(project.root, ".daem", "state.json")
			priorState := testkit.ReadFile(t, priorStatePath)
			original := string(testkit.ReadFile(t, project.manifestPath))
			transition := strings.Replace(original, `backend = "native"`, `backend = "shared"`, 1)
			if transition == original {
				transition = strings.Replace(original, `transport = "stdio"`, "backend = \"shared\"\ntransport = \"stdio\"", 1)
			}
			t.Setenv("PATH", t.TempDir())
			changedDeclaration := strings.Replace(transition, `"server.js"`, `"different.js"`, 1)
			testkit.WriteFile(t, project.root, "daem.toml", changedDeclaration)
			runMCPLock(t, project)
			runMCPCLIExpect(t, 1, "refuse transition and simultaneous command change", "apply", "--manifest", project.manifestPath, "--yes", "--json")
			if !bytes.Equal(testkit.ReadFile(t, path), priorConfig) || !bytes.Equal(testkit.ReadFile(t, priorStatePath), priorState) {
				t.Fatal("refused transition changed the host file or stored baseline")
			}
			driftedConfig := bytes.Replace(priorConfig, []byte(`"server.js"`), []byte(`"different.js"`), 1)
			testkit.WriteFile(t, filepath.Dir(path), "mcp.json", string(driftedConfig))
			runMCPCLIExpect(t, 1, "refuse adoption of drifted legacy entry even when shared values match", "apply", "--manifest", project.manifestPath, "--yes", "--json")
			if !bytes.Equal(testkit.ReadFile(t, path), driftedConfig) || !bytes.Equal(testkit.ReadFile(t, priorStatePath), priorState) {
				t.Fatal("drift refusal changed the host file or stored baseline")
			}

			testkit.WriteFile(t, filepath.Dir(path), "mcp.json", string(priorConfig))
			fileBefore, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			testkit.WriteFile(t, project.root, "daem.toml", transition)
			runMCPLock(t, project)
			applyArgs := []string{"apply", "--manifest", project.manifestPath, "--yes", "--json"}
			if backend == "adapter" {
				interruptPiMCPTransitionAfterStateWrite(t, project)
			} else {
				runMCPCLIExpect(t, 0, "record shared form", applyArgs...)
			}
			if !bytes.Equal(testkit.ReadFile(t, path), priorConfig) {
				t.Fatal("transition did not preserve the complete Pi config")
			}
			if fileAfter, err := os.Stat(path); err != nil || !os.SameFile(fileBefore, fileAfter) {
				t.Fatalf("transition replaced the Pi document: %v", err)
			}
			state, err := statefile.LoadOptional(t.Context(), priorStatePath)
			if err != nil || len(state.ManagedAggregates()) != 1 || state.ManagedAggregates()[0].Contribution().CodecContractID() != aggregate.MCPCodecPiSharedStdio {
				t.Fatalf("expected one shared managed contribution: %v (%v)", state.ManagedAggregates(), err)
			}
			runMCPCLIExpect(t, 0, "shared entry is current", "status", "--manifest", project.manifestPath, "--check")
		})
	}
}

func TestPiMCPTransitionRecoversAlongsideAnIndependentNativeDocument(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.RecoveryEnvironment(t, root, true)
	workspace := filepath.Join(root, "workspace")
	project := mcpCLIProject{
		root: workspace, manifestPath: filepath.Join(workspace, "daem.toml"), lockfilePath: filepath.Join(workspace, "daem.lock.toml"),
	}
	installNativeVersionFixture(t, project.root, "1.0.2")
	testkit.WriteFile(t, project.root, "prefs.json", `{"theme":"before"}`)
	manifest := nativePiManifest("project") + `
[[agent_config]]
id = "pi-mcp-preferences"
targets = ["pi"]
scope = "project"
path = "settings.json"
source = "./prefs.json"
ownership = "keys"
`
	testkit.WriteFile(t, project.root, "daem.toml", manifest)
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "write the two independent contributions", "apply", "--manifest", project.manifestPath, "--yes")
	path := filepath.Join(project.root, ".pi", "mcp.json")
	settingsPath := filepath.Join(project.root, ".pi", "settings.json")
	statePath := filepath.Join(project.root, ".daem", "state.json")
	before := testkit.ReadFile(t, path)
	beforeSettings := testkit.ReadFile(t, settingsPath)
	beforeState := testkit.ReadFile(t, statePath)
	testkit.WriteFile(t, project.root, "prefs.json", `{"theme":"after"}`)
	testkit.WriteFile(t, project.root, "daem.toml", strings.Replace(manifest, `backend = "native"`, `backend = "shared"`, 1))
	runMCPLock(t, project)

	fixture := nativefixture.RecoveryFixture{Manifest: project.manifestPath, Destination: settingsPath}
	if code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "native-ordinary-host", "apply", "--yes"); code != nativefixture.RecoveryExit {
		t.Fatalf("apply did not reach native publication before writing state: %d %s %s", code, stdout, stderr)
	}
	if bytes.Equal(testkit.ReadFile(t, settingsPath), beforeSettings) || !bytes.Equal(testkit.ReadFile(t, path), before) || !bytes.Equal(testkit.ReadFile(t, statePath), beforeState) {
		t.Fatal("only the independent native file should have been published at interruption")
	}
	preview := runMCPCLIExpect(t, 0, "inspect retained combined journal", "recover", "--manifest", project.manifestPath, "--dry-run", "--json")
	plan := clijson.DecodeRecover(t, []byte(preview))
	if plan.Classification != "needs_rollback" {
		t.Fatalf("the retained combined journal should roll back, got %q", plan.Classification)
	}
	observedPiEntry := false
	for _, action := range plan.Actions {
		if action.Destination != ".pi/mcp.json" {
			continue
		}
		if action.Kind != "noop" || action.ContentPath != "/mcpServers/context7" {
			t.Fatalf("recovery should only observe the retained Pi entry, got %#v", action)
		}
		observedPiEntry = true
	}
	if !observedPiEntry {
		t.Fatal("the retained Pi entry was missing from the recovery plan")
	}
	runMCPCLIExpect(t, 0, "roll back the independent native write", "recover", "--manifest", project.manifestPath, "--yes", "--json")
	if !bytes.Equal(testkit.ReadFile(t, settingsPath), beforeSettings) || !bytes.Equal(testkit.ReadFile(t, path), before) || !bytes.Equal(testkit.ReadFile(t, statePath), beforeState) {
		t.Fatal("rollback did not retain the previous files and management")
	}

	runMCPCLIExpect(t, 0, "record shared form alongside a native document update", "apply", "--manifest", project.manifestPath, "--yes")
	if !bytes.Equal(testkit.ReadFile(t, path), before) {
		t.Fatal("transition did not retain the shared document")
	}
	var settings map[string]string
	if err := json.Unmarshal(testkit.ReadFile(t, settingsPath), &settings); err != nil || settings["theme"] != "after" {
		t.Fatalf("independent native update was lost: %v (%v)", settings, err)
	}
	runMCPCLIExpect(t, 0, "both independently managed settings are current", "status", "--manifest", project.manifestPath, "--check")
}

func interruptPiMCPTransitionAfterStateWrite(t *testing.T, project mcpCLIProject) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	planned, err := applyworkflow.PlanWrite(ctx, applyworkflow.CommandInput{ManifestPath: project.manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer planned.Close()
	statePublished := false
	_, err = applyworkflow.ExecuteWithOptions(ctx, planned, applyworkflow.ExecuteOptions{
		ExecuteEvents: func(event executionevent.Event) {
			if event.Kind == executionevent.StatefileWritten {
				statePublished = true
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) || !statePublished {
		t.Fatalf("expected interruption after publishing state, got published=%t err=%v", statePublished, err)
	}
	preview := runMCPCLIExpect(t, 0, "inspect interrupted transition", "recover", "--manifest", project.manifestPath, "--dry-run", "--json")
	if plan := clijson.DecodeRecover(t, []byte(preview)); plan.Classification != "clean_after" || len(plan.Actions) != 1 || plan.Actions[0].Kind != "cleanup" {
		t.Fatalf("interrupted transition should need cleanup only: %#v", plan)
	}
	runMCPCLIExpect(t, 0, "settle interrupted transition", "recover", "--manifest", project.manifestPath, "--yes", "--json")
}
