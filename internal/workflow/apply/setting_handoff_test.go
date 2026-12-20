package apply

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func settingRequest(unit desired.ManagementUnit) desired.ManagementRequest {
	request := desired.ManagementRequest{Operands: []string{unit.Resource().Kind().PublicName(), unit.Resource().Name()}, Scope: unit.Scope(), Targets: []target.Target{unit.Target()}}
	if !unit.Key().IsRoot() {
		pointer := unit.Key().String()
		request.Key = &pointer
	}
	return request
}

func PlanSettingAdoption(ctx context.Context, path string, unit desired.ManagementUnit) (*PreparedWrite, error) {
	return PlanAdoption(ctx, path, settingRequest(unit))
}

func PlanSettingRelease(ctx context.Context, path string, unit desired.ManagementUnit) (*PreparedWrite, error) {
	return PlanRelease(ctx, path, settingRequest(unit))
}

type settingPlanner func(context.Context, string, desired.ManagementUnit) (*PreparedWrite, error)

func prepareSetting(t *testing.T, plan settingPlanner, manifest string, unit desired.ManagementUnit) *PreparedWrite {
	t.Helper()
	prepared, err := plan(t.Context(), manifest, unit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := prepared.Close(); err != nil {
			t.Error(err)
		}
	})
	return prepared
}

func runSetting(t *testing.T, plan settingPlanner, manifest string, unit desired.ManagementUnit) CommandResult {
	t.Helper()
	result, err := ExecuteWithOptions(t.Context(), prepareSetting(t, plan, manifest, unit), ExecuteOptions{PlanWasDisclosed: true})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func refuseSetting(t *testing.T, plan settingPlanner, manifest string, unit desired.ManagementUnit) {
	t.Helper()
	prepared, err := plan(t.Context(), manifest, unit)
	if err == nil {
		prepared.Close()
		t.Fatal("unexpectedly prepared a setting handoff")
	}
}

func keepSettingFile(t *testing.T, path string) func() {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			t.Fatalf("replaced or changed permissions of %s: %v", path, err)
		}
		assertApplyFileContent(t, path, string(bytes))
	}
}

func TestSettingHandoffFirstKey(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	writeApplyFile(t, source, "model='wanted'\nother=1\n")
	relockPaths(t, paths)
	if err := os.Remove(filepath.Join(paths.ManifestRoot, "instructions.md")); err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, live, "other=1\nmodel='wanted'\n")
	if err := os.Chmod(live, 0o640); err != nil {
		t.Fatal(err)
	}
	keep := keepSettingFile(t, live)
	unit := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/model")
	approved := prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, source, "model='changed'\nother=1\n")
	if result, err := ExecuteWithOptions(t.Context(), approved, ExecuteOptions{PlanWasDisclosed: true}); err == nil || result.ExecutionAttempted {
		t.Fatalf("accepted a source change to the selected key: %v", err)
	}
	for _, path := range []string{paths.StatefilePath, paths.OwnershipRegistryPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected management data after refusal at %s: %v", path, err)
		}
	}

	writeApplyFile(t, source, "model='wanted'\n")
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	expected, err := topologyprojection.AgentConfigKeySubject(unit.Resource(), unit.Target(), unit.Scope(), unit.Key())
	if err != nil {
		t.Fatal(err)
	}
	rows := loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Subject() != expected || len(registry.DocumentBindings()) != 1 ||
		len(registry.Claims()) != 1 || registry.Claims()[0].Address().Footprint() != rows[0].Contribution().Footprint() {
		t.Fatalf("expected one managed key with its binding and claim: %v", err)
	}
	keep()
}

func TestSettingHandoffKey(t *testing.T) {
	ctx := t.Context()
	paths := documentProtectionCommandFixture(t, false)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	manifest := nativeReleaseManifest(target.ScopeProject, source)
	policy := manifest + `
[[unmanaged]]
scope="project"
targets=["codex"]
resources=["agent-config/preferences"]
keys=["/ui~1scale"]
`
	unit := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/ui~1scale")
	writeApplyFile(t, paths.ManifestPath, manifest)
	original := "model='old'\n'ui/scale'=3\n"
	writeApplyFile(t, source, original)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	managed := loadApplyStatefile(t, paths.StatefilePath)
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)

	// Both the stale lock and the unavailable source must be irrelevant.
	writeApplyFile(t, paths.ManifestPath, policy)
	writeApplyFile(t, live, "model='outside'\n'ui/scale'=8\n")
	keepEdited := keepSettingFile(t, live)
	if err := os.Rename(source, source+".offline"); err != nil {
		t.Fatal(err)
	}
	approval := prepareSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	writeApplyFile(t, paths.ManifestPath, manifest)
	if result, err := ExecuteWithOptions(ctx, approval, ExecuteOptions{PlanWasDisclosed: true}); err == nil || result.ExecutionAttempted {
		t.Fatalf("reversed policy allowed release: %v", err)
	}
	if !managed.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("reversed policy changed management")
	}
	writeApplyFile(t, paths.ManifestPath, policy)
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if err := os.Rename(paths.LockfilePath, paths.LockfilePath+".offline"); err != nil {
		t.Fatal(err)
	}
	released := runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	if !released.PathReleaseProgress.Retired() || len(released.PathReleases) != 1 || released.RemainderAttempted {
		t.Fatal("expected just one settled setting release")
	}
	want, err := managed.WithoutManagedProjections([]topology.SubjectID{released.PathReleases[0].Subject()})
	if err != nil || len(want.ManagedAggregates()) != 1 || !want.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatalf("release did not retain only the sibling: %v", err)
	}
	keepState := keepSettingFile(t, paths.StatefilePath)
	keepClaims := keepSettingFile(t, paths.OwnershipRegistryPath)
	if retry := runSetting(t, PlanSettingRelease, paths.ManifestPath, unit); retry.ExecutionAttempted || len(retry.PathReleases) != 0 {
		t.Fatal("retry changed management")
	}
	keepEdited()
	writeApplyFile(t, paths.ManifestPath, manifest)
	if err := os.Rename(paths.LockfilePath+".offline", paths.LockfilePath); err != nil {
		t.Fatal(err)
	}
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, source, original)
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, live, "model='outside'\n'ui/scale'=3\n")
	adoption := prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, live, "model='outside'\n")
	if result, err := ExecuteWithOptions(ctx, adoption, ExecuteOptions{PlanWasDisclosed: true}); err == nil || result.ExecutionAttempted {
		t.Fatalf("created a missing setting after approval: %v", err)
	}
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	keepState()
	keepClaims()

	// Ordinary reconciliation would remove model; adoption must not.
	writeApplyFile(t, source, "'ui/scale'=3\n")
	relockPaths(t, paths)
	writeApplyFile(t, live, "model='outside'\n'ui/scale'=3\n")
	keep := keepSettingFile(t, live)
	writeApplyFile(t, source, "'ui/scale'=9\n")
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, source, "other=true\n")
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)

	writeApplyFile(t, source, "'ui/scale'=3\nother=true\n")
	selected := prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	writeApplyFile(t, source, "'ui/scale'=3\nother=false\n")
	if _, err := ExecuteWithOptions(ctx, selected, ExecuteOptions{PlanWasDisclosed: true}); err != nil {
		t.Fatal(err)
	}
	if !managed.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("adoption did not restore exactly the released setting")
	}
	if retry := runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit); retry.ExecutionAttempted {
		t.Fatal("adopted the same setting twice")
	}
	keep()
}

func TestSettingReleaseRetainsSharedAccountBinding(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	home := os.Getenv("HOME")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	const header = "version=1\ntargets=['claude-code']\n"
	writeApplyFile(t, paths.ManifestPath, header+`
[[mcp_server]]
name='first'
scope='global'
transport='stdio'
command='one'
[[mcp_server]]
name='second'
scope='global'
transport='stdio'
command='two'
`)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	keep := keepSettingFile(t, filepath.Join(home, ".claude.json"))
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, paths.ManifestPath, header+`
[[unmanaged]]
scope='global'
targets=['claude-code']
resources=['mcp-server/first','mcp-server/second']
`)

	// Ordinary MCP installs need no binding. Exercise a retained one from
	// a bound document transaction at the same physical address.
	installed, err := store.Load(t.Context())
	if err != nil || len(installed.Claims()) != 2 {
		t.Fatalf("expected two registered servers: %v", err)
	}
	owner := installed.Claims()[0].Owner()
	destination := loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()[0].Contribution().AggregateRoot()
	binding, err := ownership.NewDocumentBinding(owner, destination, installed.Claims()[0].Address().PathAuthority())
	if err != nil {
		t.Fatal(err)
	}
	value, err := ownership.PresentDocumentBinding(binding)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := ownership.NewExactDocumentBindingIntent(owner, destination, ownership.NoDocumentBinding(), value)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := ownership.NewDocumentBindingConvergence([]ownership.DocumentBindingIntent{intent})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ownership.NewClaimConvergence(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConvergeRegistry(t.Context(), claims, bindings); err != nil {
		t.Fatal(err)
	}

	for i, name := range []string{"first", "second"} {
		unit := excludedUnit(t, entity.KindMCPServer, name, target.TargetClaudeCode, target.ScopeGlobal, "")
		runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
		keep()
		after, err := store.Load(t.Context())
		if err != nil || len(after.Claims()) != 1-i || len(after.DocumentBindings()) != 1-i {
			t.Fatalf("unexpected claim or binding count after releasing %s: %v", name, err)
		}
		if i == 0 && !binding.Equal(after.DocumentBindings()[0]) {
			t.Fatal("partial release changed the surviving server's binding")
		}
	}
}

func TestSettingReleaseAfterHomeChange(t *testing.T) {
	for _, kind := range []entity.Kind{entity.KindMCPServer, entity.KindAgentConfig} {
		t.Run(string(kind), func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			manifest := "version=1\ntargets=['codex']\n[[mcp_server]]\nname='single'\nscope='global'\ntransport='stdio'\ncommand='example'\n"
			name, pointer := "single", ""
			exclude := "resources=['mcp-server/single']\n"
			if kind == entity.KindAgentConfig {
				manifest = nativeReleaseManifest(target.ScopeGlobal, source)
				name, pointer = "preferences", "/model"
				exclude = "resources=['agent-config/preferences']\nkeys=['/model']\n"
			}
			writeApplyFile(t, paths.ManifestPath, manifest)
			relockPaths(t, paths)
			applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
			oldHome := os.Getenv("CODEX_HOME")
			keepOld := keepSettingFile(t, filepath.Join(oldHome, "config.toml"))

			t.Setenv("CODEX_HOME", t.TempDir())
			current := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
			writeApplyFile(t, current, "model='unmanaged'\n")
			keepCurrent := keepSettingFile(t, current)
			if err := os.Remove(source); err != nil {
				t.Fatal(err)
			}
			writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[unmanaged]]\nscope='global'\ntargets=['codex']\n"+exclude)
			unit := excludedUnit(t, kind, name, target.TargetCodex, target.ScopeGlobal, pointer)

			if kind == entity.KindMCPServer {
				keepState := keepSettingFile(t, paths.StatefilePath)
				keepRegistry := keepSettingFile(t, paths.OwnershipRegistryPath)
				refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
				keepState()
				keepRegistry()
				t.Setenv("CODEX_HOME", oldHome)
			}
			result := runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
			if !result.PathReleaseProgress.Retired() || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 0 {
				t.Fatal("selected setting did not leave management")
			}
			store, err := ownershipstore.New(paths.OwnershipRegistryPath)
			if err != nil {
				t.Fatal(err)
			}
			registry, err := store.Load(t.Context())
			if err != nil || len(registry.DocumentBindings()) != 0 || len(registry.Claims()) != 0 {
				t.Fatalf("retained metadata after releasing the selected setting: %v", err)
			}
			keepOld()
			keepCurrent()
		})
	}
}

func TestSettingHandoffLastKeyWithoutRecipeOrFile(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	for _, file := range []string{live, filepath.Join(paths.ManifestRoot, "preferences.toml")} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	writeApplyFile(t, paths.LockfilePath, "invalid lock")
	writeApplyFile(t, paths.ManifestPath, `version=1
targets=["codex"]
[[unmanaged]]
scope="project"
targets=["codex"]
resources=["agent-config/preferences"]
keys=["/model"]
`)
	unit := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/model")
	keepManifest, keepLock := keepSettingFile(t, paths.ManifestPath), keepSettingFile(t, paths.LockfilePath)
	result := runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	if !result.PathReleaseProgress.Retired() || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 0 {
		t.Fatal("last key did not leave management")
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.DocumentBindings()) != 0 || len(registry.Claims()) != 0 {
		t.Fatalf("last key retained its binding or claim: %v", err)
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatalf("host file unexpectedly present: %v", err)
	}
	keepManifest()
	keepLock()
}

func TestSettingHandoffPiMCPIndependentOfPackage(t *testing.T) {
	root, paths := managedPiServerPair(t)
	manifest := paths.ManifestPath
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	managed := loadApplyStatefile(t, paths.StatefilePath)
	keep := keepSettingFile(t, filepath.Join(root, aggregate.PiProjectMCPConfigPath))
	unit := excludedUnit(t, entity.KindMCPServer, "context7", target.TargetPi, target.ScopeProject, "")
	subject, err := topologymcp.ProjectionSubject(unit.Target(), unit.Scope(), unit.Resource().Name())
	if err != nil {
		t.Fatal(err)
	}
	want, err := managed.WithoutManagedProjections([]topology.SubjectID{subject})
	if err != nil || len(want.ManagedCarrierClaims()) != 1 || len(want.ManagedAggregates()) != 1 {
		t.Fatalf("bad fixture: %v", err)
	}
	writeApplyFile(t, manifest, string(original)+`
[[unmanaged]]
scope="project"
targets=["pi"]
resources=["mcp-server/context7"]
`)
	runSetting(t, PlanSettingRelease, manifest, unit)
	if !want.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("release changed the package or sibling")
	}
	writeApplyFile(t, manifest, string(original))
	adoption := prepareSetting(t, PlanSettingAdoption, manifest, unit)
	if err := os.RemoveAll(piAdapterInstallationPath(root)); err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), adoption, ExecuteOptions{PlanWasDisclosed: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.HostRouteAttempts) != 0 || !managed.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("adoption changed more than the selected server")
	}
	keep()
}
