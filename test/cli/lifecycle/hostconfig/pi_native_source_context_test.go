package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/test/testkit"
)

func TestPiMCPAliasedRootsRefuseBeforePublication(t *testing.T) {
	for _, scope := range []string{"global", "project"} {
		t.Run(scope, func(t *testing.T) {
			project := newMCPCLIProject(t)
			log := installPiVersionFixture(t, project.root, "1.0.2")
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(project.root, ".pi"))
			manifest := fmt.Sprintf("version = 1\ntargets = [\"pi\"]\n\n[[mcp_server]]\nname = \"context7\"\ntargets = [\"pi\"]\nscope = %q\ntransport = \"stdio\"\ncommand = \"node\"\n", scope)
			config := `{"unmanaged":true,"mcpServers":{"manual":{"command":"echo"}}}`
			testkit.WriteFile(t, project.root, "daem.toml", manifest)
			testkit.WriteFile(t, project.root, ".pi/mcp.json", config)
			runMCPLock(t, project)
			beforeLock := string(testkit.ReadFile(t, project.lockfilePath))

			exit, stdout, stderr := runMCPCLI(t, "apply", "--manifest", project.manifestPath, "--yes", "--ignore")
			if exit == 0 {
				t.Fatalf("aliased-root apply was accepted: %s/%s", stdout, stderr)
			}
			testkit.AssertFileContent(t, filepath.Join(project.root, ".pi/mcp.json"), config)
			testkit.AssertFileContent(t, project.lockfilePath, beforeLock)
			testkit.AssertPathMissing(t, log)
			testkit.AssertPathMissing(t, filepath.Join(project.root, ".daem", "state.json"))
		})
	}
}

func TestPiSeparationBelongsToSelectedSettings(t *testing.T) {
	for _, tc := range []struct {
		scope  string
		native bool
	}{
		{"project", false}, {"global", false}, {"project", true},
	} {
		t.Run(fmt.Sprintf("%s/native=%t", tc.scope, tc.native), func(t *testing.T) {
			p := newMCPCLIProject(t)
			override := filepath.Join(p.root, ".pi")
			t.Setenv("PI_CODING_AGENT_DIR", override)
			testkit.WriteFile(t, p.root, "daem.toml", piPlacementManifest(t, p, tc.scope, tc.native))
			testkit.WriteFile(t, p.root, ".pi/mcp.json", `{"mcpServers":{"search":{"command":"node"}}}`)
			runMCPLock(t, p)
			plan := settingPlan(t, p, 0, "status")
			requirePlanReason(t, plan, "destination_conflict")
			requirePlanReason(t, plan, "missing_output")
			if !plan.HasErrors || *plan.CheckClean {
				t.Fatalf("separation failure not reflected in summary: %+v", plan)
			}
			checked := settingPlan(t, p, 1, "status", "--check", "--target", "pi")
			if *checked.CheckClean || len(checked.Actions) != 1 || checked.Actions[0].Reason != "destination_conflict" {
				t.Fatalf("checked Pi actions: %+v", checked.Actions)
			}
			independent := settingPlan(t, p, 0, "status", "--target", "opencode")
			if independent.HasErrors || len(independent.Actions) != 1 || independent.Actions[0].Reason != "missing_output" {
				t.Fatalf("independent actions: %+v", independent.Actions)
			}
			report := inventoryAt(t, p, []string{filepath.Join(override, "mcp.json")})
			if len(report.Unmanaged) != 1 || len(report.Blocked) != 0 {
				t.Fatalf("write veto suppressed occupancy: %+v", report)
			}
		})
	}
}

func piPlacementManifest(t *testing.T, p mcpCLIProject, scope string, withNative bool) string {
	t.Helper()
	manifest := fmt.Sprintf(`version=1
targets=['pi','opencode','codex']
[[mcp_server]]
name="search"
targets=["pi"]
scope=%q
transport="stdio"
command="node"
[[mcp_server]]
name="independent"
targets=["opencode"]
scope="project"
transport="stdio"
command="node"
`, scope)
	if withNative {
		manifest += codexSettings("project", "config.toml", "keys", "prefs.toml") + "targets=['codex']\n"
		testkit.WriteFile(t, p.root, "prefs.toml", "model='chosen'\n")
	}
	return manifest
}

func TestPiSeparationOnRecordedAndUnlockedEntries(t *testing.T) {
	p := newMCPCLIProject(t)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, "other"))
	both := piPlacementManifest(t, p, "project", false)
	testkit.WriteFile(t, p.root, "daem.toml", both)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install entries", "apply", "--manifest", p.manifestPath, "--yes")
	withoutPi := "version=1\ntargets=['pi','opencode']\n[[mcp_server]]\nname='independent'\ntargets=['opencode']\nscope='project'\ntransport='stdio'\ncommand='node'\n"
	testkit.WriteFile(t, p.root, "daem.toml", withoutPi)
	runMCPLock(t, p)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, ".pi"))
	testkit.WriteFile(t, p.root, "daem.toml", withoutPi+"[[mcp_server]]\nname='new'\ntargets=['pi']\nscope='project'\ntransport='stdio'\ncommand='node'\n")
	plan := settingPlan(t, p, 0, "status")
	if len(plan.Actions) != 3 {
		t.Fatalf("incomplete plan: %+v", plan.Actions)
	}
	requirePlanReason(t, plan, "destination_conflict")
	requirePlanReason(t, plan, "already_current")
	requirePlanReason(t, plan, "missing_lock")
}

func TestSelectedDocumentKindIsLocalToInspection(t *testing.T) {
	for _, link := range []bool{false, true} {
		t.Run(fmt.Sprintf("link=%t", link), func(t *testing.T) {
			p := newMCPCLIProject(t)
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, "other"))
			testkit.WriteFile(t, p.root, "daem.toml", piPlacementManifest(t, p, "project", false))
			runMCPLock(t, p)
			testkit.WriteFile(t, p.root, ".pi/other.json", `{"mcpServers":{"search":{"command":"node"}}}`)
			name := filepath.Join(p.root, ".pi", "mcp.json")
			if link {
				if err := os.Symlink("other.json", name); err != nil {
					t.Skip(err)
				}
			} else if err := os.Mkdir(name, 0o700); err != nil {
				t.Fatal(err)
			}
			plan := settingPlan(t, p, 1, "status", "--check")
			requirePlanReason(t, plan, "missing_live_observation")
			requirePlanReason(t, plan, "missing_output")
			requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)
			runMCPCLIExpect(t, 1, "require a regular file for apply", "apply", "--manifest", p.manifestPath, "--yes", "--ignore", "--json")
			testkit.AssertPathMissing(t, filepath.Join(p.root, "opencode.json"))
		})
	}
}

func TestUnobservableMCPAddressKeepsIndependentSettings(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		for _, withNative := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/native=%t", scope, withNative), func(t *testing.T) {
				p := newMCPCLIProject(t)
				testkit.WriteFile(t, p.root, "daem.toml", piPlacementManifest(t, p, scope, withNative))
				testkit.WriteFile(t, p.root, ".pi/mcp.json", `{"mcpServers":{"search":{"command":"node"}}}`)
				runMCPLock(t, p)
				broken := filepath.Join(p.root, "broken")
				if err := os.Symlink("broken", broken); err != nil {
					t.Skip(err)
				}
				t.Setenv("PI_CODING_AGENT_DIR", broken)
				plan := settingPlan(t, p, 0, "status")
				reasons := map[string]string{}
				for _, action := range plan.Actions {
					reasons[action.Target] = action.Reason
				}
				if reasons["pi"] != "missing_live_observation" || reasons["opencode"] != "missing_output" || withNative && reasons["codex"] != "missing_live_observation" {
					t.Fatalf("dependent results: %v", reasons)
				}
				report := inventoryAt(t, p, nil)
				want := 0
				if scope == "project" {
					want = 1
				}
				if len(report.Blocked) != 0 || len(report.Unmanaged) != want {
					t.Fatalf("inventory: %+v", report)
				}
			})
		}
	}
}
