package authoring

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/declaration"
	"github.com/isty2e/daem/internal/effect/fileset"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/target"
	lockgenerate "github.com/isty2e/daem/internal/workflow/lock/generate"
	"github.com/isty2e/daem/test/testkit/metadatatx"
)

func policyWorkspace(t *testing.T, manifest string) daempaths.Paths {
	t.Helper()
	root := t.TempDir()
	configureUnmanageTestHomes(t, root)
	paths := unmanageTestPaths(t, root)
	writeUnmanageFile(t, paths.ManifestPath, []byte(manifest))
	return paths
}

func initialPolicyLock(t *testing.T, paths daempaths.Paths) []byte {
	t.Helper()
	change, err := BuildLockfileChange(t.Context(), LockfileChangeInput{
		Paths: paths, ManifestBytes: mustReadTestFile(t, paths.ManifestPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	writeUnmanageFile(t, paths.LockfilePath, change.Content())
	return change.Content()
}

func editPolicy(t *testing.T, paths daempaths.Paths, mode AuthoringMode, operation PolicyOperation, request PolicyRequest) PolicyResult {
	t.Helper()
	result, err := EditManagement(t.Context(), ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: mode}, operation, request)
	if err != nil {
		t.Fatalf("%s %v (%s): %v", operation, request.Operands, mode, err)
	}
	return result
}

func rejectPolicyEdit(t *testing.T, paths daempaths.Paths, operation PolicyOperation, request PolicyRequest) {
	t.Helper()
	manifest := mustReadTestFile(t, paths.ManifestPath)
	prior, readErr := os.ReadFile(paths.LockfilePath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatal(readErr)
	}
	for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
		result, err := EditManagement(t.Context(), ExecutionOptions{ManifestPath: paths.ManifestPath, Mode: mode}, operation, request)
		if err == nil || len(result.Changed) != 0 {
			t.Fatalf("accepted %s %v (%s): %+v", operation, request, mode, result)
		}
		assertFileContent(t, paths.ManifestPath, string(manifest))
		if readErr == nil {
			assertFileContent(t, paths.LockfilePath, string(prior))
		} else {
			assertPathMissing(t, paths.LockfilePath)
		}
	}
}

func TestPolicyEditSharedInstructionKeepsPinUntilLastUse(t *testing.T) {
	requireTestGit(t)
	repo := initTestGitRepository(t, t.TempDir())
	writeTestFile(t, repo, "project.md", "first")
	first := commitTestGitRepository(t, repo, "first")
	manifest := fmt.Sprintf(`version = 1
targets = ["codex", "pi"]
[instructions.project]
source = { git = %q, path = "project.md", ref = "main" }
`, repo)
	paths := policyWorkspace(t, manifest)
	original := initialPolicyLock(t, paths)
	writeTestFile(t, repo, "project.md", "second")
	second := commitTestGitRepository(t, repo, "second")
	writeTestFile(t, paths.ManifestRoot, "AGENTS.md", "local edits")
	for _, path := range []string{paths.StatefilePath, paths.OwnershipRegistryPath} {
		writeUnmanageFile(t, path, []byte("local records"))
	}

	pi := PolicyRequest{Operands: []string{"instruction", "project"}, Targets: []target.Target{target.TargetPi}}
	for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
		report := editPolicy(t, paths, mode, Unmanage, pi)
		if len(report.Changed) != 1 || report.Changed[0].Target() != target.TargetPi || len(report.Placements) != 1 ||
			len(report.Placements[0].Consumers) != 2 || !slices.Equal(report.Placements[0].Managed, []target.Target{target.TargetCodex}) {
			t.Fatalf("wrong shared placement: %+v", report)
		}
		if mode == AuthoringModeDryRun {
			assertFileContent(t, paths.ManifestPath, manifest)
			assertFileContent(t, paths.LockfilePath, string(original))
			if report.Lockfile != LockfileStatusWouldWrite {
				t.Fatal(report.Lockfile)
			}
		} else if report.Lockfile != LockfileStatusWritten {
			t.Fatal(report.Lockfile)
		}
	}
	checkChoice := func(request PolicyRequest, revision string, retained bool) {
		t.Helper()
		for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
			report := editPolicy(t, paths, mode, Manage, request)
			if len(report.Choices) != 1 || report.Choices[0].Retained != retained || string(report.Choices[0].Revision) != revision {
				t.Fatalf("wrong source decision for %s: %+v", mode, report)
			}
		}
	}
	checkChoice(pi, first, true)
	assertFileContent(t, paths.LockfilePath, string(original))
	all := PolicyRequest{Operands: []string{"instruction/project"}}
	if report := editPolicy(t, paths, AuthoringModeWrite, Unmanage, all); len(report.Changed) != 2 {
		t.Fatalf("one shared destination: %+v", report)
	}
	checkChoice(all, second, false)
	current, err := lockfile.Load(t.Context(), paths.LockfilePath)
	if err != nil {
		t.Fatal(err)
	}
	id := readPolicy(t, manifest).environment.RecipeUnits()[0].Resource()
	row, _ := current.Locked.ExactSupplySubject(id)
	if pin, ok := row.ExactSupply(); !ok || string(pin.ResolvedRef()) != second {
		t.Fatal("write did not select the new commit")
	}
	assertFileContent(t, filepath.Join(paths.ManifestRoot, "AGENTS.md"), "local edits")
	for _, path := range []string{paths.StatefilePath, paths.OwnershipRegistryPath} {
		assertFileContent(t, path, "local records")
	}
}

func TestPolicyEditOfflineGroupAndAtomicReturn(t *testing.T) {
	const manifest = `version = 1
targets = ["codex"]
[[skill_group]]
source = { path = "skills", mode = "vendor" }
include = ["glob:*"]
[instructions.project]
source = "unrelated.md"
`
	paths := policyWorkspace(t, manifest)
	skill := func(name string) {
		writeTestFile(t, paths.ManifestRoot, "skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: Local.\n---\n")
	}
	skill("oracle")
	skill("lint")
	writeTestFile(t, paths.ManifestRoot, "unrelated.md", "unrelated")
	original := initialPolicyLock(t, paths)
	if err := os.Rename(filepath.Join(paths.ManifestRoot, "skills"), filepath.Join(paths.ManifestRoot, "offline")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(paths.ManifestRoot, "unrelated.md")); err != nil {
		t.Fatal(err)
	}

	rejectPolicyEdit(t, paths, Unmanage, PolicyRequest{Operands: []string{"skill", "lint", "unknown"}})
	request := PolicyRequest{Operands: []string{"skill", "oracle", "lint", "oracle"}}
	report := editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	if len(report.Changed) != 2 || len(report.SelectorMembers) != 2 || report.Lockfile != LockfileStatusWritten || report.NeedsLock {
		t.Fatalf("offline edit: %+v", report)
	}
	contracted, err := lockfile.Load(t.Context(), paths.LockfilePath)
	if err != nil || len(contracted.Locked.InactiveSkills()) != 2 {
		t.Fatalf("lost group membership: %v", err)
	}
	skill("oracle")
	rejectPolicyEdit(t, paths, Manage, request)
	skill("lint")
	skill("new")
	editPolicy(t, paths, AuthoringModeWrite, Manage, request)
	assertFileContent(t, paths.LockfilePath, string(original))
	assertPathMissing(t, paths.StatefilePath)

	if result := editPolicy(t, paths, AuthoringModeWrite, Manage, request); len(result.Choices) != 0 || len(result.Changed) != 0 {
		t.Fatalf("repeat reported a new selection: %+v", result)
	}

	// A direct recipe was added, but the group's declaration still matches.
	writeUnmanageFile(t, paths.ManifestPath, []byte(manifest+"\n[[skill]]\nname = 'extra'\nsource = { path = 'elsewhere', mode = 'vendor' }\n"))
	stale := editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	if !stale.NeedsLock || len(stale.SelectorMembers) != 2 || len(stale.Changed) != 2 {
		t.Fatalf("lost qualified membership: %+v", stale)
	}
	assertFileContent(t, paths.LockfilePath, string(original))
}

func TestPolicyEditMissingRecipeAndStaleLock(t *testing.T) {
	const manifest = "version = 1\ntargets = ['codex']\n"
	paths := policyWorkspace(t, manifest)
	request := PolicyRequest{Operands: []string{"skill/team/name%25"}}
	rejectPolicyEdit(t, paths, Unmanage, request)
	request.Scope, request.Targets = target.ScopeProject, []target.Target{target.TargetCodex}
	report := editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	if !report.NeedsLock || report.Lockfile != LockfileStatusUnchanged || len(report.Changed) != 1 || report.Changed[0].Resource().Name() != "team/name%25" {
		t.Fatalf("missing lock: %+v", report)
	}
	assertPathMissing(t, paths.LockfilePath)
	excluded := mustReadTestFile(t, paths.ManifestPath)
	again := editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	if len(again.Changed) != 0 || !again.NeedsLock {
		t.Fatal(again)
	}
	assertFileContent(t, paths.ManifestPath, string(excluded))

	other := policyWorkspace(t, unmanageManifest("context7@official", target.ScopeProject))
	stale := initialPolicyLock(t, other)
	writeUnmanageFile(t, other.ManifestPath, []byte(manifest))
	report = editPolicy(t, other, AuthoringModeWrite, Unmanage, request)
	if !report.NeedsLock {
		t.Fatalf("relabelled an unrelated stale lock: %+v", report)
	}
	assertFileContent(t, other.LockfilePath, string(stale))

	empty := policyWorkspace(t, manifest)
	initialPolicyLock(t, empty)
	editPolicy(t, empty, AuthoringModeWrite, Unmanage, request)
	rejectPolicyEdit(t, empty, Manage, request)
}

func TestPolicyEditKeyAndWholeConfiguration(t *testing.T) {
	paths := policyWorkspace(t, `version = 1
targets = ["codex"]
[[agent_config]]
id = "prefs"
path = "config.toml"
source = "prefs.toml"
`)
	writeTestFile(t, paths.ManifestRoot, "prefs.toml", "model = 'mini'\nother = true\n")
	original := initialPolicyLock(t, paths)
	whole := PolicyRequest{Operands: []string{"agent-config", "prefs"}}
	key := whole
	pointer := "/model"
	key.Key = &pointer
	root := ""
	rejectPolicyEdit(t, paths, Unmanage, PolicyRequest{Operands: whole.Operands, Key: &root})
	if err := os.Rename(filepath.Join(paths.ManifestRoot, "prefs.toml"), filepath.Join(paths.ManifestRoot, "offline")); err != nil {
		t.Fatal(err)
	}
	editPolicy(t, paths, AuthoringModeWrite, Unmanage, key)
	editPolicy(t, paths, AuthoringModeWrite, Unmanage, whole)
	rejectPolicyEdit(t, paths, Manage, whole)
	if err := os.Rename(filepath.Join(paths.ManifestRoot, "offline"), filepath.Join(paths.ManifestRoot, "prefs.toml")); err != nil {
		t.Fatal(err)
	}
	rejectPolicyEdit(t, paths, Manage, key)
	editPolicy(t, paths, AuthoringModeWrite, Manage, whole)
	requirePolicy(t, readPolicy(t, string(mustReadTestFile(t, paths.ManifestPath))), policyUnits(t, declaration.Unmanaged{
		Resources: []string{"agent-config/prefs"}, Targets: []string{"codex"}, Scope: "project", Keys: []string{pointer},
	}))
	writeTestFile(t, paths.ManifestRoot, "prefs.toml", "other = true\n")
	rejectPolicyEdit(t, paths, Manage, key)
	writeTestFile(t, paths.ManifestRoot, "prefs.toml", "model = 'mini'\nother = true\n")
	editPolicy(t, paths, AuthoringModeWrite, Manage, key)
	assertFileContent(t, paths.LockfilePath, string(original))

	editPolicy(t, paths, AuthoringModeWrite, Unmanage, key)
	writeTestFile(t, paths.ManifestRoot, "prefs.toml", "model = 'large'\nother = true\n")
	result := editPolicy(t, paths, AuthoringModeDryRun, Manage, key)
	if len(result.Choices) != 1 || result.Choices[0].Retained {
		t.Fatalf("changed working source reported as retained: %+v", result)
	}
}

func TestPolicyEditExtensionLeavesLocalAuthorityAlone(t *testing.T) {
	manifest := unmanageManifest("context7@official", target.ScopeProject)
	paths := policyWorkspace(t, manifest)
	original := initialPolicyLock(t, paths)
	writeUnmanageFile(t, paths.CarrierClaimRegistryPath, []byte("claim"))
	request := PolicyRequest{Operands: []string{"extension/context7"}}
	editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	current, err := lockfile.Load(t.Context(), paths.LockfilePath)
	if err != nil || current.Locked.Len() != 0 {
		t.Fatalf("failed to withdraw extension: %v", err)
	}
	editPolicy(t, paths, AuthoringModeWrite, Manage, request)
	assertFileContent(t, paths.LockfilePath, string(original))
	assertFileContent(t, paths.CarrierClaimRegistryPath, "claim")
	assertPathMissing(t, paths.StatefilePath)
}

func TestPolicyEditProtectsSurvivingPiBinding(t *testing.T) {
	project := piProviderExtensionBlock("local", "project", "npm:pi-mcp-adapter@^2.13.0")
	request := PolicyRequest{Operands: []string{"extension/local"}}
	t.Run("required provider", func(t *testing.T) {
		paths := policyWorkspace(t, string(legacyPiProviderManifest(project).Content))
		rejectPolicyEdit(t, paths, Unmanage, request)
		initialPolicyLock(t, paths)
		rejectPolicyEdit(t, paths, Unmanage, request)

		editPolicy(t, paths, AuthoringModeWrite, Unmanage, PolicyRequest{Operands: []string{"mcp-server/retained"}})
		editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)
	})
	t.Run("changing providers needs a new lock", func(t *testing.T) {
		global := piProviderExtensionBlock("fallback", "global", "npm:pi-mcp-adapter@2.15.0")
		paths := policyWorkspace(t, string(legacyPiProviderManifest(project+"\n"+global).Content))
		prior := initialPolicyLock(t, paths)
		for _, mode := range []AuthoringMode{AuthoringModeDryRun, AuthoringModeWrite} {
			result := editPolicy(t, paths, mode, Unmanage, request)
			if !result.NeedsLock || result.Lockfile != LockfileStatusUnchanged || len(result.Changed) != 1 {
				t.Fatalf("unexpected provider selection: %+v", result)
			}
			assertFileContent(t, paths.LockfilePath, string(prior))
		}
	})
}

func TestPolicyEditKeepsActiveContributionsAndDependencies(t *testing.T) {
	paths := policyWorkspace(t, `version = 1
targets = ["codex", "claude-code"]
[hook_asset.guard]
source = "guard.sh"
kind = "file"
scope = "project"
executable = true
[[hook]]
name = "guard"
event = "PreToolUse"
command = "{hook_file:guard} --check"
timeout = 10
targets = ["codex", "claude-code"]
[[mcp_server]]
name = "context7"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "npx"
args = ["-y", "@upstash/context7-mcp"]
`)
	writeTestFile(t, paths.ManifestRoot, "guard.sh", "exit 0\n")
	original := initialPolicyLock(t, paths)
	asset := PolicyRequest{Operands: []string{"hook_asset/guard"}}
	codex := PolicyRequest{Operands: []string{"hook/guard"}, Targets: []target.Target{target.TargetCodex}}
	claude := PolicyRequest{Operands: []string{"hook/guard"}, Targets: []target.Target{target.TargetClaudeCode}}
	server := PolicyRequest{Operands: []string{"mcp-server/context7"}}
	check := func(operation PolicyOperation, request PolicyRequest) {
		t.Helper()
		report := editPolicy(t, paths, AuthoringModeWrite, operation, request)
		if len(report.Changed) != 1 || report.NeedsLock {
			t.Fatalf("incomplete edit: %+v", report)
		}
		generation := authoringLockInput(paths)
		generation.Environment = readPolicy(t, string(mustReadTestFile(t, paths.ManifestPath))).environment
		expected, err := lockgenerate.Build(t.Context(), generation)
		if err != nil {
			t.Fatal(err)
		}
		assertFileContent(t, paths.LockfilePath, string(expected.Content()))
	}
	check(Unmanage, codex)
	rejectPolicyEdit(t, paths, Unmanage, asset)
	check(Unmanage, server)
	check(Unmanage, claude)
	check(Unmanage, asset)
	rejectPolicyEdit(t, paths, Manage, codex)
	check(Manage, asset)
	check(Manage, codex)
	check(Manage, claude)
	check(Manage, server)
	assertFileContent(t, paths.LockfilePath, string(original))

	if err := os.Remove(paths.LockfilePath); err != nil {
		t.Fatal(err)
	}
	rejectPolicyEdit(t, paths, Unmanage, asset)
}

func TestPolicyEditRejectsAmbiguousOrOverlappingDestinations(t *testing.T) {
	request := PolicyRequest{Operands: []string{"instruction/project"}}
	paths := policyWorkspace(t, "version = 1\ntargets = ['codex', 'claude-code']\n[instructions.project]\nsource = 'notes.md'\n")
	rejectPolicyEdit(t, paths, Unmanage, request)
	request.Targets = []target.Target{target.TargetCodex}
	editPolicy(t, paths, AuthoringModeWrite, Unmanage, request)

	alias := policyWorkspace(t, "version = 1\ntargets = ['codex']\n[instructions.project]\nsource = 'daem.toml'\n")
	rejectPolicyEdit(t, alias, Unmanage, request)
}

func TestPolicyEditRefusesRecoveryOverLocalState(t *testing.T) {
	manifest := unmanageManifest("context7@official", target.ScopeProject)
	paths := policyWorkspace(t, manifest)
	writeUnmanageFile(t, paths.StatefilePath, []byte("current state"))
	if err := os.Symlink(paths.StatefilePath, paths.LockfilePath); err != nil {
		t.Fatal(err)
	}
	metadatatx.WritePrefix(t, paths.StateDir, []metadatatx.Write{
		{Path: paths.StatefilePath, Before: &metadatatx.Image{Content: []byte("current state"), Mode: 0o600}, After: []byte("replacement")},
		{Path: paths.ManifestPath, Before: &metadatatx.Image{Content: []byte(manifest), Mode: 0o600}, After: []byte("pending")},
	}, 1)
	rejectPolicyEdit(t, paths, Unmanage, PolicyRequest{Operands: []string{"extension/context7"}})
	marker, err := fileset.FileSetAuthorityPath(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	assertPathExists(t, marker)
}

func TestPolicyEditRefusesCombinedTransaction(t *testing.T) {
	manifest := unmanageManifest("context7@official", target.ScopeProject)
	paths := policyWorkspace(t, manifest)
	prior := initialPolicyLock(t, paths)
	metadatatx.WritePrefix(t, paths.StateDir, []metadatatx.Write{
		{Path: paths.ManifestPath, Before: &metadatatx.Image{Content: []byte(manifest), Mode: 0o600}, After: []byte("withdrawn")},
		{Path: paths.LockfilePath, Before: &metadatatx.Image{Content: prior, Mode: 0o600}, Retain: true},
		{Path: paths.StatefilePath, Retain: true},
		{Path: paths.CarrierClaimRegistryPath, Retain: true},
	}, 0)
	rejectPolicyEdit(t, paths, Unmanage, PolicyRequest{Operands: []string{"extension/context7"}})
	marker, err := fileset.FileSetAuthorityPath(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	assertPathExists(t, marker)
}
