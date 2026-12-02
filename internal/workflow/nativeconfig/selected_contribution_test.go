package nativeconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	topologyresource "github.com/isty2e/daem/internal/topology/resource"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

func TestSelectedHookIncludesUnselectedPhysicalAliasWithoutReadingOtherDocuments(t *testing.T) {
	paths := selectedContributionTestPaths(t)
	environment, err := declarationmanifest.Decode([]byte(`version=1
targets=['codex','claude-code']
[hook_asset.guard]
source='not-present.sh'
kind='file'
scope='project'
executable=true
[[hook]]
name='selected'
targets=['codex']
event='Stop'
command='{hook_file:guard} --check'
[[hook]]
name='recorded-peer'
targets=['codex']
event='Stop'
command='peer'
[[hook]]
name='desired-only'
targets=['codex']
event='Stop'
command='not-installed'
[[mcp_server]]
name='other'
targets=['claude-code']
scope='project'
transport='stdio'
command='independent-binding'
[[agent_config]]
id='unrelated'
targets=['codex']
scope='project'
path='unreadable.json'
source='no-source.json'
`))
	if err != nil {
		t.Fatal(err)
	}
	contracts := selectedContributionTestContracts(t, environment)
	selected, peer := selectedContributionTestRow(t, contracts, "selected"), selectedContributionTestRow(t, contracts, "recorded-peer")
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedAggregates: []durable.ManagedAggregateState{selected, peer}})
	if err != nil {
		t.Fatal(err)
	}
	address := selected.Contribution().Address().Document()
	root := paths.ManifestRoot
	content := `{"hooks":{},"foreign":true}`
	selectedHost := filepath.Join(root, address.AggregateRoot().RelativePath())
	writeSelectedContributionTestFile(t, selectedHost, []byte(content))
	if err := os.Symlink(selectedHost, filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".codex", "unreadable.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	input := selectedContributionTestInput(t, paths, environment, contracts, before, target.TargetCodex)
	op, err := AssessRetained(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	result := op.Assessment().SelectedContributions
	if len(result) != 1 || !result[0].Before.Equal(selected) || len(result[0].Peers) != 1 || !result[0].Peers[0].Equal(peer.Contribution()) {
		t.Fatal("hook qualification lost the selected installed identity or admitted an unrecorded peer")
	}
	if want := []readiness.ReferencedHookAsset{{Name: "guard", State: "unknown"}}; !slices.Equal(result[0].Assets, want) || strings.Contains(result[0].After.Contribution().CanonicalContribution(), "{hook_file:") {
		t.Fatalf("reference was not resolved independently of asset content: %+v", result[0].Assets)
	}
	native, ok := op.NativeInput()
	if !ok {
		t.Fatal("selected observation is not retained")
	}
	namespaces := native.Documents.Evidence().Namespaces()
	if len(namespaces) != 1 || !slices.ContainsFunc(namespaces[0].Addresses(), func(alias aggregate.DocumentAddress) bool {
		return alias.Target() == target.TargetClaudeCode && alias.AggregateRoot().String() == aggregate.ClaudeProjectMCPConfigPath
	}) {
		t.Fatalf("physical alias from a nonselected target is missing: %v", namespaces)
	}
}

func TestSelectedClaudeHookRetainsInstalledProfileWhenEnvironmentChanges(t *testing.T) {
	paths := selectedContributionTestPaths(t)
	environment, err := declarationmanifest.Decode(fmt.Appendf(nil, `version=1
targets=['claude-code','opencode']
[[hook]]
name='selected'
targets=['claude-code']
scope='global'
event='Stop'
command='locked'
[[agent_config]]
id='native-alias'
targets=['opencode']
scope='global'
path='shared.json'
source=%q
`, filepath.Join(paths.ManifestRoot, "no-source.json")))
	if err != nil {
		t.Fatal(err)
	}
	contracts := selectedContributionTestContracts(t, environment)
	selected := selectedContributionTestRow(t, contracts, "selected")
	installed := filepath.Join(paths.ManifestRoot, "installed", "settings.json")
	invoking := filepath.Join(paths.ManifestRoot, "invoking", "settings.json")
	writeSelectedContributionTestFile(t, installed, []byte(`{"hooks":{},"profile":"installed"}`))
	writeSelectedContributionTestFile(t, invoking, []byte(`{"hooks":{},"profile":"invoking"}`))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Dir(invoking))
	xdg := filepath.Join(paths.ManifestRoot, "alternate-native-config")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if err := os.MkdirAll(filepath.Join(xdg, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(installed, filepath.Join(xdg, "opencode", "shared.json")); err != nil {
		t.Fatal(err)
	}
	saved, err := durable.NewClaudeHookSettings(installed)
	if err != nil {
		t.Fatal(err)
	}
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedAggregates: []durable.ManagedAggregateState{selected}, ClaudeHookSettings: saved})
	if err != nil {
		t.Fatal(err)
	}
	input := selectedContributionTestInput(t, paths, environment, contracts, before, target.TargetClaudeCode)
	if op, err := AssessRetained(t.Context(), input); err == nil {
		defer op.Close()
		t.Fatal("global hook without a claim was admitted")
	}
	observed, err := mutation.ObservePersistedDirectoryEntryAuthority(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(observed.Exact(), paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	_, observedHost, err := mutation.ObserveFutureReferentAuthorityBounded(installed, physicalwork.MaximumPhysicalPathDepth, physicalwork.NewPathBudget())
	if err != nil {
		t.Fatal(err)
	}
	exact, ok := observedHost.Exact()
	if !ok {
		t.Fatal("installed hook path not exact")
	}
	managed, err := ownership.NewManagedAddress(exact, selected.Contribution().Footprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(managed, owner)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := ownership.NewRegistry([]ownership.Claim{claim})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ownershipstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	writeSelectedContributionTestFile(t, paths.OwnershipRegistryPath, raw)
	input = selectedContributionTestInput(t, paths, environment, contracts, before, target.TargetClaudeCode)
	op, err := AssessRetained(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	native, ok := op.NativeInput()
	if !ok {
		t.Fatal("selected global observation not retained")
	}
	address := selected.Contribution().Address().Document()
	document, _, ok := native.Documents.Evidence().Document(address)
	if !ok || !strings.Contains(string(document.Content()), `"profile":"installed"`) {
		t.Fatal("selection followed the invoking profile")
	}
	namespaces := native.Documents.Evidence().Namespaces()
	if len(namespaces) != 1 || !slices.ContainsFunc(namespaces[0].Addresses(), func(alias aggregate.DocumentAddress) bool { return alias.Target() == target.TargetOpenCode }) {
		t.Fatal("selected document omitted the alias under a non-lexical native root")
	}
	binding, err := configuration.RootBindingForAlias(configuration.AliasInput{Target: address.Target(), Scope: address.Scope(), Destination: address.AggregateRoot()})
	if err != nil {
		t.Fatal(err)
	}
	root, err := ResolveSelectedContributionRoot(paths, before, binding.RootReference())
	if err != nil || root != filepath.Dir(installed) {
		t.Fatalf("independent root: %q (%v)", root, err)
	}
}

func TestSelectedPiPublicationUsesOnlyItsRequiredVersionObservation(t *testing.T) {
	for _, backend := range []string{"shared", "native"} {
		t.Run(backend, func(t *testing.T) {
			paths := selectedContributionTestPaths(t)
			marker := filepath.Join(paths.ManifestRoot, "pi-version-observed")
			bin := filepath.Join(paths.ManifestRoot, "fixture-bin")
			fake := filepath.Join(bin, "pi")
			writeSelectedContributionTestFile(t, fake, fmt.Appendf(nil, "#!/bin/sh\n[ \"$1\" = --version ] || exit 2\n: > %q\nprintf '0.0.1\\n'\n", marker))
			if err := os.Chmod(fake, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			environment, err := declarationmanifest.Decode(fmt.Appendf(nil, `version=1
 targets=['pi']
[[mcp_server]]
name='selected'
scope='project'
backend=%q
transport='stdio'
command='locked'
`, backend))
			if err != nil {
				t.Fatal(err)
			}
			contracts := selectedContributionTestContracts(t, environment)
			selected := selectedContributionTestRow(t, contracts, "selected")
			before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedAggregates: []durable.ManagedAggregateState{selected}})
			if err != nil {
				t.Fatal(err)
			}
			contribution := selected.Contribution()
			path := filepath.Join(paths.ManifestRoot, contribution.AggregateRoot().RelativePath())
			writeSelectedContributionTestFile(t, path, fmt.Appendf(nil, `{"mcpServers":{"selected":%s}}`, contribution.CanonicalContribution()))
			input := selectedContributionTestInput(t, paths, environment, contracts, before, target.TargetPi)
			id, err := entity.New(entity.KindMCPServer, "selected")
			if err != nil {
				t.Fatal(err)
			}
			input.NativeReplacement, err = topologyprojection.SelectMCPBindings(id)
			if err != nil {
				t.Fatal(err)
			}
			operation, err := AssessRetained(t.Context(), input)
			if backend == "native" {
				if err == nil {
					defer operation.Close()
					t.Fatal("unqualified Native version admitted publication")
				}
				if _, statErr := os.Stat(marker); statErr != nil {
					t.Fatalf("selected Native prerequisite was not observed: %v (%v)", statErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer operation.Close()
			result := operation.Assessment()
			if len(result.SelectedContributions) != 1 || !result.SelectedContributions[0].Before.Equal(selected) || len(result.Reconciliation.Delegates()) != 0 || len(result.Reconciliation.Relations()) != 0 {
				t.Fatal("direct binding did not qualify independently of host effects")
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Shared binding probed the Native host version: %v", err)
			}
		})
	}
}

func selectedContributionTestPaths(t *testing.T) daempaths.Paths {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	writeSelectedContributionTestFile(t, paths.StatefilePath, []byte("state-authority-fixture"))
	return paths
}

func writeSelectedContributionTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func selectedContributionTestContracts(t *testing.T, environment desired.Environment) []lock.LockedSubjectContract {
	t.Helper()
	model, err := topologyhook.Lower(environment.HookAssets(), environment.Hooks())
	if err != nil {
		t.Fatal(err)
	}
	contracts, err := lockrefine.HookContributions(environment.Hooks(), model, hookcodec.CanonicalHookContribution)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range model.AssetProjections() {
		asset := environment.HookAssets()[0]
		body := []byte("no script")
		identity, err := artifact.NewExactIdentity("local:not-present.sh?mode=vendor", "", artifact.ArtifactKindFile, artifact.HashFileContent(body))
		if err != nil {
			t.Fatal(err)
		}
		materialization, err := artifact.NewFileMaterialization(identity, body, false, asset.Executable())
		if err != nil {
			t.Fatal(err)
		}
		fileUse, err := lock.NewExactFileUse(asset.Scope(), asset.Executable())
		if err != nil {
			t.Fatal(err)
		}
		derivation, err := lock.NewFileMaterializationDerivation(materialization)
		if err != nil {
			t.Fatal(err)
		}
		subject, err := topologyresource.Subject(asset.ID())
		if err != nil {
			t.Fatal(err)
		}
		supply, err := lock.NewExactSupplySubjectContract(lock.ExactSupplySubjectInput{EntityID: asset.ID(), SubjectID: subject, ExactSupply: identity, ExactFileUse: &fileUse, Derivation: derivation})
		if err != nil {
			t.Fatal(err)
		}
		materialized, ok := supply.MaterializedFileIdentity()
		if !ok {
			t.Fatal("fixture asset has no materialization")
		}
		path, err := lockrefine.HookAssetPathProjection(asset, p, materialized, model.ConsumerTargetsOf(p.SubjectID()))
		if err != nil {
			t.Fatal(err)
		}
		contracts = append(contracts, supply, path)
	}
	mcp, err := lockrefine.MCPSubjects(environment.MCPServers(), environment.Extensions(), mcpcodec.CanonicalMCPBindingContribution)
	if err != nil {
		t.Fatal(err)
	}
	return append(contracts, mcp...)
}

func selectedContributionTestRow(t *testing.T, contracts []lock.LockedSubjectContract, name string) durable.ManagedAggregateState {
	t.Helper()
	for _, contract := range contracts {
		if contract.EntityID().Name() != name {
			continue
		}
		item, ok, err := contract.ManagedAggregateContribution()
		if err != nil || !ok {
			t.Fatalf("invalid fixture row: %v", err)
		}
		row, err := durable.NewManagedAggregateState(item.SubjectID(), item.Contribution())
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	t.Fatalf("missing fixture row %q", name)
	return durable.ManagedAggregateState{}
}

func selectedContributionTestInput(t *testing.T, paths daempaths.Paths, environment desired.Environment, contracts []lock.LockedSubjectContract, before durable.Snapshot, selected target.Target) readiness.Input {
	t.Helper()
	section, err := lock.NewLockedSection(contracts, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := entity.New(entity.KindHook, "selected")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := topologyprojection.SelectHookHandlers(id)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := targetselection.ForAvailableTargets([]target.Target{selected}, []string{string(selected)})
	if err != nil {
		t.Fatal(err)
	}
	budget := physicalwork.NewCaptureBudget(nil)
	epoch := readiness.NewPersistenceEpochWithBudget(before, durablecarrier.GlobalCarrierClaims{}, budget)
	resolver := physicalhostpath.NewResolver(paths).ForBudget(budget)
	return readiness.Input{
		Paths: paths, Environment: environment, Lockfile: lock.File{Locked: section}, Context: reconcile.ContextDryRun, Selection: selection,
		Resolver: resolver.Resolve, PersistenceEpoch: &epoch, NativeReplacement: replacement, HookContributionEncoder: hookcodec.CanonicalHookContribution, MCPContributionEncoder: mcpcodec.CanonicalMCPBindingContribution,
	}
}
