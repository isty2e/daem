package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestPiMCPPublishesWithoutRuntimeQualification(t *testing.T) {
	for _, test := range []struct {
		name           string
		scope          string
		placement      aggregate.MCPPlacementID
		packageSource  string
		packageVersion string
	}{
		{"external Adapter with builtin disabled", "global", aggregate.MCPPlacementPiGlobal, "", ""},
		{"declared Adapter prerelease", "project", aggregate.MCPPlacementPiProject, "npm:pi-mcp-adapter@3.0.0-rc.1", "3.0.0-rc.1"},
		{"declared Adapter major", "global", aggregate.MCPPlacementPiGlobal, "npm:pi-mcp-adapter@4.1.0", "4.1.0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			home := filepath.Join(project.root, "home")
			t.Setenv("HOME", home)
			t.Setenv("PI_CODING_AGENT_DIR", "")
			log := installPiVersionFixture(t, project.root, "4.2.0")
			settings := `{"extensions":["!builtin:mcp"],"packages":["npm:pi-mcp-adapter@4.0.1"]}`
			if test.packageSource == "" {
				testkit.WriteFile(t, home, ".pi/agent/settings.json", settings)
			}
			manifest := fmt.Sprintf(`version = 1
targets = ["pi"]

[[mcp_server]]
name = "context7"
scope = %q
transport = "stdio"
command = "node"
args = ["server.js", "--flag"]
env = { TOKEN = { from_env = "SOURCE_TOKEN" } }
`, test.scope)
			if test.packageSource != "" {
				manifest += fmt.Sprintf(`
[[extension]]
id = "adapter"
carrier = "pi-package"
scope = %q
source = { host_source = %q }
`, test.scope, test.packageSource)
			}
			testkit.WriteFile(t, project.root, "daem.toml", manifest)
			runMCPLock(t, project)
			locked, err := lockfile.Load(t.Context(), project.lockfilePath)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, subject := range locked.Locked.Subjects() {
				if subject.EntityID().Name() == "context7" {
					found = testkit.LockedManagedAggregateContribution(t, subject).CodecContractID() == piMCPWireContract
				}
			}
			if !found || bytes.Contains(testkit.ReadFile(t, project.lockfilePath), []byte("mcp_provider_contribution")) {
				t.Fatal("lock lacks an independent Pi MCP contribution")
			}

			placement, ok := aggregate.ImplementedMCPPlacement("pi", target.Scope(test.scope))
			if !ok || placement.ID() != test.placement {
				t.Fatalf("missing Pi placement for %s", test.scope)
			}
			stdout := runMCPPublicExampleApply(t, project, home, placement, mcpPublicExampleCase{
				packageSource: test.packageSource, packageVersion: test.packageVersion,
			})
			if strings.Contains(stdout, "pi-mcp-adapter-stdio-v1") {
				t.Fatal("publishing a Pi entry claimed an Adapter codec")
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
				t.Fatalf("unexpected Pi entry: %s", content)
			}
			var args []string
			var env map[string]string
			if json.Unmarshal(entry["args"], &args) != nil || !slices.Equal(args, []string{"server.js", "--flag"}) ||
				json.Unmarshal(entry["env"], &env) != nil || len(env) != 1 || env["TOKEN"] != "${SOURCE_TOKEN}" {
				t.Fatalf("args or symbolic env changed: %s", content)
			}
			runMCPPublicExampleStatus(t, project, placement)
			testkit.AssertPathMissing(t, log)
			if test.packageSource == "" {
				testkit.AssertFileContent(t, filepath.Join(home, ".pi", "agent", "settings.json"), settings)
			}
		})
	}
}

func TestPiMCPAdoptionAndUpdatesRespectOwnershipAndReaderOptions(t *testing.T) {
	project := newMCPCLIProject(t)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(project.root, "agent"))
	manifest := piMCPManifest("project")
	testkit.WriteFile(t, project.root, "daem.toml", manifest)
	runMCPLock(t, project)

	const matching = `{"mcpServers":{"context7":{"command":"node","args":["server.js"],"env":{"TOKEN":"${SOURCE_TOKEN}"},"type":"stdio","enabled":false,"disabled":true,"lifecycle":"eager","exposure":"direct"}}}`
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
	runMCPCLIExpect(t, 0, "option-only changes are not drift", "status", "--manifest", project.manifestPath, "--check")
	testkit.WriteFile(t, project.root, "daem.toml", strings.Replace(manifest, `"server.js"`, `"new.js"`, 1))
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "update only the managed stdio fields", apply...)
	var config struct {
		Servers map[string]struct {
			Args      []string `json:"args"`
			Type      string   `json:"type"`
			Enabled   *bool    `json:"enabled"`
			Disabled  bool     `json:"disabled"`
			Lifecycle string   `json:"lifecycle"`
			Exposure  string   `json:"exposure"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, path), &config); err != nil {
		t.Fatal(err)
	}
	updated := config.Servers["context7"]
	if !slices.Equal(updated.Args, []string{"new.js"}) || updated.Enabled == nil || *updated.Enabled || !updated.Disabled || updated.Type != "stdio" || updated.Lifecycle != "eager" || updated.Exposure != "codemode" {
		t.Fatalf("unexpected managed fields or retained options: %#v", updated)
	}
}

func TestPiMCPTransitionWithoutWritingTheConfig(t *testing.T) {
	for _, format := range []string{"native", "adapter"} {
		t.Run(format, func(t *testing.T) {
			project := recordedPiMCPProject(t, format)
			path := filepath.Join(project.root, ".pi/mcp.json")
			priorConfig := testkit.ReadFile(t, path)
			priorStatePath := filepath.Join(project.root, ".daem/state.json")
			priorState := testkit.ReadFile(t, priorStatePath)
			transition := string(testkit.ReadFile(t, project.manifestPath))
			changedDeclaration := strings.Replace(transition, `"server.js"`, `"different.js"`, 1)
			testkit.WriteFile(t, project.root, "daem.toml", changedDeclaration)
			runMCPLock(t, project)
			runMCPCLIExpect(t, 1, "refuse transition and simultaneous command change", "apply", "--manifest", project.manifestPath, "--yes", "--json")
			if !bytes.Equal(testkit.ReadFile(t, path), priorConfig) || !bytes.Equal(testkit.ReadFile(t, priorStatePath), priorState) {
				t.Fatal("refused transition changed the host file or stored baseline")
			}
			driftedConfig := bytes.Replace(priorConfig, []byte(`"server.js"`), []byte(`"different.js"`), 1)
			testkit.WriteFile(t, filepath.Dir(path), "mcp.json", string(driftedConfig))
			runMCPCLIExpect(t, 1, "refuse adoption of drifted legacy entry even when the new request matches", "apply", "--manifest", project.manifestPath, "--yes", "--json")
			if !bytes.Equal(testkit.ReadFile(t, path), driftedConfig) || !bytes.Equal(testkit.ReadFile(t, priorStatePath), priorState) {
				t.Fatal("drift refusal changed the host file or stored baseline")
			}

			testkit.WriteFile(t, project.root, "daem.toml", transition)
			runMCPLock(t, project)
			testkit.WriteFile(t, filepath.Dir(path), "mcp.json", `{"mcpServers":{}}`)
			runMCPCLIExpect(t, 1, "do not recreate a missing managed entry", "apply", "--manifest", project.manifestPath, "--yes", "--manage-existing", "--json")
			testkit.AssertFileContent(t, path, `{"mcpServers":{}}`)
			testkit.AssertFileContent(t, priorStatePath, string(priorState))
			testkit.WriteFile(t, filepath.Dir(path), "mcp.json", string(priorConfig))
			fileBefore, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"status", "--check"}, {"apply", "--dry-run"}} {
				wantExit := 0
				if args[0] == "status" {
					wantExit = 1
				}
				plan := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, wantExit, "pending management upgrade", append(args, "--manifest", project.manifestPath, "--json")...)))
				if plan.HasErrors || (plan.CheckClean != nil && *plan.CheckClean) || len(plan.Actions) != 1 || plan.Actions[0].Kind != "record" || plan.Actions[0].ContentPath != "/mcpServers/good" {
					t.Fatalf("expected only a record change: %+v", plan)
				}
				assertMCPJSONDimensionInGroup(t, plan, "host", "same_scope_ownership", "managed", "")
			}
			human := runMCPCLIExpect(t, 0, "show pending ownership change", "status", "--manifest", project.manifestPath)
			if !strings.Contains(human, "good") || !strings.Contains(human, "record") {
				t.Fatalf("missing management-only change: %s", human)
			}
			testkit.AssertFileContent(t, priorStatePath, string(priorState))
			applyArgs := []string{"apply", "--manifest", project.manifestPath, "--yes", "--json"}
			if format == "adapter" {
				interruptPiMCPTransitionAfterStateWrite(t, project)
			} else {
				runMCPCLIExpect(t, 0, "record current format", applyArgs...)
			}
			if !bytes.Equal(testkit.ReadFile(t, path), priorConfig) {
				t.Fatal("transition did not preserve the complete Pi config")
			}
			if fileAfter, err := os.Stat(path); err != nil || !os.SameFile(fileBefore, fileAfter) || fileBefore.Mode() != fileAfter.Mode() {
				t.Fatalf("transition replaced the Pi document: %v", err)
			}

			assertPiMCPSettled(t, project)
		})
	}
}

func TestPiMCPTransitionRecoversAlongsideAnIndependentNativeDocument(t *testing.T) {
	project := recordedPiMCPProject(t, "native-settings")
	manifest := string(testkit.ReadFile(t, project.manifestPath))
	path := filepath.Join(project.root, ".pi", "mcp.json")
	settingsPath := filepath.Join(project.root, ".pi", "settings.json")
	statePath := filepath.Join(project.root, ".daem", "state.json")
	before := testkit.ReadFile(t, path)
	beforeSettings := testkit.ReadFile(t, settingsPath)
	beforeState := testkit.ReadFile(t, statePath)
	testkit.WriteFile(t, project.root, "prefs.json", `{"theme":"after"}`)

	runMCPLock(t, project)

	fixture := nativefixture.RecoveryFixture{Manifest: project.manifestPath, Destination: settingsPath}
	if code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "native-ordinary-host", "apply", "--yes"); code != nativefixture.RecoveryExit {
		t.Fatalf("apply did not reach native publication before writing state: %d %s %s", code, stdout, stderr)
	}
	if bytes.Equal(testkit.ReadFile(t, settingsPath), beforeSettings) || !bytes.Equal(testkit.ReadFile(t, path), before) || !bytes.Equal(testkit.ReadFile(t, statePath), beforeState) {
		t.Fatal("only the independent native file should have been published at interruption")
	}
	// Recovery must use journal evidence even if the operator restored old TOML.
	testkit.WriteFile(t, project.root, "daem.toml", strings.Replace(manifest, `transport = "stdio"`, "backend = \"native\"\ntransport = \"stdio\"", 1))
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
		if action.Kind != "noop" || action.ContentPath != "/mcpServers/good" {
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

	testkit.WriteFile(t, project.root, "daem.toml", manifest)
	runMCPCLIExpect(t, 0, "record current format alongside a native document update", "apply", "--manifest", project.manifestPath, "--yes")
	if !bytes.Equal(testkit.ReadFile(t, path), before) {
		t.Fatal("transition did not retain the server document")
	}
	var settings map[string]string
	if err := json.Unmarshal(testkit.ReadFile(t, settingsPath), &settings); err != nil || settings["theme"] != "after" {
		t.Fatalf("independent native update was lost: %v (%v)", settings, err)
	}
	runMCPCLIExpect(t, 0, "both independently managed settings are current", "status", "--manifest", project.manifestPath, "--check")
}

func TestPiMCPRetirementRecoversBeforeStatePublication(t *testing.T) {
	for _, boundary := range []string{"ordinary-before-state", "native-ordinary-before-state"} {
		t.Run(boundary, func(t *testing.T) {
			p := recordedPiMCPProject(t, "native-two")
			manifest := string(testkit.ReadFile(t, p.manifestPath))
			if boundary == "native-ordinary-before-state" {
				manifest += piMCPPreferences
				testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"after"}`)
				testkit.WriteFile(t, p.root, "daem.toml", manifest)
			}
			runMCPLock(t, p)
			path := filepath.Join(p.root, ".pi/mcp.json")
			state := filepath.Join(p.root, ".daem/state.json")
			before, beforeState := testkit.ReadFile(t, path), testkit.ReadFile(t, state)
			fixture := nativefixture.RecoveryFixture{Manifest: p.manifestPath, Destination: path}
			if code, out, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, boundary, "apply", "--yes"); code != nativefixture.RecoveryExit {
				t.Fatalf("apply did not reach %s: %d %s %s", boundary, code, out, stderr)
			}
			published := string(testkit.ReadFile(t, path))
			if strings.Contains(published, `"old"`) || !strings.Contains(published, `"good"`) || !bytes.Equal(testkit.ReadFile(t, state), beforeState) {
				t.Fatal("expected just the retired entry to be removed before state publication")
			}

			// Do not undo a retirement over an edit to the retained entry.
			edited := strings.Replace(published, "server.js", "local.js", 1)
			testkit.WriteFile(t, p.root, ".pi/mcp.json", edited)
			runMCPCLIExpect(t, 1, "preserve local edit", "recover", "--manifest", p.manifestPath, "--yes")
			testkit.AssertFileContent(t, path, edited)
			testkit.WriteFile(t, p.root, ".pi/mcp.json", published)

			preview := runMCPCLIExpect(t, 0, "preview interrupted retirement", "recover", "--manifest", p.manifestPath, "--dry-run", "--json")
			plan := clijson.DecodeRecover(t, []byte(preview))
			actions := map[string]string{}
			for _, action := range plan.Actions {
				if action.Destination == ".pi/mcp.json" {
					actions[action.ContentPath] = action.Kind
				}
			}
			if plan.Classification != "needs_rollback" || actions["/mcpServers/good"] != "noop" || actions["/mcpServers/old"] != "restore_write" {
				t.Fatalf("unexpected rollback: %+v", plan)
			}
			runMCPCLIExpect(t, 0, "restore retired entry", "recover", "--manifest", p.manifestPath, "--yes")
			if !bytes.Equal(testkit.ReadFile(t, state), beforeState) {
				t.Fatal("rollback changed the original record")
			}
			var prior, restored map[string]any
			if json.Unmarshal(before, &prior) != nil || json.Unmarshal(testkit.ReadFile(t, path), &restored) != nil || !reflect.DeepEqual(prior, restored) {
				t.Fatalf("rollback lost recorded server data: %+v", restored)
			}
			runMCPCLIExpect(t, 0, "retry retirement", "apply", "--manifest", p.manifestPath, "--yes")
			runMCPCLIExpect(t, 0, "check retry", "status", "--manifest", p.manifestPath, "--check")
		})
	}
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

func TestPiMCPUpgradeRechecksApproval(t *testing.T) {
	for _, change := range []string{"file", "declaration"} {
		t.Run(change, func(t *testing.T) {
			p := recordedPiMCPProject(t, "native")
			runMCPLock(t, p)
			statePath := filepath.Join(p.root, ".daem/state.json")
			before := string(testkit.ReadFile(t, statePath))
			plan, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: p.manifestPath})
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			path := filepath.Join(p.root, ".pi/mcp.json")
			config := string(testkit.ReadFile(t, path))
			if change == "file" {
				config = strings.Replace(config, "server.js", "late.js", 1)
				testkit.WriteFile(t, p.root, ".pi/mcp.json", config)
			} else {
				testkit.WriteFile(t, p.root, "daem.toml", strings.Replace(string(testkit.ReadFile(t, p.manifestPath)), "server.js", "late.js", 1))
			}
			if _, err := applyworkflow.ExecuteWithOptions(t.Context(), plan, applyworkflow.ExecuteOptions{}); err == nil {
				t.Fatal("stale approval authorized a management upgrade")
			}
			testkit.AssertFileContent(t, path, config)
			testkit.AssertFileContent(t, statePath, before)
		})
	}
}
