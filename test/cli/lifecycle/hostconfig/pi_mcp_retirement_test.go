package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestPiMCPUpgradeAndSiblingRetirement(t *testing.T) {
	for _, record := range []struct{ format, sibling string }{{"adapter", "my.demo"}, {"native", "old"}} {
		for _, scenario := range []string{"delete", "absent", "drift", "extra insertion"} {
			t.Run(record.format+"/"+scenario, func(t *testing.T) {
				p := recordedPiMCPProject(t, record.format+"-two")
				path := filepath.Join(p.root, ".pi/mcp.json")
				statePath := filepath.Join(p.root, ".daem/state.json")
				priorState := string(testkit.ReadFile(t, statePath))
				type document struct {
					Servers   map[string]map[string]any `json:"mcpServers"`
					Unrelated bool                      `json:"unrelated"`
				}
				read := func() document {
					t.Helper()
					var result document
					if err := json.Unmarshal(testkit.ReadFile(t, path), &result); err != nil {
						t.Fatal(err)
					}
					return result
				}
				expected := read()
				expected.Unrelated = true
				expected.Servers["manual"] = map[string]any{"command": "external", "custom": true}
				switch scenario {
				case "absent":
					delete(expected.Servers, record.sibling)
				case "drift":
					expected.Servers[record.sibling]["command"] = "manual-change"
				case "extra insertion":
					testkit.WriteFile(t, p.root, "daem.toml", string(testkit.ReadFile(t, p.manifestPath))+piAuthoringPeer+independentOpenCodeServer)
				}
				data, err := json.Marshal(expected)
				if err != nil {
					t.Fatal(err)
				}
				testkit.WriteFile(t, p.root, ".pi/mcp.json", string(data))
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				runMCPLock(t, p)
				assertUnchanged := func() {
					t.Helper()
					testkit.AssertFileContent(t, path, string(data))
					testkit.AssertFileContent(t, statePath, priorState)
				}
				if scenario == "extra insertion" {
					for code, args := range [][]string{{"status"}, {"status", "--check"}} {
						status := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, code, "unsupported composition", append(args, "--manifest", p.manifestPath, "--json")...)))
						independent := false
						for _, action := range status.Actions {
							if action.Target == "opencode" && action.Kind == "create" {
								independent = true
							}
						}
						if *status.CheckClean || !status.HasErrors || !independent {
							t.Fatalf("lost blocked or independent result: %+v", status)
						}
					}
					runMCPCLIExpect(t, 1, "insertion is not deferrable", "apply", "--manifest", p.manifestPath, "--yes", "--ignore", "--json")
					testkit.AssertPathMissing(t, filepath.Join(p.root, "opencode.json"))
					assertUnchanged()
					return
				}
				if scenario == "drift" {
					runMCPCLIExpect(t, 1, "drift blocks entire group", "apply", "--manifest", p.manifestPath, "--yes", "--json")
					assertUnchanged()
					ignored := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "defer upgrade with failed retirement", "apply", "--manifest", p.manifestPath, "--yes", "--ignore", "--json")))
					var names []string
					for _, row := range ignored.DeferredOutputs {
						names = append(names, row.Subject.Name)
						if row.Late || (row.Reason == "depends_on_conflict") != (row.Subject.Name == "good") {
							t.Fatalf("lost initial conflict or dependency: %+v", row)
						}
					}
					if ignored.ActionCount != 0 || ignored.Selection != "ready" || len(names) != 2 || !slices.Contains(names, "good") || !slices.Contains(names, record.sibling) {
						t.Fatalf("not deferred together: %+v", ignored)
					}
					assertUnchanged()
					return
				}

				code, diff, diagnostic := testkit.RunCapturedCLI("status", "--diff", "--manifest", p.manifestPath)
				if code != 0 || !strings.Contains(diff, "mcp-server/good") || strings.Contains(diff, "actual:") || strings.Contains(diff, "desired:") {
					t.Errorf("expected a record upgrade without a content diff: %d %s %s", code, diff, diagnostic)
				}

				status := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, 0, "inspect retained entry", "status", "--manifest", p.manifestPath, "--json")))
				preview := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, 0, "preview both changes", "apply", "--manifest", p.manifestPath, "--dry-run", "--json")))
				for _, plan := range []clijson.Plan{status, preview} {
					assertMCPJSONDimensionInGroup(t, plan, "projection", "project_projection", "projected", "")
					assertMCPJSONDimensionInGroup(t, plan, "host", "same_scope_ownership", "managed", "")
					entry := plan.MCPStatuses[0]
					if entry.Subject.Name != "good" || entry.ContentPath != "/mcpServers/good" || entry.AdapterContractVersion != piMCPWireContract {
						t.Fatalf("expected the retained entry in the locked format: %+v", entry)
					}
				}

				wantSibling := "delete"
				if scenario == "absent" {
					wantSibling = "record"
				}
				actions := map[string]string{}
				for _, action := range preview.Actions {
					actions[action.ContentPath] = action.Kind
				}
				if preview.HasErrors || len(actions) != 2 || actions["/mcpServers/good"] != "record" || actions["/mcpServers/"+record.sibling] != wantSibling {
					t.Fatalf("wrong combined preview: %+v", preview)
				}
				assertUnchanged()
				result := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "settle both changes", "apply", "--manifest", p.manifestPath, "--yes", "--json")))
				if result.ActionCount != 2 || len(result.HostRouteAttempts) != 0 {
					t.Fatalf("wrong settlement: %+v", result)
				}
				delete(expected.Servers, record.sibling)
				if got := read(); !reflect.DeepEqual(got, expected) {
					t.Fatalf("changed more than the requested deletion: %#v, want %#v", got, expected)
				}
				if scenario == "absent" {
					after, err := os.Stat(path)
					if err != nil || !os.SameFile(info, after) || after.Mode() != info.Mode() {
						t.Fatalf("absent retirement replaced the file: %v", err)
					}
					testkit.AssertFileContent(t, path, string(data))
				}
				assertPiMCPReleaseState(t, statePath, record.format == "adapter", piMCPWireContract)
				assertPiMCPSettled(t, p)
			})
		}
	}
}

func TestPiMCPStatusReportsDriftBesideInvalidRetirement(t *testing.T) {
	p := recordedPiMCPProject(t, "adapter-two")
	runMCPLock(t, p)
	const config = `{
		"mcpServers": {
			"good": {"command": "changed", "lifecycle": "lazy", "disabled": false},
			"my.demo": {"command": "node", "custom": true}
		}
	}`
	testkit.WriteFile(t, p.root, ".pi/mcp.json", config)

	report := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, 1, "inspect blocked retirement", "status", "--check", "--manifest", p.manifestPath, "--json")))
	if !report.HasErrors {
		t.Fatal("expected the invalid retirement to block the file")
	}
	assertMCPJSONDimensionInGroup(t, report, "projection", "project_projection", "drifted", "")
	if report.MCPStatuses[0].Subject.Name != "good" {
		t.Fatalf("reported drift on the wrong entry: %+v", report.MCPStatuses)
	}
}

func TestPiMCPLateConflictDefersUpgradeAndRetirement(t *testing.T) {
	for _, scenario := range []string{"present sibling", "absent sibling"} {
		t.Run(scenario, func(t *testing.T) {
			p := recordedPiMCPProject(t, "adapter-two")
			path := filepath.Join(p.root, ".pi/mcp.json")
			statePath := filepath.Join(p.root, ".daem/state.json")
			before := string(testkit.ReadFile(t, statePath))
			if scenario == "absent sibling" {
				testkit.WriteFile(t, p.root, ".pi/mcp.json", string(testkit.ReadFile(t, "testdata/pi-mcp/adapter.mcp.json")))
			}
			runMCPLock(t, p)
			plan, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: p.manifestPath, ConflictPolicy: applyworkflow.IgnoreConflicts})
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			if len(plan.DeferredOutputs) != 0 {
				t.Fatalf("already deferred before drift: %+v", plan.DeferredOutputs)
			}
			drift := strings.Replace(string(testkit.ReadFile(t, path)), "server.js", "late.js", 1)
			testkit.WriteFile(t, p.root, ".pi/mcp.json", drift)
			applied, err := applyworkflow.ExecuteWithOptions(t.Context(), plan, applyworkflow.ExecuteOptions{})
			if err != nil || applied.ActionCount != 0 || len(applied.DeferredOutputs) != 2 || !applied.DeferredOutputs[0].Late || !applied.DeferredOutputs[1].Late {
				t.Fatalf("late drift split the group: %v %+v", err, applied.DeferredOutputs)
			}
			testkit.AssertFileContent(t, path, drift)
			testkit.AssertFileContent(t, statePath, before)
		})
	}
}

func TestPiMCPRemoveObsoleteIDKeepsPackageAndOtherServer(t *testing.T) {
	p := recordedPiMCPProject(t, "adapter-two")
	text := string(testkit.ReadFile(t, p.manifestPath))
	_, recipe, _ := strings.Cut(text, "[[mcp_server]]")
	testkit.WriteFile(t, p.root, "daem.toml", text+"\n[[mcp_server]]"+strings.Replace(recipe, "good", "my.demo", 1))
	path := filepath.Join(p.root, ".pi/mcp.json")
	before := string(testkit.ReadFile(t, path))
	runMCPCLIExpect(t, 0, "remove an old ID", "remove", "mcp-server", "my.demo", "--target", "pi", "--scope", "project", "--manifest", p.manifestPath, "--json")
	manifest := string(testkit.ReadFile(t, p.manifestPath))
	if strings.Contains(manifest, "my.demo") || !strings.Contains(manifest, `name = "good"`) || !strings.Contains(manifest, `id = "tools"`) || !strings.Contains(manifest, "npm:pi-mcp-adapter@^2.13.0") {
		t.Fatalf("wrong declaration removed: %s", manifest)
	}
	testkit.AssertFileContent(t, path, before)
	runMCPLock(t, p)

	code, preview, diagnostic := testkit.RunCapturedCLI("apply", "--dry-run", "--manifest", p.manifestPath)
	if code != 0 || !strings.Contains(preview, "upgrade management record (entry unchanged)") || !strings.Contains(preview, "remove managed output") {
		t.Fatalf("ambiguous management upgrade and retirement: %d %s %s", code, preview, diagnostic)
	}

	interruptPiMCPTransitionAfterStateWrite(t, p)
	if strings.Contains(string(testkit.ReadFile(t, path)), "my.demo") {
		t.Fatal("old entry survived approved deletion")
	}
	assertPiMCPSettled(t, p)
}

func TestPiMCPOldRetirementBesideCurrentReaderOptions(t *testing.T) {
	p := recordedPiMCPProject(t, "adapter-two")
	// Replace only good's recorded row with the corresponding current row.
	statePath := filepath.Join(p.root, ".daem/state.json")
	var state map[string]json.RawMessage
	if err := json.Unmarshal(testkit.ReadFile(t, statePath), &state); err != nil {
		t.Fatal(err)
	}
	const rows = "managed_aggregate_contributions"
	var legacy []json.RawMessage
	if err := json.Unmarshal(state[rows], &legacy); err != nil || len(legacy) != 2 {
		t.Fatalf("bad Adapter recording: %v", err)
	}
	var current struct {
		Rows []json.RawMessage `json:"managed_aggregate_contributions"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, "testdata/pi-mcp/shared.state.json"), &current); err != nil || len(current.Rows) != 1 {
		t.Fatalf("bad current recording: %v", err)
	}
	legacy[0] = current.Rows[0]
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	state[rows] = data
	testkit.WriteUncheckedStatefile(t, statePath, state)
	path := filepath.Join(p.root, ".pi/mcp.json")
	prior := string(testkit.ReadFile(t, path))
	testkit.WriteFile(t, p.root, ".pi/mcp.json", strings.Replace(prior, `"lifecycle": "lazy"`, `"enabled": false, "exposure": "direct"`, 1))
	runMCPLock(t, p)
	result := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "keep current sibling under its own contract", "apply", "--yes", "--manifest", p.manifestPath, "--json")))
	actions := map[string]string{}
	for _, action := range result.Actions {
		actions[action.ContentPath] = action.Kind
	}
	if result.ActionCount != 1 || actions["/mcpServers/my.demo"] != "delete" || actions["/mcpServers/good"] != "noop" {
		t.Fatalf("expected only old retirement: %+v", result.Actions)
	}
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(testkit.ReadFile(t, path), &doc); err != nil || len(doc.Servers) != 1 || doc.Servers["good"]["enabled"] != false || doc.Servers["good"]["exposure"] != "direct" {
		t.Fatalf("changed retained options: %v %+v", err, doc)
	}
	assertPiMCPSettled(t, p)
}
