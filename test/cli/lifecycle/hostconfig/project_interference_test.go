package cli_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestProjectMCPRespectsRegisteredOwner(t *testing.T) {
	for _, operation := range []string{"adopt", "update", "remove"} {
		t.Run(operation, func(t *testing.T) {
			a, b := newMCPCLIProject(t), newMCPCLIProject(t)
			shared := filepath.Join(a.root, ".pi")
			live := filepath.Join(shared, "mcp.json")
			other := filepath.Join(a.root, "other-agent-root")
			t.Setenv("PI_CODING_AGENT_DIR", other)
			manifest := piMCPManifest("project")
			testkit.WriteFile(t, a.root, "daem.toml", manifest)
			runMCPLock(t, a)
			const id = "projection/pi.project.mcp-server/context7"
			var managed []string
			if operation != "adopt" {
				runMCPCLIExpect(t, 0, "install project", "apply", "--manifest", a.manifestPath, "--yes")
				managed = []string{id}
			}

			// Both workspaces see the same registry, but each has distinct project and global roots.
			t.Setenv("PI_CODING_AGENT_DIR", shared)
			testkit.WriteFile(t, b.root, "daem.toml", piMCPManifest("global"))
			runMCPLock(t, b)
			runMCPCLIExpect(t, 0, "establish global claim", "apply", "--manifest", b.manifestPath, "--manage-existing", "--yes")

			t.Setenv("PI_CODING_AGENT_DIR", other)
			switch operation {
			case "update":
				manifest = strings.Replace(manifest, "server.js", "next.js", 1)
			case "remove":
				manifest = "version = 1\ntargets = [\"pi\"]\n"
			}
			testkit.WriteFile(t, a.root, "daem.toml", manifest)
			runMCPLock(t, a)
			paths, err := daempaths.Resolve(a.manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			watched := []string{live, paths.StatefilePath, paths.OwnershipRegistryPath}
			before := nativefixture.SnapshotRecoveryPaths(t, watched...)
			report := inventoryAt(t, a, []string{live}, "--target", "pi")
			requireInventory(t, report, managed, nil, []string{id})
			if row := report.Blocked[0]; row.Reason != "ownership_conflict" || !strings.Contains(row.Detail, b.manifestPath) {
				t.Fatalf("wrong ownership blocker: %+v", row)
			}

			run := func(code int, args ...string) string {
				t.Helper()
				return runMCPCLIExpect(t, code, operation, append(args, "--manifest", a.manifestPath, "--json")...)
			}
			for _, out := range []string{run(0, "status"), run(1, "apply", "--dry-run", "--manage-existing")} {
				plan := clijson.DecodePlan(t, []byte(out))
				if !plan.HasErrors || len(plan.Actions) != 1 || plan.Actions[0].Reason != "ownership_conflict" {
					t.Fatalf("expected hard ownership conflict: %s", out)
				}
			}
			if operation == "adopt" {
				run(1, "adopt", "mcp-server", "context7", "--yes")
			}
			run(1, "apply", "--yes", "--manage-existing")
			run(1, "apply", "--yes", "--ignore")
			if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
				t.Fatal("refused project operation changed the host, State or registry")
			}

			t.Setenv("PI_CODING_AGENT_DIR", shared)
			unit := []string{"mcp-server", "context7", "--target", "pi", "--scope", "global", "--manifest", b.manifestPath}
			runMCPCLIExpect(t, 0, "exclude global", append([]string{"unmanage"}, unit...)...)
			runMCPCLIExpect(t, 0, "release global", append([]string{"release", "--yes"}, unit...)...)
			if operation == "adopt" {
				// Pi can read the matching entry, but sharing the agent and
				// project roots still precludes adopting it.
				requireInventory(t, inventoryAt(t, a, []string{live}), nil, []string{id}, nil)
				run(1, "adopt", "mcp-server", "context7", "--yes")
				testkit.WriteFile(t, a.root, "prefs.toml", "model='local'\n")
				independent := strings.Replace(manifest, `["pi"]`, `["pi","codex"]`, 1) +
					"\n[[agent_config]]\nid='prefs'\ntargets=['codex']\npath='prefs.toml'\nsource='prefs.toml'\nownership='keys'\n"
				testkit.WriteFile(t, a.root, "daem.toml", independent)
				runMCPLock(t, a)
				requireInventory(t, inventoryAt(t, a, []string{live}), nil, []string{id}, nil)
			}
			t.Setenv("PI_CODING_AGENT_DIR", other)
			run(0, "apply", "--yes", "--manage-existing")
			run(0, "status", "--check")
		})
	}
}

func TestProjectAndGlobalMCPShareDisjointKeys(t *testing.T) {
	project, global := newMCPCLIProject(t), newMCPCLIProject(t)
	shared := filepath.Join(project.root, ".pi")
	t.Setenv("PI_CODING_AGENT_DIR", shared)
	testkit.WriteFile(t, global.root, "daem.toml", piMCPManifest("global"))
	runMCPLock(t, global)
	runMCPCLIExpect(t, 0, "install global", "apply", "--manifest", global.manifestPath, "--yes")

	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(project.root, "other-agent-root"))
	testkit.WriteFile(t, project.root, "daem.toml", strings.Replace(piMCPManifest("project"), "context7", "neighbor", 1))
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "add project key", "apply", "--manifest", project.manifestPath, "--yes")
	runMCPCLIExpect(t, 0, "check project key", "status", "--manifest", project.manifestPath, "--check")

	t.Setenv("PI_CODING_AGENT_DIR", shared)
	runMCPCLIExpect(t, 0, "check preserved global key", "status", "--manifest", global.manifestPath, "--check")
}

func TestProjectInstructionRespectsRegisteredOwner(t *testing.T) {
	for _, operation := range []string{"update", "drift", "remove", "adopt"} {
		t.Run(operation, func(t *testing.T) {
			a, b := newMCPCLIProject(t), newMCPCLIProject(t)
			live := filepath.Join(a.root, "AGENTS.md")
			other := filepath.Join(a.root, "other")
			t.Setenv("CODEX_HOME", other)
			const original = "common guide\n"
			testkit.WriteFile(t, a.root, "guide.md", original)
			testkit.WriteFile(t, a.root, "daem.toml", codexProjectHeader+codexProjectGuide)
			runMCPLock(t, a)
			recorded := operation != "adopt"
			if recorded {
				runMCPCLIExpect(t, 0, "install project", "apply", "--yes", "--manifest", a.manifestPath)
				if err := os.Remove(live); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("CODEX_HOME", a.root)
			content := original
			if operation == "drift" {
				content = "other workspace private text\n"
			}
			testkit.WriteFile(t, b.root, "guide.md", content)
			testkit.WriteFile(t, b.root, "daem.toml", codexProjectHeader+"[instructions.global]\nscope='global'\nsource='"+filepath.Join(b.root, "guide.md")+"'\n")
			runMCPLock(t, b)
			runMCPCLIExpect(t, 0, "register global", "apply", "--yes", "--manifest", b.manifestPath)
			t.Setenv("CODEX_HOME", other)
			switch operation {
			case "update":
				testkit.WriteFile(t, a.root, "guide.md", "edited project guide\n")
			case "remove":
				testkit.WriteFile(t, a.root, "daem.toml", codexProjectHeader)
			}
			runMCPLock(t, a)
			paths, err := daempaths.Resolve(a.manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			watched := []string{live, paths.StatefilePath, paths.OwnershipRegistryPath}
			before := nativefixture.SnapshotRecoveryPaths(t, watched...)
			diff := runMCPCLIExpect(t, 0, "compare", "status", "--diff", "--manifest", a.manifestPath)
			if strings.Contains(diff, "other workspace private text") {
				t.Errorf("disclosed competing installation: %s", diff)
			}
			report := inventoryAt(t, a, []string{live})
			if (len(report.Managed) == 1) != recorded || len(report.Unmanaged) != 0 || len(report.Blocked) != 1 || report.Blocked[0].Reason != "ownership_conflict" {
				t.Errorf("wrong inventory: %+v", report)
			}
			requirePlanReason(t, settingPlan(t, a, 1, "status", "--check"), "ownership_conflict")
			attempts := [][]string{{"--ignore"}, {"--manage-existing"}}
			if operation != "remove" {
				attempts = append(attempts, []string{"--only", "instruction/project", "--manage-existing"})
			}
			for _, options := range attempts {
				args := append([]string{"apply", "--yes", "--json", "--manifest", a.manifestPath}, options...)
				result := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 1, operation, args...)))
				if len(result.Actions) != 1 || result.Actions[0].Reason != "ownership_conflict" {
					t.Fatalf("expected hard ownership conflict, got %+v", result.Actions)
				}
			}
			if operation == "adopt" {
				runMCPCLIExpect(t, 1, "refuse named adoption", "adopt", "--json", "instruction", "project", "--yes", "--manifest", a.manifestPath)
			}
			if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
				t.Fatal("refusal changed host, State or registry")
			}
			switch operation {
			case "update", "drift":
				var remaining []string
				if operation == "drift" {
					remaining = []string{"projection/codex.project.mcp-server/search"}
					testkit.WriteFile(t, a.root, "daem.toml", codexProjectHeader+codexProjectGuide+"\n[[mcp_server]]\nname='search'\ntransport='stdio'\ncommand='echo'\n")
					runMCPLock(t, a)
				}
				runMCPCLIExpect(t, 0, "exclude project", "unmanage", "instruction", "project", "--manifest", a.manifestPath)
				preserved := []string{live, paths.OwnershipRegistryPath}
				owner := nativefixture.SnapshotRecoveryPaths(t, preserved...)
				if operation == "update" {
					runMCPCLIExpect(t, 0, "release project record", "release", "instruction", "project", "--yes", "--manifest", a.manifestPath)
				} else {
					runMCPCLIExpect(t, 0, "release and install server", "apply", "--yes", "--manifest", a.manifestPath)
					if !strings.Contains(string(testkit.ReadFile(t, filepath.Join(a.root, ".codex", "config.toml"))), "search") {
						t.Fatal("independent project change was not applied")
					}
				}
				if !maps.Equal(owner, nativefixture.SnapshotRecoveryPaths(t, preserved...)) {
					t.Fatal("local release changed the other workspace's installation or registration")
				}
				requireInventory(t, inventoryAt(t, a, []string{live}), remaining, nil, nil)
			case "adopt", "remove":
				t.Setenv("CODEX_HOME", a.root)
				runMCPCLIExpect(t, 0, "exclude global", "unmanage", "instruction", "global", "--manifest", b.manifestPath)
				runMCPCLIExpect(t, 0, "release global", "release", "instruction", "global", "--yes", "--manifest", b.manifestPath)
				t.Setenv("CODEX_HOME", other)
				if operation == "adopt" {
					runMCPCLIExpect(t, 0, "adopt after release", "adopt", "instruction", "project", "--yes", "--manifest", a.manifestPath)
				} else {
					runMCPCLIExpect(t, 0, "remove after release", "apply", "--yes", "--manifest", a.manifestPath)
				}
				runMCPCLIExpect(t, 0, "clean after release", "status", "--check", "--manifest", a.manifestPath)
			}
		})
	}
}
