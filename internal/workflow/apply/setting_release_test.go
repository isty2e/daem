package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	lockgenerate "github.com/isty2e/daem/internal/workflow/lock/generate"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
)

func managedPiServerPair(t *testing.T) (string, daempaths.Paths) {
	t.Helper()
	root, manifest := writePiProviderMCPFixtureWithServers(t, `
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]

[[mcp_server]]
name = "other"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "other"
`)
	t.Setenv("HOME", filepath.Join(root, "home"))
	applyInitialPiProviderMCP(t, root, manifest)
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return root, paths
}

func TestReleasePiMCPSettingKeepsSiblingAndProvider(t *testing.T) {
	root, paths := managedPiServerPair(t)
	manifest := paths.ManifestPath
	before := loadApplyStatefile(t, paths.StatefilePath)
	subject, err := topologymcp.ProjectionSubject(target.TargetPi, target.ScopeProject, "context7")
	if err != nil {
		t.Fatal(err)
	}
	want, err := before.WithoutManagedProjections([]topology.SubjectID{subject})
	if err != nil || len(want.ManagedCarrierClaims()) != 1 || len(want.ManagedAggregates()) != 1 {
		t.Fatalf("expected a surviving provider and sibling: %v", err)
	}
	path := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	input := settingReleaseInput(t, paths, entity.KindMCPServer, "context7", target.TargetPi, target.ScopeProject, "")
	result := applyPaths(t, input)
	if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 || result.PathReleases[0].Subject() != subject {
		t.Fatal("expected one settled MCP release")
	}
	if !want.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("release changed the sibling or provider")
	}
	assertApplyFileContent(t, path, string(original))
	if retry := applyPaths(t, input); retry.ActionCount != 0 {
		t.Fatalf("repeat release: %d actions", retry.ActionCount)
	}

	relockPaths(t, paths)
	ordinary := CommandInput{ManifestPath: manifest}
	preview, err := PlanDryRun(t.Context(), ordinary)
	if err != nil {
		t.Fatal(err)
	}
	defer preview.Close()
	if decision := requireApplyMCPAggregateDecision(t, preview.Reconciliation, "context7"); decision.Reason() != reconcile.ReasonUnmanagedOutputExists {
		t.Fatalf("re-entry without consent: %s", decision.Reason())
	}
	ordinary.ManageUnmanagedMatches = true
	applyPaths(t, ordinary)
	assertApplyFileContent(t, path, string(original))
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("explicit adoption did not restore the binding independently")
	}
}

func TestReleaseGlobalMCPSettingKeepsProjectAndUpdatesSibling(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const manifest = `version=1
targets=["codex"]

[[mcp_server]]
name="shared"
scope="project"
transport="stdio"
command="project"

[[mcp_server]]
name="shared"
scope="global"
transport="stdio"
command="first"

[[mcp_server]]
name="other"
scope="global"
transport="stdio"
command="second"
`
	writeApplyFile(t, paths.ManifestPath, manifest)
	relockPaths(t, paths)
	ordinary := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, ordinary)
	before := loadApplyStatefile(t, paths.StatefilePath)
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.Claims()) != 2 || len(before.ManagedAggregates()) != 3 {
		t.Fatalf("initial project and global settings: claims=%d, err=%v", len(registry.Claims()), err)
	}
	global, err := topologymcp.ProjectionSubject(target.TargetCodex, target.ScopeGlobal, "shared")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, path, strings.Replace(string(content), "first", "local-edit", 1))
	writeApplyFile(t, paths.ManifestPath, strings.Replace(manifest, "second", "second-v2", 1))

	input := settingReleaseInput(t, paths, entity.KindMCPServer, "shared", target.TargetCodex, target.ScopeGlobal, "")
	result := applyPaths(t, input)
	if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 || result.PathReleases[0].Subject() != global {
		t.Fatal("expected only the global setting to be released")
	}
	after := loadApplyStatefile(t, paths.StatefilePath)
	registry, err = store.Load(t.Context())
	if err != nil || len(registry.Claims()) != 1 || len(after.ManagedAggregates()) != 2 {
		t.Fatalf("expected only the sibling global claim: %v", err)
	}
	for _, state := range after.ManagedAggregates() {
		if state.Subject() == global || (state.Contribution().Scope() == target.ScopeGlobal && registry.Claims()[0].Address().Footprint() != state.Contribution().Footprint()) {
			t.Fatalf("wrong retained MCP setting or claim: %s", state.Subject())
		}
	}
	content, err = os.ReadFile(path)
	if err != nil || !strings.Contains(string(content), "local-edit") || !strings.Contains(string(content), "second-v2") {
		t.Fatalf("released entry or sibling update lost: %s, %v", content, err)
	}

	relockPaths(t, paths)
	requirePathLockRefusal(t, input)
	ordinary.ManageUnmanagedMatches = true
	preview, err := PlanDryRun(t.Context(), ordinary)
	if err != nil {
		t.Fatal(err)
	}
	defer preview.Close()
	for _, decision := range preview.Reconciliation.Decisions() {
		if part, ok := decision.Aggregate(); ok && part.Subject() == global && part.Reason() == reconcile.ReasonUnmanagedOutputExists {
			return
		}
	}
	t.Fatal("changed entry could be enrolled on re-entry")
}

func TestReleaseSettingKeepsNativeBindingThroughSiblingEdit(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			manifest := fmt.Sprintf(`version=1
targets=['codex']
[[mcp_server]]
name='single'
scope='%[1]s'
transport='stdio'
command='existing-server'
[[agent_config]]
id='preferences'
scope='%[1]s'
path='config.toml'
source='%[2]s'
ownership='keys'
`, scope, source)
			writeApplyFile(t, paths.ManifestPath, manifest)
			relockPaths(t, paths)
			ordinary := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, ordinary)
			store, err := ownershipstore.New(paths.OwnershipRegistryPath)
			if err != nil {
				t.Fatal(err)
			}
			before, err := store.Load(t.Context())
			if err != nil || len(before.DocumentBindings()) != 1 {
				t.Fatalf("initial native binding: %v", err)
			}

			writeApplyFile(t, source, "model='new-choice'\n")
			input := settingReleaseInput(t, paths, entity.KindMCPServer, "single", target.TargetCodex, scope, "")
			result := applyPaths(t, input)
			if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 {
				t.Fatal("expected the server to be released")
			}
			after, err := store.Load(t.Context())
			if err != nil || len(after.Claims()) != 1 || len(after.DocumentBindings()) != 1 ||
				!before.DocumentBindings()[0].Equal(after.DocumentBindings()[0]) {
				t.Fatalf("release did not preserve the native binding and claim: %v", err)
			}
			directory := filepath.Join(paths.ManifestRoot, ".codex")
			if scope == target.ScopeGlobal {
				directory = os.Getenv("CODEX_HOME")
			}
			path := filepath.Join(directory, "config.toml")
			content, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(content), "new-choice") || !strings.Contains(string(content), "existing-server") {
				t.Fatalf("lost native edit or released server: %s, %v", content, err)
			}

			relockPaths(t, paths)
			refused, err := PlanWrite(t.Context(), ordinary)
			if err == nil {
				refused.Close()
				t.Fatal("remaining native binding authorized re-entry")
			}
			if decision := requireApplyMCPAggregateDecision(t, refused.Reconciliation, "single"); decision.Reason() != reconcile.ReasonUnmanagedOutputExists {
				t.Fatalf("unexpected re-entry refusal: %s", decision.Reason())
			}
			ordinary.ManageUnmanagedMatches = true
			applyPaths(t, ordinary)
			assertApplyFileContent(t, path, string(content))
			restored, err := store.Load(t.Context())
			if err != nil || !restored.Equal(before) {
				t.Fatalf("adoption did not restore the original claims: %v", err)
			}
		})
	}
}

func TestReleaseNativeKeyAndUpdateSibling(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			writeApplyFile(t, paths.ManifestPath, nativeReleaseManifest(scope, source))
			writeApplyFile(t, source, "model='old'\n'ui/scale'=3\n")
			relockPaths(t, paths)
			ordinary := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, ordinary)

			directory := filepath.Join(paths.ManifestRoot, ".codex")
			if scope == target.ScopeGlobal {
				directory = os.Getenv("CODEX_HOME")
			}
			path := filepath.Join(directory, "config.toml")
			writeApplyFile(t, path, "model='old'\n'ui/scale'=7\n")
			writeApplyFile(t, source, "model='new'\n'ui/scale'=3\n")
			input := settingReleaseInput(t, paths, entity.KindAgentConfig, "preferences", target.TargetCodex, scope, "/ui~1scale")
			result := applyPaths(t, input)
			if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 {
				t.Fatal("expected one setting release")
			}
			content, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(content), "new") || !strings.Contains(string(content), "7") {
				t.Fatalf("lost sibling edit or local value: %s, %v", content, err)
			}
			store, err := ownershipstore.New(paths.OwnershipRegistryPath)
			if err != nil {
				t.Fatal(err)
			}
			registry, err := store.Load(t.Context())
			rows := loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()
			if err != nil || len(registry.DocumentBindings()) != 1 || len(registry.Claims()) != 1 || len(rows) != 1 ||
				registry.Claims()[0].Address().Footprint() != rows[0].Contribution().Footprint() || rows[0].Subject() == result.PathReleases[0].Subject() {
				t.Fatalf("expected only the sibling's binding and claim: %v", err)
			}
			if retry := applyPaths(t, input); retry.ActionCount != 0 {
				t.Fatalf("repeat release: %d actions", retry.ActionCount)
			}

			relockPaths(t, paths)
			ordinary.ManageUnmanagedMatches = true
			refused, err := PlanWrite(t.Context(), ordinary)
			if err == nil {
				refused.Close()
				t.Fatal("changed key could be enrolled on re-entry")
			}
			blocked := false
			for _, decision := range refused.Reconciliation.Decisions() {
				if part, ok := decision.Aggregate(); ok && part.Subject() == result.PathReleases[0].Subject() && part.Reason() == reconcile.ReasonUnmanagedOutputExists {
					blocked = true
				}
			}
			if !blocked {
				t.Fatalf("expected refusal for the changed key: %v", err)
			}
			assertApplyFileContent(t, path, string(content))
		})
	}
}

func TestReleaseRechecksKeyRemoval(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	writeApplyFile(t, source, "model='old'\nkeep=1\n")
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	unchanged := keepSettingFile(t, live)

	writeApplyFile(t, source, "keep=1\n")
	input := settingReleaseInput(t, paths, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/keep")
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	intervened := false
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{
		PlanWasDisclosed: true,
		NativeFilesystem: &releaseInterruption{recoveryDir: paths.RecoveryDir, afterSettlement: func() error {
			intervened = true
			return os.WriteFile(source, []byte("keep=1\nmodel='returned'\n"), 0o600)
		}},
	})
	if !intervened || err == nil || !result.PathReleaseProgress.Retired() || result.RemainderAttempted {
		t.Fatalf("release must settle but a returned key must stop the remainder: %+v, %v", result.PathReleaseProgress, err)
	}
	unchanged()
	rows := loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()
	if len(rows) != 1 || rows[0].Contribution().Address().KeyPath().String() != "/model" {
		t.Fatal("release lost the pending key or retained its sibling")
	}
}

func TestReleaseNativeLastKeyByName(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	relockPaths(t, paths)
	ordinary := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, ordinary)
	before := loadApplyStatefile(t, paths.StatefilePath)
	path := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	input := settingReleaseInput(t, paths, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/model")
	input.NamedSelection, err = ParseNamedSelection([]string{"agent-config/preferences"}, []string{"/model"})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	if err := os.Rename(source, source+".offline"); err != nil {
		t.Fatal(err)
	}
	result := applyPaths(t, input)
	if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 0 {
		t.Fatal("expected only the selected key to leave management")
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.DocumentBindings()) != 0 || len(registry.Claims()) != 0 {
		t.Fatalf("last key kept its binding or claim: %v", err)
	}
	assertApplyFileContent(t, path, string(content))
	if err := os.Rename(source+".offline", source); err != nil {
		t.Fatal(err)
	}
	relockPaths(t, paths)
	ordinary.ManageUnmanagedMatches = true
	applyPaths(t, ordinary)
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("explicit adoption did not restore the key")
	}
}

func TestReleaseNativeAndMCPInOneDocument(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	writeApplyFile(t, paths.ManifestPath, nativeReleaseManifest(target.ScopeGlobal, source)+`
[[mcp_server]]
name='test'
scope='global'
transport='stdio'
command='example'
`)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	path := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	input := releaseSettings(
		t, paths,
		excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeGlobal, "/model"),
		excludedUnit(t, entity.KindMCPServer, "test", target.TargetCodex, target.ScopeGlobal, ""),
	)
	result := applyPaths(t, input)
	if !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 2 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 0 {
		t.Fatal("expected both settings to leave management")
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.DocumentBindings()) != 0 || len(registry.Claims()) != 0 {
		t.Fatalf("shared file kept stale ownership: %v", err)
	}
	assertApplyFileContent(t, path, string(content))
}

func nativeReleaseManifest(scope target.Scope, source string) string {
	return fmt.Sprintf(`version=1
targets=['codex']
[[agent_config]]
id='preferences'
scope='%s'
path='config.toml'
source='%s'
ownership='keys'
`, scope, source)
}

// Supply the policy at the normalized declaration boundary until the public
// reader admits all resource kinds. Generation and apply see the same intent.
func settingReleaseInput(t *testing.T, paths daempaths.Paths, kind entity.Kind, name string, consumer target.Target, scope target.Scope, pointer string) CommandInput {
	t.Helper()
	return releaseSettings(t, paths, excludedUnit(t, kind, name, consumer, scope, pointer))
}

func excludedUnit(t *testing.T, kind entity.Kind, name string, consumer target.Target, scope target.Scope, pointer string) desired.ManagementUnit {
	t.Helper()
	id, err := entity.New(kind, name)
	if err != nil {
		t.Fatal(err)
	}
	key, err := keypath.ParseKeyPath(pointer)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := desired.NewManagementUnit(id, scope, consumer, key)
	if err != nil {
		t.Fatal(err)
	}
	return unit
}

func releaseSettings(t *testing.T, paths daempaths.Paths, units ...desired.ManagementUnit) CommandInput {
	t.Helper()
	excluded, err := desired.NewUnmanagedSet(units)
	if err != nil {
		t.Fatal(err)
	}
	input := pathReleaseInput(t, paths, excluded)
	env, paths, err := input.loadSelected(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	generated, err := lockgenerate.Build(t.Context(), lockgenerate.Input{
		Paths: paths, Environment: env, MaxParallelSourceOps: 1,
		HookEncoder: hookcodec.CanonicalHookContribution,
		MCPEncoder:  mcpcodec.CanonicalMCPBindingContribution, NativeDocumentLimits: nativeconfig.DocumentLimits(),
		ExtensionOrderIdentity: aggregatecodec.ExtensionOrderIdentityResolver(paths),
	})
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, paths.LockfilePath, string(generated.Content()))
	return input
}
