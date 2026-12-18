package cli_test

import (
	"maps"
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
