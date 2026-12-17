package authoring

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/target"
)

const piManifestHeader = `version = 1
targets = ["pi"]
`

const piAdapterRecipe = `
[[extension]]
id = "adapter"
carrier = "pi-package"
targets = ["pi"]
scope = "global"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }
`

func piServerRecipe(name, scope string) string {
	return fmt.Sprintf(`
[[mcp_server]]
name = %q
scope = %q
transport = "stdio"
command = "node"
args = ["server.js"]
env = { TOKEN = { from_env = "DEMO_TOKEN" } }
`, name, scope)
}

func TestPiMCPAddMatchesHandwrittenLockAndKeepsExplicitPackage(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, pkg := range []string{"", strings.Replace(piAdapterRecipe, "^2.13.0", "3.0.0-rc.1", 1)} {
		original := piManifestHeader + pkg
		paths := policyWorkspace(t, original)
		options := ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: AuthoringModeWrite}
		for _, scope := range []string{"project", "global"} {
			req := AddMCPServerRequest{Name: "demo", Command: "node", Scope: scope, Args: []string{"server.js"}, Env: []MCPServerEnvAssignment{{Name: "TOKEN", FromEnv: "DEMO_TOKEN"}}}
			result, err := AddMCPServer(t.Context(), options, req)
			if err != nil {
				t.Fatal(err)
			}
			if !result.ManifestChanged() || result.ChangeKind != "append mcp_server resource" ||
				strings.Contains(result.ManifestBlock, "backend") || strings.Contains(result.ManifestBlock, "extension") ||
				strings.Count(result.ManifestBlock, "[[mcp_server]]") != 1 || !strings.HasPrefix(string(result.Content), original) ||
				result.Lockfile.Status() != LockfileStatusWritten {
				t.Fatalf("unexpected Pi add: %+v", result)
			}
			repeat, err := AddMCPServer(t.Context(), options, req)
			if err != nil || repeat.ManifestChanged() || repeat.Lockfile.Status() != LockfileStatusUnchanged || repeat.ManifestBlock != "" {
				t.Fatalf("repeat add: %+v, %v", repeat, err)
			}
		}
		want, err := BuildLockfileChange(t.Context(), LockfileChangeInput{Paths: paths, ManifestBytes: []byte(original + piServerRecipe("demo", "project") + piServerRecipe("demo", "global"))})
		if err != nil {
			t.Fatal(err)
		}
		if want.Status() != LockfileStatusUnchanged || bytes.Contains(want.Content(), []byte("mcp_provider_contribution")) {
			t.Fatalf("unexpected handwritten lock: %s", want.Content())
		}
		if pkg == "" {
			assertFileContent(t, paths.LockfilePath, string(mustReadTestFile(t, "../../realization/lockfile/testdata/pi-shared-v9.lock.toml")))
		}
		for _, scope := range []string{"project", "global"} {
			_, err := RemoveMCPServer(t.Context(), options, RemoveMCPServerRequest{Name: "demo", Scope: scope, Targets: []string{"pi"}})
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := string(mustReadTestFile(t, paths.ManifestPath)); strings.TrimRight(got, "\n") != strings.TrimRight(original, "\n") {
			t.Fatalf("removing the servers changed the package: %s", got)
		}
	}
}

func TestPiMCPInvalidAddLeavesBothFilesAlone(t *testing.T) {
	for _, test := range []struct{ name, existing string }{
		{"my.demo", ""},
		{"a_b", piServerRecipe("a-b", "global")},
		{"second", piServerRecipe("first", "project") + `backend = ""` + "\n"},
	} {
		original := piManifestHeader + test.existing
		paths := policyWorkspace(t, original)
		for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
			_, err := AddMCPServer(t.Context(), ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: mode}, AddMCPServerRequest{Name: test.name, Command: "node"})
			if err == nil {
				t.Fatalf("allowed invalid add: %s", test.name)
			}
			assertFileContent(t, paths.ManifestPath, original)
			assertPathMissing(t, paths.LockfilePath)
		}
	}
}

func TestPiMCPPolicyExcludesOldNameWithoutAffectingCodex(t *testing.T) {
	const codex = `
[[mcp_server]]
name = "my.demo"
targets = ["codex"]
scope = "project"
transport = "stdio"
command = "node"
`
	request := PolicyRequest{Operands: []string{"mcp-server", "my.demo"}, Scope: target.ScopeProject, Targets: []target.Target{target.TargetPi}}
	for _, recipe := range []string{"", piServerRecipe("my.demo", "project")} {
		manifest := piManifestHeader + recipe + codex
		paths := policyWorkspace(t, manifest)
		result := editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
		if !result.NeedsLock || !strings.HasPrefix(string(result.Content), manifest) || len(result.Changed) != 1 {
			t.Fatalf("unmanage: %+v", result)
		}
		assertPathMissing(t, paths.LockfilePath)
		wire := initialPolicyLock(t, paths)
		if !bytes.Contains(wire, []byte(`projection/codex.project.mcp-server/my.demo`)) || bytes.Contains(wire, []byte(`projection/pi.project.mcp-server/my.demo`)) {
			t.Fatalf("wrong binding survived: %s", wire)
		}
		rejectPolicyEdit(t, paths, Manage, request)
	}
	paths := policyWorkspace(t, piManifestHeader+piServerRecipe("my.demo", "project")+codex)
	_, err := RemoveMCPServer(t.Context(), ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: AuthoringModeWrite}, RemoveMCPServerRequest{Name: "my.demo", Scope: "project", Targets: []string{"pi"}})
	if err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, paths.ManifestPath, piManifestHeader+codex)
}

func TestPiMCPManageRejectsReturningNamespaceCollision(t *testing.T) {
	paths := policyWorkspace(t, piManifestHeader+piServerRecipe("a_b", "project")+piServerRecipe("a-b", "global"))
	req := PolicyRequest{Operands: []string{"mcp-server/a_b"}}
	editPolicy(t, paths, AuthoringModeWrite, Unmanage, req)
	initialPolicyLock(t, paths)
	rejectPolicyEdit(t, paths, Manage, req)
}

func TestPiMCPPackageExclusionKeepsActiveServers(t *testing.T) {
	manifest := piManifestHeader + piAdapterRecipe + piServerRecipe("demo", "project") + piServerRecipe("demo", "global")
	req := PolicyRequest{Operands: []string{"extension/adapter"}}
	for _, fixture := range []string{"missing", "current", "adapter"} {
		t.Run(fixture, func(t *testing.T) {
			paths := policyWorkspace(t, manifest)
			var prior []byte
			switch fixture {
			case "current":
				prior = initialPolicyLock(t, paths)
			case "adapter":
				prior = mustReadTestFile(t, "../../realization/lockfile/testdata/pi-adapter-v9.lock.toml")
				writeUnmanageFile(t, paths.LockfilePath, prior)
				_, err := EditManagement(t.Context(), ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: AuthoringModeDryRun}, Manage, req)
				if err == nil || !strings.Contains(err.Error(), "daem lock") || !strings.Contains(err.Error(), "file entries") || !strings.Contains(err.Error(), "explicit packages") {
					t.Fatalf("missing relock advice: %v", err)
				}
			}
			for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
				result := editPolicy(t, paths, mode, Unmanage, req)
				if result.NeedsLock != (fixture != "current") || len(result.Changed) != 1 || !strings.HasPrefix(string(result.Content), manifest) {
					t.Fatalf("unexpected package edit: %+v", result)
				}
				if mode == AuthoringModeDryRun {
					assertFileContent(t, paths.ManifestPath, manifest)
				}
				switch {
				case fixture == "missing":
					assertPathMissing(t, paths.LockfilePath)
				case mode == AuthoringModeDryRun || fixture == "adapter":
					assertFileContent(t, paths.LockfilePath, string(prior))
				default:
					before, err := lockfile.DecodePlan(t.Context(), prior)
					if err != nil {
						t.Fatal(err)
					}
					after, err := lockfile.Load(t.Context(), paths.LockfilePath)
					if err != nil || after.Locked.Len() != 2 {
						t.Fatalf("contracted lock: %v", err)
					}
					for _, server := range after.Locked.Subjects() {
						old, ok := before.Locked.Subject(server.SubjectID())
						if !ok || !server.Equal(old) {
							t.Fatal("server changed while excluding package")
						}
					}
				}
			}
			if fixture == "adapter" {
				next := initialPolicyLock(t, paths)
				if bytes.Contains(next, []byte("mcp_provider_contribution")) || bytes.Count(next, []byte(`codec_contract = "pi-shared-mcp-stdio-v1"`)) != 2 {
					t.Fatalf("relock kept historical references: %s", next)
				}
			}
		})
	}
}
