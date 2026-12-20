package ownership

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output"
	outputownership "github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
	mcptest "github.com/isty2e/daem/test/testkit/mcp"
)

func TestBuildCanonicalizesAliasesAndFindsOverlappingClaim(t *testing.T) {
	root := canonicalRoot(t)
	realHome := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(realHome, ".codex"), 0o700); err != nil {
		t.Fatalf("create home: %v", err)
	}
	aliasHome := filepath.Join(root, "home-alias")
	if err := os.Symlink(realHome, aliasHome); err != nil {
		t.Skipf("create home alias: %v", err)
	}
	paths := testPaths(root)
	selection, _ := targetselection.ForDiagnostics([]string{"codex"})
	physical := filepath.Join(realHome, ".codex", "config.toml")
	pathAuthority, err := mutation.ObservePersistedDirectoryEntryAuthority(physical)
	if err != nil {
		t.Fatalf("observe fixture authority: %v", err)
	}
	canonical := pathAuthority.Exact().Key()
	parentAddress, _ := outputownership.NewManagedAddressFromLegacy(pathAuthority.Exact(), "/mcp_servers")
	foreign, _ := stateauthority.New(pathtest.Exact(filepath.Join(root, "foreign", "state.json")), filepath.Join(root, "foreign.toml"))
	claim, _ := outputownership.NewActiveClaim(parentAddress, foreign)
	registry, _ := outputownership.NewRegistry([]outputownership.Claim{claim})
	operations, admitted := mcptest.OperationsForPlacementID(
		aggregate.MCPPlacementCodexGlobal,
	)
	if !admitted {
		t.Fatal("Codex global MCP placement is not admitted")
	}
	contract, err := operations.Placement().ProjectionContract("alpha")
	if err != nil {
		t.Fatalf("ProjectionContract returned error: %v", err)
	}

	project := outputtest.Parse(t, ".codex/config.toml")
	result, err := Build(Input{
		Paths: paths,
		Resolver: func(output.Destination) (string, error) {
			return filepath.Join(aliasHome, ".codex", "config.toml"), nil
		},
		ManagedPaths: []ManagedPathInput{{Scope: target.ScopeProject, Destination: project, ConsumerTargets: []target.Target{target.TargetCodex}}},
		Aggregates:   []aggregate.ProjectionAddress{contract.Address()},
		Selection:    selection,
		Registry:     registry,
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	check, ok := result.ControlFacts.CheckFor(observe.PathUnit(project))
	if !ok || len(check.Claims.Confirmed) != 1 || !check.Claims.Confirmed[0].Equal(claim) {
		t.Fatalf("project path missed the key claim through a directory alias: %+v", check)
	}
	if len(result.Observations) != 1 {
		t.Fatalf("observation count = %d, want 1", len(result.Observations))
	}
	observation := result.Observations[0]
	address, exact := observation.ExactAddress()
	contentPath, contentErr := address.Footprint().LegacyContentPath()
	if !exact || contentErr != nil || address.Path() != canonical || contentPath != "/mcp_servers/alpha" {
		t.Fatalf("unexpected canonical address: %#v", address)
	}
	observedClaim, present := observation.Claim().Get()
	if !present || !observedClaim.Equal(claim) {
		t.Fatal("overlapping parent claim was not observed")
	}
}

func TestValidateRegistryStateAuthorityRejectsSelectedManifestForeignKey(t *testing.T) {
	manifestPath := filepath.Join(string(filepath.Separator), "project", "daem.toml")
	statefilePath := filepath.Join(t.TempDir(), "State.json")
	authority, err := mutation.ObservePersistedDirectoryEntryAuthority(statefilePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(authority.Exact(), manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	persistedOwner, err := stateauthority.New(
		pathtest.Exact(filepath.Join(string(filepath.Separator), "foreign", ".daem", "state.json")),
		manifestPath,
	)
	if err != nil {
		t.Fatal(err)
	}
	address, err := outputownership.NewManagedAddressFromLegacy(
		pathtest.Exact(filepath.Join(string(filepath.Separator), "managed", "output")),
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := outputownership.NewActiveClaim(address, persistedOwner)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := outputownership.NewRegistry([]outputownership.Claim{claim})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateRegistryStateAuthority(registry, owner); err == nil ||
		!strings.Contains(err.Error(), "for selected manifest has state authority") ||
		strings.Contains(err.Error(), "legacy-darwin-path-authority") {
		t.Fatalf("registry authority error = %v", err)
	}
}

func TestBuildDeduplicatesManagedPathAndStateAndFiltersSelection(t *testing.T) {
	root := canonicalRoot(t)
	paths := testPaths(root)
	selection, _ := targetselection.ForDiagnostics([]string{"codex"})
	destination := outputtest.Parse(t, "~/.agents/skills/reviewer")
	resolverCalls := 0
	result, err := Build(Input{
		Paths: paths,
		Resolver: func(output.Destination) (string, error) {
			resolverCalls++
			return filepath.Join(root, "home", "reviewer"), nil
		},
		ManagedPaths: []ManagedPathInput{{
			Scope: target.ScopeGlobal, Destination: destination, ConsumerTargets: []target.Target{target.TargetCodex},
		}},
		StatePaths: []durable.ManagedPathState{
			testManagedPathState(t, "selected", target.TargetCodex, target.ScopeGlobal, destination),
			testManagedPathState(t, "other-target", target.TargetClaudeCode, target.ScopeGlobal, outputtest.Parse(t, "~/.claude/ignored")),
			testManagedPathState(t, "project", target.TargetCodex, target.ScopeProject, outputtest.Parse(t, "project")),
		},
		Selection: selection,
		Registry:  outputownership.EmptyRegistry(),
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if _, checked := result.ControlFacts.CheckFor(observe.PathUnit(outputtest.Parse(t, "project"))); !checked {
		t.Fatal("selected project installation was not checked")
	}
	if len(result.Observations) != 1 || resolverCalls != 2 {
		t.Fatalf("observations=%d resolverCalls=%d, want 1 global registration check and 2 locations", len(result.Observations), resolverCalls)
	}
}

func testManagedPathState(
	t *testing.T,
	name string,
	selected target.Target,
	scope target.Scope,
	destination output.Destination,
) durable.ManagedPathState {
	t.Helper()
	id, err := entity.New(entity.KindSkill, name)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, "skill."+string(scope)+"."+string(selected))
	if err != nil {
		t.Fatal(err)
	}
	state, err := durable.NewManagedPathState(
		subject,
		[]target.Target{selected},
		scope,
		destination,
		artifact.HashFileContent([]byte(name)),
		realization.PathProjectionDirectory,
		realization.PathPermissionsNone,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestBuildSkipsOnlyDocumentsUnderAnUnavailableHome(t *testing.T) {
	root := canonicalRoot(t)
	selection, err := targetselection.ForDiagnostics([]string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	address := func(id aggregate.MCPPlacementID) aggregate.ProjectionAddress {
		t.Helper()
		placement, ok := aggregate.MCPPlacementForID(id)
		if !ok {
			t.Fatalf("unknown placement %q", id)
		}
		contract, err := placement.ProjectionContract("search")
		if err != nil {
			t.Fatal(err)
		}
		return contract.Address()
	}
	project := address(aggregate.MCPPlacementCodexProject)
	global := address(aggregate.MCPPlacementCodexGlobal)
	result, err := Build(Input{
		Paths: testPaths(root), Selection: selection, Registry: outputownership.EmptyRegistry(),
		ReportLocationFailures: true, UnavailableHome: output.RootCodexHome,
		Aggregates:         []aggregate.ProjectionAddress{project},
		RecordedAggregates: []aggregate.ProjectionAddress{global},
		Resolver: func(destination output.Destination) (string, error) {
			if destination != project.Document().AggregateRoot() {
				t.Fatalf("unexpected lookup under unavailable home: %q", destination)
			}
			return filepath.Join(root, ".codex", "config.toml"), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.ControlFacts.Unlocated(global.Document()) {
		t.Fatal("recorded global document must be marked unavailable to readers")
	}
	if _, checked := result.ControlFacts.CheckFor(observe.DocumentUnit(project.Document(), project.Footprint())); !checked {
		t.Fatal("project document was not checked")
	}
}

func TestBuildObservesSelectedGlobalAggregateProjectionAtExactContentPath(t *testing.T) {
	root := canonicalRoot(t)
	paths := testPaths(root)
	selection, _ := targetselection.ForDiagnostics([]string{"claude-code"})
	operations, admitted := mcptest.OperationsForPlacementID(
		aggregate.MCPPlacementClaudeGlobal,
	)
	if !admitted {
		t.Fatal("Claude global MCP placement is not admitted")
	}
	contract, err := operations.Placement().ProjectionContract("context7")
	if err != nil {
		t.Fatalf("ProjectionContract returned error: %v", err)
	}
	physical := filepath.Join(root, "home", ".claude.json")
	canonical, err := mutation.CanonicalDirectoryEntryKey(physical)
	if err != nil {
		t.Fatalf("canonicalize aggregate fixture: %v", err)
	}
	resolverCalls := 0
	result, err := Build(Input{
		Paths: paths,
		Resolver: func(destination output.Destination) (string, error) {
			resolverCalls++
			if destination != contract.Address().Document().AggregateRoot() {
				t.Fatalf("resolver destination = %q, want aggregate root", destination)
			}
			return physical, nil
		},
		Aggregates: []aggregate.ProjectionAddress{contract.Address()},
		Selection:  selection,
		Registry:   outputownership.EmptyRegistry(),
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if len(result.Observations) != 1 || resolverCalls != 1 {
		t.Fatalf("observations=%d resolverCalls=%d, want 1/1", len(result.Observations), resolverCalls)
	}
	observation := result.Observations[0]
	address, exact := observation.ExactAddress()
	contentPath, contentErr := address.Footprint().LegacyContentPath()
	if !exact || contentErr != nil || address.Path() != canonical ||
		string(contentPath) != string(outputtest.LegacyContentPath(t, contract.Address())) {
		t.Fatalf("aggregate ownership address = %#v, want exact projection address", address)
	}
}

func testPaths(root string) daempaths.Paths {
	return daempaths.Paths{
		ManifestPath:  filepath.Join(root, "project", "daem.toml"),
		StatefilePath: filepath.Join(root, "project", ".daem", "state.json"),
	}
}

func canonicalRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("canonicalize root: %v", err)
	}
	return root
}
