package cli_test

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestRunAddPiMCPServerDryRunJSONShowsDeclarationWithoutProbing(t *testing.T) {
	project := newMCPCLIProject(t)
	log := installPiVersionFixture(t, project.root, "0.85.1")
	original := "version = 1\ntargets = [\"pi\"]\n"
	testkit.WriteFile(t, project.root, "daem.toml", original)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"add", "mcp-server", "context7", "node",
		"--manifest", project.manifestPath,
		"--target", "pi",
		"--scope", "project",
		"--arg", "server.js",
		"--dry-run",
		"--json",
	}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q, stdout = %q", exitCode, stderr.String(), stdout.String())
	}

	payload := clijson.DecodeManifestAuthoring(t, stdout.Bytes())
	if payload.Lockfile == nil ||
		payload.Lockfile.Path != project.lockfilePath ||
		payload.Lockfile.Status != "would_write" {
		t.Fatalf("Lockfile = %#v, want paired prospective lock", payload.Lockfile)
	}
	if len(payload.Changes) != 1 {
		t.Fatalf("Changes = %#v, want one atomic authoring change", payload.Changes)
	}
	change := payload.Changes[0]
	for _, want := range []string{
		"append mcp_server resource",
		"[[mcp_server]]",
		`name = "context7"`,
		`scope = "project"`,
	} {
		if !strings.Contains(change.ChangeKind+"\n"+change.ManifestBlock, want) {
			t.Fatalf("change = %#v, want %q", change, want)
		}
	}
	if strings.Contains(change.ManifestBlock, "backend") || strings.Contains(change.ManifestBlock, "[[extension]]") {
		t.Fatal("add selected a reader or added a package")
	}
	testkit.AssertPathMissing(t, log)
	testkit.AssertFileContent(t, project.manifestPath, original)
	testkit.AssertPathMissing(t, project.lockfilePath)
	testkit.AssertPathMissing(t, filepath.Join(project.root, aggregate.PiProjectMCPConfigPath))
}

func TestPiMCPAddAndHandwrittenLocksAgree(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		for _, peer := range []string{
			"", piAuthoringPeer, recordedAdapterRecipe + piAuthoringPeer,
			strings.Replace(recordedAdapterRecipe, `scope = "project"`, `scope = "global"`, 1),
		} {
			name := fmt.Sprintf("%s/peer=%t/package=%t", scope, strings.Contains(peer, "[[mcp_server]]"), strings.Contains(peer, "[[extension]]"))
			t.Run(name, func(t *testing.T) {
				project := newMCPCLIProject(t)
				t.Setenv("PATH", t.TempDir())
				const header = "version = 1\ntargets = [\"pi\"]\n"
				testkit.WriteFile(t, project.root, "daem.toml", header+peer)
				add := []string{"add", "mcp-server", "context7", "node", "--arg", "server.js", "--env-from", "TOKEN=SOURCE_TOKEN", "--manifest", project.manifestPath, "--target", "pi", "--scope", scope, "--json"}
				result := clijson.DecodeManifestAuthoring(t, []byte(runMCPCLIExpect(t, 0, "write server only", add...)))
				if result.ResourceCount != 1 || result.ChangeCount != 1 || len(result.Changes) != 1 ||
					result.Changes[0].ManifestBlock == "" || result.Lockfile == nil || result.Lockfile.Status != "written" {
					t.Fatalf("unexpected add: %+v", result)
				}
				text := string(testkit.ReadFile(t, project.manifestPath))
				if strings.Contains(text, "backend") || strings.Count(text, "[[extension]]") != strings.Count(peer, "[[extension]]") || !strings.Contains(text, result.Changes[0].ManifestBlock) {
					t.Fatalf("unexpected manifest: %s", text)
				}
				manifest, err := declarationmanifest.Decode([]byte(text))
				if err != nil {
					t.Fatal(err)
				}
				for _, server := range manifest.MCPServers() {
					if server.ID().Name() == "context7" {
						testkit.AssertSingleMCPStdioBinding(t, server, "context7", target.TargetPi, target.Scope(scope), "node", []string{"server.js"})
					}
				}
				lock := string(testkit.ReadFile(t, project.lockfilePath))
				if strings.Contains(lock, "mcp_provider_contribution") || strings.Contains(lock, "mcp-client") || strings.Count(lock, `codec_contract = "`+piMCPWireContract+`"`) != 1+strings.Count(peer, "[[mcp_server]]") {
					t.Fatalf("unexpected server lock: %s", lock)
				}
				repeat := clijson.DecodeManifestAuthoring(t, []byte(runMCPCLIExpect(t, 0, "repeat add", add...)))
				if repeat.ChangeCount != 0 || repeat.ResourceCount != 1 || repeat.Changes == nil || len(repeat.Changes) != 0 ||
					len(repeat.Unchanged) != 1 || repeat.Lockfile == nil || repeat.Lockfile.Status != "unchanged" {
					t.Fatalf("repeat add: %+v", repeat)
				}
				testkit.AssertFileContent(t, project.manifestPath, text)
				testkit.AssertFileContent(t, project.lockfilePath, lock)
				testkit.WriteFile(t, project.root, "daem.toml", header+peer+strings.TrimPrefix(piMCPManifest(scope), header))
				runMCPLock(t, project)
				testkit.AssertFileContent(t, project.lockfilePath, lock)
				testkit.AssertPathMissing(t, filepath.Join(project.root, aggregate.PiProjectMCPConfigPath))
			})
		}
	}
}

func TestRunRemovePiMCPServerRetainsExplicitPackage(t *testing.T) {
	project := newMCPCLIProject(t)
	testkit.WriteFile(t, project.root, "daem.toml", piMCPPairedManifest()+`
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
`)
	runMCPLock(t, project)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"remove", "mcp-server", "context7",
		"--manifest", project.manifestPath,
		"--target", "pi",
		"--scope", "project",
	}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q, stdout = %q", exitCode, stderr.String(), stdout.String())
	}
	manifest := string(testkit.ReadFile(t, project.manifestPath))
	if strings.Contains(manifest, "[[mcp_server]]") ||
		!strings.Contains(manifest, "[[extension]]") ||
		!strings.Contains(manifest, `id = "pi-mcp-adapter-project"`) {
		t.Fatalf("manifest = %q, want package retained and MCP binding removed", manifest)
	}
	locked, err := lockfile.Load(t.Context(), project.lockfilePath)
	if err != nil {
		t.Fatalf("lockfile.Load returned error: %v", err)
	}
	for _, subject := range locked.Locked.Subjects() {
		if subject.EntityID().Name() == "context7" ||
			subject.MCPEnvironmentSources() != nil {
			t.Fatalf("locked subject = %#v, want no MCP binding after remove", subject)
		}
	}
	if !lockedEntitySubjectPresent(
		locked.Locked.Subjects(),
		"pi-mcp-adapter-project",
		topology.SubjectHostRelation,
	) {
		t.Fatalf("locked subjects = %#v, want retained package host relation", locked.Locked.Subjects())
	}
}

func TestRunAddPiMCPServerLeavesPairedFilesUnchangedWhenProspectiveLockFails(t *testing.T) {
	project := newMCPCLIProject(t)
	original := `version = 1
targets = ["pi"]

[[skill]]
name = "missing-skill"
source = { path = "skills/missing-skill", mode = "vendor" }
targets = ["pi"]
`
	testkit.WriteFile(t, project.root, "daem.toml", original)
	testkit.WriteFile(t, project.root, "daem.lock.toml", "lock stays\n")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"add", "mcp-server", "context7", "node",
		"--manifest", project.manifestPath,
		"--target", "pi",
		"--scope", "project",
		"--arg", "server.js",
	}, &stdout, &stderr)
	if exitCode == 0 ||
		!strings.Contains(stderr.String(), "add failed: read lockfile:") {
		t.Fatalf("exitCode = %d, stderr = %q, stdout = %q, want prospective lock failure", exitCode, stderr.String(), stdout.String())
	}
	testkit.AssertFileContent(t, project.manifestPath, original)
	testkit.AssertFileContent(t, project.lockfilePath, "lock stays\n")
	testkit.AssertPathMissing(t, testkit.AuthoringTransactionDir(filepath.Join(project.root, ".daem")))
}

func lockedEntitySubjectPresent(
	subjects []lock.LockedSubjectContract,
	entityName string,
	kind topology.SubjectKind,
) bool {
	for _, subject := range subjects {
		if subject.EntityID().Name() == entityName &&
			subject.SubjectID().Kind() == kind {
			return true
		}
	}
	return false
}

func piMCPPairedManifest() string {
	return `version = 1
targets = ["pi"]

[[extension]]
id = "pi-mcp-adapter-project"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }
`
}

const piAuthoringPeer = `
[[mcp_server]]
name = "retained"
scope = "project"
transport = "stdio"
command = "node"
`

func TestMCPAuthoringRejectsRemovedBackendByPresence(t *testing.T) {
	for _, test := range []struct {
		target, value string
		excluded      bool
	}{
		{"pi", "", false}, {"pi", "native", false}, {"pi", "shared", false}, {"pi", "adapter", true}, {"pi", "", true}, {"opencode", "", false}, {"opencode", "private-canary", true},
	} {
		t.Run(fmt.Sprintf("%s/%s/excluded=%t", test.target, test.value, test.excluded), func(t *testing.T) {
			p := newMCPCLIProject(t)
			base := strings.ReplaceAll(piMCPManifest("project"), `"pi"`, fmt.Sprintf("%q", test.target))
			t.Setenv("PATH", t.TempDir())
			if test.target == "pi" {
				base += recordedAdapterRecipe
			} else {
				base, _, _ = strings.Cut(base, "env = ")
			}
			if test.excluded {
				base += fmt.Sprintf("\n[[unmanaged]]\nresources=[\"mcp-server/context7\"]\ntargets=[%q]\nscope=\"project\"\n", test.target)
			}
			testkit.WriteFile(t, p.root, "daem.toml", base)
			runMCPLock(t, p)
			lock := string(testkit.ReadFile(t, p.lockfilePath))
			text := strings.Replace(base, `transport = "stdio"`, fmt.Sprintf("backend = %q\ntransport = \"stdio\"", test.value), 1)
			testkit.WriteFile(t, p.root, "daem.toml", text)
			for _, args := range [][]string{{"lock"}, {"remove", "mcp-server", "context7", "--target", test.target, "--scope", "project"}, {"apply", "--yes"}} {
				code, out, errOut := testkit.RunCapturedCLI(append(args, "--manifest", p.manifestPath)...)
				message := strings.ToLower(out + errOut)
				if code == 0 || !strings.Contains(message, "backend") || !strings.Contains(message, "lock") ||
					(!strings.Contains(message, "remove") && !strings.Contains(message, "delete")) || strings.Contains(message, "private-canary") {
					t.Fatalf("%v: missing safe migration guidance: %d %s", args, code, message)
				}
				testkit.AssertFileContent(t, p.manifestPath, text)
				testkit.AssertFileContent(t, p.lockfilePath, lock)
				testkit.AssertPathMissing(t, filepath.Join(p.root, ".daem/state.json"))
			}
		})
	}
}

func TestPiMCPAuthoringChecksActiveNamespaceBeforeEditing(t *testing.T) {
	for _, name := range []string{"my.demo", "a_b"} {
		t.Run(name, func(t *testing.T) {
			p := newMCPCLIProject(t)
			base := strings.Replace(piMCPManifest("global"), "context7", "a-b", 1)
			testkit.WriteFile(t, p.root, "daem.toml", base)
			add := []string{"add", "mcp-server", name, "node", "--target", "pi", "--scope", "project", "--manifest", p.manifestPath}
			if code, out, errOut := runMCPCLI(t, add...); code == 0 {
				t.Fatalf("invalid lockless add succeeded: %s %s", out, errOut)
			}
			testkit.AssertPathMissing(t, p.lockfilePath)
			testkit.AssertFileContent(t, p.manifestPath, base)
			recipe := strings.Replace(piAuthoringPeer, "retained", name, 1)
			text := base + recipe
			if name == "my.demo" {
				text += strings.Replace(recipe, `scope = "project"`, "targets = [\"codex\"]\nscope = \"project\"", 1)
			}
			testkit.WriteFile(t, p.root, "daem.toml", text)
			unit := []string{"mcp-server", name, "--manifest", p.manifestPath, "--scope", "project", "--target", "pi"}
			runMCPCLIExpect(t, 0, "exclude only the old Pi binding", append([]string{"unmanage"}, unit...)...)
			excluded := string(testkit.ReadFile(t, p.manifestPath))
			if strings.Count(excluded, "[[mcp_server]]") != strings.Count(text, "[[mcp_server]]") {
				t.Fatalf("lost recipe: %s", excluded)
			}
			runMCPLock(t, p)
			lock := string(testkit.ReadFile(t, p.lockfilePath))
			if strings.Contains(lock, "pi.project.mcp-server/"+name) || !strings.Contains(lock, "pi.global.mcp-server/a-b") || (name == "my.demo" && !strings.Contains(lock, "codex.project.mcp-server/my.demo")) {
				t.Fatalf("incorrect active binding set: %s", lock)
			}
			if code, out, errOut := runMCPCLI(t, append([]string{"manage"}, unit...)...); code == 0 {
				t.Fatalf("reactivation succeeded: %s %s", out, errOut)
			}
			testkit.AssertFileContent(t, p.manifestPath, excluded)
			testkit.AssertFileContent(t, p.lockfilePath, lock)
		})
	}
}
