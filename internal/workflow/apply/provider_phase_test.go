package apply

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"

	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"

	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

const piProviderSource = "npm:pi-mcp-adapter@^2.13.0"

func TestExecuteInstallsPiMCPProviderBeforeConfigProjection(t *testing.T) {
	const sourceName = "DAEM_TEST_PI_PROVIDER_MCP_SOURCE"
	t.Setenv(sourceName, "present until provider install")
	root, manifestPath := writePiProviderMCPFixtureWithServers(t, `
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
env = { TOKEN = { from_env = "`+sourceName+`" } }
`)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	var requests []subprocess.CommandRequest
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			requests = append(requests, request)
			if _, err := os.Lstat(configPath); !os.IsNotExist(err) {
				t.Fatalf("Pi MCP config existed before provider route: %v", err)
			}
			writePiProviderInstallation(t, root, "2.15.0")
			if err := os.Unsetenv(sourceName); err != nil {
				t.Fatalf("unset the runtime source before the provider replan: %v", err)
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err != nil {
		t.Fatalf("ExecuteWithOptions returned error: %v", err)
	}
	if len(requests) != 1 ||
		requests[0].Command != "pi" ||
		!slices.Equal(requests[0].Args, []string{"install", piProviderSource, "-l"}) {
		t.Fatalf("provider route requests = %#v", requests)
	}
	if len(result.HostRouteAttempts) != 1 {
		t.Fatalf("HostRouteAttempts = %#v, want one provider attempt", result.HostRouteAttempts)
	}
	if !result.ExecutionAttempted {
		t.Fatal("provider execution did not report crossing the effect boundary")
	}
	if len(result.MCPProjections) != 1 ||
		result.MCPProjections[0].Provider().Version() != "2.15.0" {
		t.Fatalf("MCPProjections = %#v, want current provider version 2.15.0", result.MCPProjections)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read Pi MCP config after provider verification: %v", err)
	}
	var config struct {
		Servers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &config); err != nil {
		t.Fatalf("decode Pi MCP config: %v", err)
	}
	if got := config.Servers["context7"].Env["TOKEN"]; got != "${"+sourceName+"}" {
		t.Fatalf("projected TOKEN = %q, want the reference to %s", got, sourceName)
	}
}

func TestProviderEffectPreventsWholeApplyRolledBackOutcome(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	ctx, cancel := context.WithCancel(t.Context())
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			writePiProviderInstallation(t, root, "2.15.0")
			return subprocess.CommandResult{Started: true, HasExitCode: true}
		},
	})

	planned, err := PlanWrite(ctx, CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(ctx, planned, ExecuteOptions{
		HostRouteExecutor: executor,
		ExecuteEvents: func(event executionevent.Event) {
			if event.Kind == executionevent.ActionDone {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecuteWithOptions error = %v, want cancellation after managed effect", err)
	}
	if !result.ExecutionAttempted || !result.UncompensatedEffectsAttempted {
		t.Fatalf(
			"execution facts = attempted:%t uncompensated:%t, want both true",
			result.ExecutionAttempted,
			result.UncompensatedEffectsAttempted,
		)
	}
	failure := ClassifyFailure(err, result)
	if failure.Outcome() != FailureOutcomeIncomplete {
		t.Fatalf("failure outcome = %q, want incomplete", failure.Outcome())
	}
	if strings.Contains(failure.Detail(), "host changes were rolled back") {
		t.Fatalf("failure detail = %q, want no whole-apply rollback claim", failure.Detail())
	}
	if _, statErr := os.Lstat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("managed MCP config remained after rollback: %v", statErr)
	}
	if _, statErr := os.Stat(piProviderPackagePath(root)); statErr != nil {
		t.Fatalf("provider effect did not remain after managed rollback: %v", statErr)
	}
}

func TestProviderReplanPreservesAbandonedFileSetResidue(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	paths := applyTestPaths(t, root)
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			writePiProviderInstallation(t, root, "2.15.0")
			plantAbandonedFileSetResidue(t, paths.StateDir)
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err == nil || !errors.Is(err, fileset.ErrAbandonedFileSetResidue) {
		t.Fatalf("error = %v, want ErrAbandonedFileSetResidue", err)
	}
	failure := ClassifyFailure(err, result)
	if failure.Reason() != FailureReasonAbandonedFileSetResidue {
		t.Fatalf("reason = %q, want %q", failure.Reason(), FailureReasonAbandonedFileSetResidue)
	}
	if strings.Contains(failure.Detail(), "authorized apply plan changed") ||
		strings.Contains(failure.Detail(), "authoritative inputs changed") ||
		strings.Contains(failure.Detail(), "rerun") {
		t.Fatalf("detail = %q, want preserve-residue guidance not stale-plan retry", failure.Detail())
	}
}

func plantAbandonedFileSetResidue(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	residue := filepath.Join(stateDir, ".daem-tmp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := os.Mkdir(residue, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteRejectsUnavailableProviderRecoveryProvenanceBeforeEffects(t *testing.T) {
	_, manifestPath := writePiProviderMCPFixture(t)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	planned := prepared.lifecycle.planned
	if planned.projectRoot == nil {
		t.Fatal("provider plan did not retain its non-nil project root")
	}
	statePath := planned.context.Paths.StatefilePath
	recoveryDir := planned.context.Paths.RecoveryDir
	for _, path := range []string{statePath, recoveryDir} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Fatalf("pre-execution path %q exists: %v", path, statErr)
		}
	}

	providerCalls := 0
	provenanceChecks := 0
	result, err := executeWithDependencies(t.Context(), prepared, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				providerCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	}, executeDependencies{
		recoveryProvenancePreflight: func(authority rootedpath.Authority) error {
			provenanceChecks++
			return rootedpath.NewBoundaryFailure(
				rootedpath.FailureRecoveryEvidenceUnavailable,
				authority.PhysicalRoot(),
				"injected unavailable durable recovery evidence",
				errors.New("injected recovery evidence failure"),
			)
		},
	})
	var failure *rootedpath.Failure
	if !errors.As(err, &failure) ||
		failure.Kind() != rootedpath.FailureRecoveryEvidenceUnavailable {
		t.Fatalf("ExecuteWithOptions error = %v, want unavailable recovery evidence", err)
	}
	if provenanceChecks != 1 || providerCalls != 0 || result.ExecutionAttempted {
		t.Fatalf(
			"provenance checks/provider calls/execution attempted = %d/%d/%t, want 1/0/false",
			provenanceChecks,
			providerCalls,
			result.ExecutionAttempted,
		)
	}
	if len(result.HostRouteAttempts) != 0 {
		t.Fatalf("HostRouteAttempts = %#v, want none", result.HostRouteAttempts)
	}
	for _, path := range []string{statePath, recoveryDir} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Fatalf("post-failure path %q exists: %v", path, statErr)
		}
	}
}

func TestExecuteReservesCompleteStateDirEnvelopeBeforeProviderInvocation(t *testing.T) {
	_, manifestPath := writePiProviderMCPFixture(t)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	planned := prepared.lifecycle.planned
	providerCalls := 0
	reservationCalls := 0
	result, err := executeWithDependencies(t.Context(), prepared, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				providerCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true}
			},
		}),
	}, executeDependencies{
		reserveForwardEffects: func(
			_ recoverygate.EffectAuthority,
			structure operationplan.EffectStructure,
			demand operationplan.Demand,
		) (*recoverygate.ForwardEffectAuthority, error) {
			reservationCalls++
			alternatives, alternativesErr := structure.DemandAlternatives()
			if alternativesErr != nil || len(alternatives) == 0 {
				t.Fatalf("forward effect structure alternatives = %d, %v", len(alternatives), alternativesErr)
			}
			if demand.EnsureCalls() != 2 || demand.BarrierValidationCalls() != 3 ||
				demand.DescendantPath() != planned.assessment.StatePath ||
				demand.DescendantValidations() == 0 || demand.DescendantFileCommits() == 0 {
				t.Fatalf("forward StateDir demand = %#v, want provider and final envelope", demand)
			}
			return nil, errors.New("injected complete operation capacity refusal")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "injected complete operation capacity refusal") {
		t.Fatalf("ExecuteWithOptions error = %v, want reservation refusal", err)
	}
	if reservationCalls != 1 || providerCalls != 0 || result.ExecutionAttempted {
		t.Fatalf(
			"reservation/provider/execution = %d/%d/%t, want 1/0/false",
			reservationCalls,
			providerCalls,
			result.ExecutionAttempted,
		)
	}
	for _, path := range []string{planned.assessment.StatePath, planned.context.Paths.RecoveryDir} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Fatalf("pre-effect reservation failure created %q: %v", path, statErr)
		}
	}
}

func TestPrepareMCPProviderPrerequisiteActionsSkipsRecoveryPreflightWithoutEffects(t *testing.T) {
	preflightCalls := 0
	actions, err := prepareMCPProviderPrerequisiteActions(
		commandPlan{},
		func(rootedpath.Authority) error {
			preflightCalls++
			return errors.New("unexpected recovery preflight")
		},
	)
	if err != nil {
		t.Fatalf("prepare actions returned error without provider effects: %v", err)
	}
	if len(actions) != 0 || preflightCalls != 0 {
		t.Fatalf("provider actions/preflight calls = %#v/%d, want none/0", actions, preflightCalls)
	}
}

func TestExecuteDoesNotProjectPiMCPConfigWhenProviderPostconditionIsAbsent(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err == nil {
		t.Fatal("ExecuteWithOptions error = nil, want provider postcondition failure")
	}
	if len(result.HostRouteAttempts) != 1 {
		t.Fatalf("HostRouteAttempts = %#v, want failed provider attempt", result.HostRouteAttempts)
	}
	if _, statErr := os.Lstat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("Pi MCP config exists after failed provider postcondition: %v", statErr)
	}
}

func TestValidatePostProviderPlanRequiresSettledProviderRelation(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	initial, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("initial PlanWrite returned error: %v", err)
	}
	if _, err := ExecuteWithOptions(t.Context(), initial, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				writePiProviderInstallation(t, root, "2.15.0")
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	}); err != nil {
		t.Fatalf("initial ExecuteWithOptions returned error: %v", err)
	}

	planned, err := PlanWrite(t.Context(), CommandInput{
		ManifestPath: manifestPath,
	})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	defer func() {
		if err := planned.Close(); err != nil {
			t.Fatalf("close prepared write: %v", err)
		}
	}()
	postProviderPlan := planned.lifecycle.planned
	if len(postProviderPlan.assessment.MCPProviders) != 1 {
		t.Fatalf(
			"MCP provider prerequisites = %#v, want one",
			postProviderPlan.assessment.MCPProviders,
		)
	}

	provider := postProviderPlan.assessment.MCPProviders[0].Observation().Carrier()
	var providerAction reconcile.RelationAction
	found := false
	for _, action := range postProviderPlan.assessment.Reconciliation.Relations() {
		if action.CarrierIdentity().ExactEqual(provider) {
			providerAction = action
			found = true
			break
		}
	}
	if !found || providerAction.Kind() != reconcile.ActionNoOp {
		t.Fatalf(
			"provider relation action = %#v found=%t, want settled no-op",
			providerAction,
			found,
		)
	}

	unavailable, err := observerelation.NewInventory(observerelation.InventorySpec{
		Availability: observerelation.InventoryUnavailable,
		Freshness:    observerelation.EvidenceFresh,
	})
	if err != nil {
		t.Fatalf("NewInventory returned error: %v", err)
	}
	degraded, err := reconcile.NewRelationAction(reconcile.RelationActionInput{
		CarrierIdentity: providerAction.CarrierIdentity(),
		RouteRequest:    providerAction.RouteRequest(),
		Correlation: observerelation.Correlate(
			providerAction.ExpectedRelation(),
			unavailable,
		),
		RouteAdmission: providerAction.RouteAdmission(),
	})
	if err != nil {
		t.Fatalf("NewRelationAction returned error: %v", err)
	}
	if degraded.Kind() != reconcile.ActionObserveOnly {
		t.Fatalf("degraded relation kind = %q, want observe_only", degraded.Kind())
	}

	postProviderPlan.assessment.Reconciliation = reconciliationWithRelations(t, degraded)
	if err := validatePostProviderPlan(postProviderPlan); err == nil ||
		!strings.Contains(err.Error(), "not settled") ||
		!strings.Contains(err.Error(), "observe_only") {
		t.Fatalf(
			"validatePostProviderPlan error = %v, want unsettled observe-only provider relation",
			err,
		)
	}

	postProviderPlan.assessment.Reconciliation = reconciliationWithRelations(t)
	if err := validatePostProviderPlan(postProviderPlan); err == nil ||
		!strings.Contains(err.Error(), "absent after prerequisite execution") {
		t.Fatalf(
			"validatePostProviderPlan error = %v, want missing provider relation",
			err,
		)
	}
}

func TestExecuteReplaysPiProviderInstallAfterManualArtifactDeletion(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	initial, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("initial PlanWrite returned error: %v", err)
	}
	initialExecutor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			writePiProviderInstallation(t, root, "2.15.0")
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})
	if _, err := ExecuteWithOptions(t.Context(), initial, ExecuteOptions{
		HostRouteExecutor: initialExecutor,
	}); err != nil {
		t.Fatalf("initial ExecuteWithOptions returned error: %v", err)
	}
	if err := os.RemoveAll(piProviderPackagePath(root)); err != nil {
		t.Fatalf("remove provider package: %v", err)
	}

	calls := 0
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			calls++
			writePiProviderPackage(t, root, "2.16.0")
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})
	retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("retry PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), retry, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err != nil {
		t.Fatalf("retry ExecuteWithOptions returned error: %v", err)
	}
	if calls != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf("provider replay calls=%d attempts=%#v, want one", calls, result.HostRouteAttempts)
	}
	if result.MCPProjections[0].Provider().Version() != "2.16.0" {
		t.Fatalf(
			"provider version = %q, want freshly restored 2.16.0",
			result.MCPProjections[0].Provider().Version(),
		)
	}
}

func TestExecuteAcceptsMappedPiProviderUpdateWithoutRouteReplay(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	writePiProviderInstallation(t, root, "2.99.0")
	calls := 0
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			calls++
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{
		ManifestPath:           manifestPath,
		ManageUnmanagedMatches: true,
	})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err != nil {
		t.Fatalf("ExecuteWithOptions returned error: %v", err)
	}
	if calls != 0 || len(result.HostRouteAttempts) != 0 {
		t.Fatalf("mapped provider update invoked route: calls=%d attempts=%#v", calls, result.HostRouteAttempts)
	}
	if result.MCPProjections[0].Provider().Version() != "2.99.0" {
		t.Fatalf("provider version = %q, want 2.99.0", result.MCPProjections[0].Provider().Version())
	}
}

func TestPlanWriteBlocksUnmappedPiProviderBeforeConfigMutation(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	writePiProviderInstallation(t, root, "3.0.0")
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)

	result, err := PlanWrite(t.Context(), CommandInput{
		ManifestPath:           manifestPath,
		ManageUnmanagedMatches: true,
	})
	if err == nil || !strings.Contains(err.Error(), "provider_version_incompatible") {
		t.Fatalf("PlanWrite error = %v, want incompatible provider blocker", err)
	}
	if len(result.MCPProjections) != 1 ||
		result.MCPProjections[0].Provider().Version() != "3.0.0" {
		t.Fatalf("MCPProjections = %#v, want exact incompatible version", result.MCPProjections)
	}
	if _, statErr := os.Lstat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("Pi MCP config exists after incompatible planning: %v", statErr)
	}
}

func TestExecuteCoalescesOnePiProviderRouteAcrossMultipleMCPConsumers(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixtureWithServers(t, `
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["context7.js"]

[[mcp_server]]
name = "search"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["search.js"]
`)
	calls := 0
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			calls++
			writePiProviderInstallation(t, root, "2.15.0")
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err != nil {
		t.Fatalf("ExecuteWithOptions returned error: %v", err)
	}
	if calls != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf(
			"provider calls=%d attempts=%#v, want one shared route",
			calls,
			result.HostRouteAttempts,
		)
	}
	if len(result.MCPProjections) != 2 {
		t.Fatalf("MCPProjections = %#v, want two consumers", result.MCPProjections)
	}
}

func TestExecuteStopsProviderRoutesAfterDeclarationChanges(t *testing.T) {
	root := newApplyCarrierFixtureRoot(t)
	agentRoot := filepath.Join(root, "custom-pi-agent")
	t.Setenv("PI_CODING_AGENT_DIR", agentRoot)
	manifestPath := filepath.Join(root, "daem.toml")
	writeApplyFile(t, manifestPath, `version = 1
targets = ["pi"]

[[extension]]
id = "pi-mcp-adapter-project"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

[[extension]]
id = "pi-mcp-adapter-global"
carrier = "pi-package"
targets = ["pi"]
scope = "global"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

[[mcp_server]]
name = "project-context"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["project.js"]

[[mcp_server]]
name = "global-context"
targets = ["pi"]
scope = "global"
transport = "stdio"
command = "node"
args = ["global.js"]
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: manifestPath,
	}); err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}
	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}

	calls := 0
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			calls++
			writePiProviderInstallation(t, root, "2.15.0")
			writeApplyFile(
				t,
				filepath.Join(agentRoot, "settings.json"),
				`{"packages":["`+piProviderSource+`"]}`,
			)
			writeApplyFile(
				t,
				filepath.Join(
					agentRoot,
					"npm",
					"node_modules",
					"pi-mcp-adapter",
					"package.json",
				),
				`{"name":"pi-mcp-adapter","version":"2.15.0"}`,
			)
			content, readErr := os.ReadFile(manifestPath)
			if readErr != nil {
				t.Fatalf("read manifest: %v", readErr)
			}
			writeApplyFile(t, manifestPath, string(content)+"\n# changed between routes\n")
			return subprocess.CommandResult{
				Started: true, HasExitCode: true, ExitCode: 0,
			}
		},
	})

	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		PlanWasDisclosed:  true,
		HostRouteExecutor: executor,
	})
	var stale mutation.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
	}
	if calls != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf(
			"provider calls=%d attempts=%#v, want one route before stale stop",
			calls,
			result.HostRouteAttempts,
		)
	}
}

func TestExecuteInstallsGlobalPiMCPProviderAtCustomAgentRoot(t *testing.T) {
	root, agentRoot, manifestPath := writeGlobalPiProviderMCPFixture(t)
	carrierRegistryPath := isolatedApplyCarrierRegistryPath(t, root)
	if _, err := os.Lstat(carrierRegistryPath); !os.IsNotExist(err) {
		t.Fatalf("isolated carrier registry existed before apply: %v", err)
	}
	var requests []subprocess.CommandRequest
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			requests = append(requests, request)
			writeApplyFile(
				t,
				filepath.Join(agentRoot, "settings.json"),
				`{"packages":["`+piProviderSource+`"]}`,
			)
			writeApplyFile(
				t,
				filepath.Join(
					agentRoot,
					"npm",
					"node_modules",
					"pi-mcp-adapter",
					"package.json",
				),
				`{"name":"pi-mcp-adapter","version":"2.15.0"}`,
			)
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if err != nil {
		t.Fatalf("ExecuteWithOptions returned error: %v", err)
	}
	if len(requests) != 1 ||
		requests[0].Command != "pi" ||
		!slices.Equal(requests[0].Args, []string{"install", piProviderSource}) {
		t.Fatalf("global provider route requests = %#v", requests)
	}
	if len(result.MCPProjections) != 1 ||
		result.MCPProjections[0].Provider().Version() != "2.15.0" {
		t.Fatalf("MCPProjections = %#v, want current global provider", result.MCPProjections)
	}
	if _, err := os.Stat(filepath.Join(agentRoot, "mcp.json")); err != nil {
		t.Fatalf("global Pi MCP config was not projected at custom root: %v", err)
	}
	if _, err := os.Stat(carrierRegistryPath); err != nil {
		t.Fatalf("global provider claim was not persisted in the isolated registry: %v", err)
	}
}

func TestExecuteRejectsGlobalPiRootChangeBeforeProviderRoute(t *testing.T) {
	root, _, manifestPath := writeGlobalPiProviderMCPFixture(t)
	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(root, "changed-pi-agent"))
	calls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				calls++
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	reason, classified := mutation.ReasonCodeOf(err)
	if !classified || reason != mutation.ReasonStaleSnapshot {
		t.Fatalf("ExecuteWithOptions error = %v, want stale snapshot", err)
	}
	if calls != 0 || len(result.HostRouteAttempts) != 0 {
		t.Fatalf(
			"changed root provider calls=%d attempts=%#v, want no effect",
			calls,
			result.HostRouteAttempts,
		)
	}
}

func TestExecuteCancellationAfterPiProviderRoutePreventsConfigProjection(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	ctx, cancel := context.WithCancel(t.Context())
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			writePiProviderInstallation(t, root, "2.15.0")
			cancel()
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})

	planned, err := PlanWrite(ctx, CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	result, err := ExecuteWithOptions(ctx, planned, ExecuteOptions{
		HostRouteExecutor: executor,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecuteWithOptions error = %v, want context cancellation", err)
	}
	if len(result.HostRouteAttempts) != 0 {
		t.Fatalf("HostRouteAttempts = %#v, want no falsely completed attempt", result.HostRouteAttempts)
	}
	if _, statErr := os.Lstat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("Pi MCP config exists after cancellation: %v", statErr)
	}
	state := loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json"))
	if len(state.PendingCarrierInstalls()) != 1 {
		t.Fatalf(
			"PendingCarrierInstalls = %#v, want interrupted provider boundary",
			state.PendingCarrierInstalls(),
		)
	}

	retryCalls := 0
	retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("retry PlanWrite returned error: %v", err)
	}
	retryResult, err := ExecuteWithOptions(t.Context(), retry, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				retryCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil {
		t.Fatalf("retry ExecuteWithOptions returned error: %v", err)
	}
	if retryCalls != 0 || len(retryResult.HostRouteAttempts) != 0 {
		t.Fatalf(
			"retry provider calls=%d attempts=%#v, want fresh observation without replay",
			retryCalls,
			retryResult.HostRouteAttempts,
		)
	}
	if _, statErr := os.Stat(configPath); statErr != nil {
		t.Fatalf("Pi MCP config was not projected during recovery retry: %v", statErr)
	}
	state = loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json"))
	if pending := state.PendingCarrierInstalls(); len(pending) != 0 {
		t.Fatalf("retry pending installs = %#v, want exact pending fact retired", pending)
	}
	claims := state.ManagedCarrierClaims()
	if len(claims) != 1 || claims[0].Provenance() != durablecarrier.ClaimProvenanceInstalledObserved {
		t.Fatalf("retry project carrier claims = %#v, want one InstalledObserved claim", claims)
	}
}

func TestExecuteSettlesPendingPiProviderWithoutReplayingConvergedEffects(t *testing.T) {
	root, manifestPath := writePiProviderMCPFixture(t)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	initial, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("initial PlanWrite returned error: %v", err)
	}
	_, err = ExecuteWithOptions(t.Context(), initial, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				writePiProviderInstallation(t, root, "2.15.0")
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil {
		t.Fatalf("initial ExecuteWithOptions returned error: %v", err)
	}
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read converged config: %v", err)
	}
	if err := os.RemoveAll(piProviderPackagePath(root)); err != nil {
		t.Fatalf("remove provider installation: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	interrupted, err := PlanWrite(ctx, CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("interrupted PlanWrite returned error: %v", err)
	}
	_, err = ExecuteWithOptions(ctx, interrupted, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				writePiProviderInstallation(t, root, "2.15.0")
				cancel()
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted ExecuteWithOptions error = %v, want context cancellation", err)
	}
	if got, readErr := os.ReadFile(configPath); readErr != nil || string(got) != string(before) {
		t.Fatalf("interrupted config changed: read error=%v equal=%t", readErr, string(got) == string(before))
	}
	interruptedState := loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json"))
	if pending := interruptedState.PendingCarrierInstalls(); len(pending) != 1 {
		t.Fatalf("interrupted pending installs = %#v, want one", pending)
	}

	retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("retry PlanWrite returned error: %v", err)
	}
	if effects, err := effectpreparation.ManagedPathEffects(retry.Reconciliation.ManagedPaths()); err != nil || len(effects) != 0 {
		t.Fatalf("retry managed path effects = %#v, error = %v, want none", effects, err)
	}
	if effects, err := effectpreparation.AggregateEffects(retry.Reconciliation.Aggregates()); err != nil || len(effects) != 0 {
		t.Fatalf("retry aggregate effects = %#v, error = %v, want none", effects, err)
	}
	retryCalls := 0
	result, err := ExecuteWithOptions(t.Context(), retry, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				retryCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil {
		t.Fatalf("retry ExecuteWithOptions returned error: %v", err)
	}
	if retryCalls != 0 || len(result.HostRouteAttempts) != 0 {
		t.Fatalf("retry provider calls=%d attempts=%#v, want no provider replay", retryCalls, result.HostRouteAttempts)
	}
	if got, err := os.ReadFile(configPath); err != nil || string(got) != string(before) {
		t.Fatalf("retry config changed: read error=%v equal=%t", err, string(got) == string(before))
	}
	state := loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json"))
	if pending := state.PendingCarrierInstalls(); len(pending) != 0 {
		t.Fatalf("retry pending installs = %#v, want none", pending)
	}
	claims := state.ManagedCarrierClaims()
	if len(claims) != 1 || claims[0].Provenance() != durablecarrier.ClaimProvenanceInstalledObserved {
		t.Fatalf("retry project carrier claims = %#v, want one InstalledObserved claim", claims)
	}

	subsequent, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("subsequent PlanWrite returned error: %v", err)
	}
	subsequentCalls := 0
	subsequentResult, err := ExecuteWithOptions(t.Context(), subsequent, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				subsequentCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil {
		t.Fatalf("subsequent ExecuteWithOptions returned error: %v", err)
	}
	if subsequentCalls != 0 || subsequentResult.ExecutionAttempted {
		t.Fatalf("subsequent provider calls = %d, execution attempted = %t, want no-op", subsequentCalls, subsequentResult.ExecutionAttempted)
	}
}

func TestExecuteSettlesPendingGlobalPiProviderWithoutReplay(t *testing.T) {
	for _, withProjectProvider := range []bool{false, true} {
		name := "pending-only"
		if withProjectProvider {
			name = "with-project-provider-install"
		}
		t.Run(name, func(t *testing.T) {
			root, agentRoot, manifestPath := writeGlobalPiProviderMCPFixture(t)
			configPath := filepath.Join(agentRoot, "mcp.json")
			packagePath := filepath.Join(agentRoot, "npm", "node_modules", "pi-mcp-adapter")
			installGlobalProvider := func() {
				writeApplyFile(t, filepath.Join(agentRoot, "settings.json"), `{"packages":["`+piProviderSource+`"]}`)
				writeApplyFile(t, filepath.Join(packagePath, "package.json"), `{"name":"pi-mcp-adapter","version":"2.15.0"}`)
			}
			initial, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
			if err != nil {
				t.Fatal(err)
			}
			initialCalls := 0
			_, err = ExecuteWithOptions(t.Context(), initial, ExecuteOptions{
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
					Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
						initialCalls++
						if request.Command != "pi" || !slices.Equal(request.Args, []string{"install", piProviderSource}) {
							t.Fatalf("global provider request = %#v", request)
						}
						installGlobalProvider()
						return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
					},
				}),
			})
			if err != nil || initialCalls != 1 {
				t.Fatalf("initial global install calls=%d error=%v", initialCalls, err)
			}
			beforeConfig, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			beforeInfo, err := os.Stat(configPath)
			if err != nil {
				t.Fatal(err)
			}
			registryPath := isolatedApplyCarrierRegistryPath(t, root)
			store, err := carrierclaimstore.New(registryPath)
			if err != nil {
				t.Fatal(err)
			}
			initialRegistry, err := store.Load(t.Context())
			if err != nil || len(initialRegistry.Claims()) != 1 {
				t.Fatalf("initial global registry=%#v error=%v", initialRegistry.Claims(), err)
			}
			if err := os.RemoveAll(packagePath); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			interrupted, err := PlanWrite(ctx, CommandInput{ManifestPath: manifestPath})
			if err != nil {
				t.Fatal(err)
			}
			interruptedCalls := 0
			_, err = ExecuteWithOptions(ctx, interrupted, ExecuteOptions{
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
					Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
						interruptedCalls++
						installGlobalProvider()
						cancel()
						return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
					},
				}),
			})
			if !errors.Is(err, context.Canceled) || interruptedCalls != 1 {
				t.Fatalf("interrupted global reinstall calls=%d error=%v", interruptedCalls, err)
			}
			statePath := filepath.Join(root, ".daem", "state.json")
			if pending := loadApplyStatefile(t, statePath).PendingCarrierInstalls(); len(pending) != 1 {
				t.Fatalf("interrupted pending installs=%#v, want one", pending)
			}
			if withProjectProvider {
				manifest, err := os.ReadFile(manifestPath)
				if err != nil {
					t.Fatal(err)
				}
				writeApplyFile(t, manifestPath, string(manifest)+`
[[extension]]
id = "pi-mcp-adapter-project"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

[[mcp_server]]
name = "project-context"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["project.js"]
`)
				if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifestPath}); err != nil {
					t.Fatal(err)
				}
			}
			retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
			if err != nil {
				t.Fatal(err)
			}
			if !withProjectProvider {
				if effects, err := effectpreparation.ManagedPathEffects(retry.Reconciliation.ManagedPaths()); err != nil || len(effects) != 0 {
					t.Fatalf("pending-only managed effects=%#v error=%v", effects, err)
				}
				if effects, err := effectpreparation.AggregateEffects(retry.Reconciliation.Aggregates()); err != nil || len(effects) != 0 {
					t.Fatalf("pending-only aggregate effects=%#v error=%v", effects, err)
				}
			}
			retryCalls := 0
			result, err := ExecuteWithOptions(t.Context(), retry, ExecuteOptions{
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
					Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
						retryCalls++
						if !withProjectProvider || request.Command != "pi" || !slices.Equal(request.Args, []string{"install", piProviderSource, "-l"}) {
							t.Fatalf("unexpected provider replay: %#v", request)
						}
						writePiProviderInstallation(t, root, "2.15.0")
						return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
					},
				}),
			})
			if err != nil {
				t.Fatalf("global pending settlement returned error: %v", err)
			}
			wantCalls := 0
			if withProjectProvider {
				wantCalls = 1
				if _, err := os.Stat(filepath.Join(root, aggregate.PiProjectMCPConfigPath)); err != nil {
					t.Fatal(err)
				}
			}
			if retryCalls != wantCalls || len(result.HostRouteAttempts) != wantCalls || !result.ExecutionAttempted {
				t.Fatalf("retry calls=%d attempts=%d execution=%t", retryCalls, len(result.HostRouteAttempts), result.ExecutionAttempted)
			}
			if pending := loadApplyStatefile(t, statePath).PendingCarrierInstalls(); len(pending) != 0 {
				t.Fatalf("retry pending installs=%#v, want none", pending)
			}
			registry, err := store.Load(t.Context())
			if err != nil || len(registry.Claims()) != 1 ||
				!registry.Claims()[0].SameAcquisition(initialRegistry.Claims()[0]) ||
				registry.Claims()[0].Provenance() != durablecarrier.ClaimProvenanceInstalledObserved {
				t.Fatalf("settled global registry=%#v error=%v", registry.Claims(), err)
			}
			settledFiles := make(map[string][]byte)
			for _, path := range []string{statePath, registryPath} {
				settledFiles[path], err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			subsequent, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
			if err != nil {
				t.Fatal(err)
			}
			result, err = ExecuteWithOptions(t.Context(), subsequent, ExecuteOptions{
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
					Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
						t.Fatal("settled execution replayed a provider")
						return subprocess.CommandResult{}
					},
				}),
			})
			if err != nil || result.ExecutionAttempted {
				t.Fatalf("settled execution attempted=%t error=%v", result.ExecutionAttempted, err)
			}
			for path, before := range settledFiles {
				if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
					t.Fatalf("settled execution changed %q: %v", path, err)
				}
			}
			afterConfig, err := os.ReadFile(configPath)
			if err != nil || string(afterConfig) != string(beforeConfig) {
				t.Fatalf("converged global config changed: %v", err)
			}
			afterInfo, err := os.Stat(configPath)
			if err != nil || !os.SameFile(beforeInfo, afterInfo) || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
				t.Fatalf("converged global config was rewritten: %v", err)
			}
		})
	}
}

func TestExecuteCompletesInterruptedFirstGlobalPiProviderInstall(t *testing.T) {
	root, agentRoot, manifestPath := writeGlobalPiProviderMCPFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	prepared, err := PlanWrite(ctx, CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err = ExecuteWithOptions(ctx, prepared, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				calls++
				writeApplyFile(t, filepath.Join(agentRoot, "settings.json"), `{"packages":["`+piProviderSource+`"]}`)
				writeApplyFile(t, filepath.Join(agentRoot, "npm", "node_modules", "pi-mcp-adapter", "package.json"), `{"name":"pi-mcp-adapter","version":"2.15.0"}`)
				cancel()
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("interrupted first global install calls=%d error=%v", calls, err)
	}
	statePath := filepath.Join(root, ".daem", "state.json")
	if pending := loadApplyStatefile(t, statePath).PendingCarrierInstalls(); len(pending) != 1 {
		t.Fatalf("interrupted pending installs=%#v, want one", pending)
	}
	registryPath := isolatedApplyCarrierRegistryPath(t, root)
	configPath := filepath.Join(agentRoot, "mcp.json")
	for _, path := range []string{registryPath, configPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("interrupted install published %q: %v", path, err)
		}
	}
	retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	noReplay := ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				t.Fatal("retry replayed the installed global provider")
				return subprocess.CommandResult{}
			},
		}),
	}
	capacityErr := errors.New("injected pending settlement capacity refusal")
	beforeState := loadApplyStatefile(t, statePath)
	reservationCalls := 0
	result, err := executeWithDependencies(t.Context(), retry, noReplay, executeDependencies{
		reserveForwardEffects: func(
			_ recoverygate.EffectAuthority,
			_ operationplan.EffectStructure,
			demand operationplan.Demand,
		) (*recoverygate.ForwardEffectAuthority, error) {
			reservationCalls++
			if demand.DescendantPath() != statePath || demand.DescendantValidations() == 0 || demand.DescendantFileCommits() == 0 {
				t.Fatalf("pending promotion demand=%#v, want reserved statefile work", demand)
			}
			return nil, capacityErr
		},
	})
	if !errors.Is(err, capacityErr) || reservationCalls != 1 || result.ExecutionAttempted {
		t.Fatalf("capacity refusal calls=%d attempted=%t error=%v", reservationCalls, result.ExecutionAttempted, err)
	}
	// Format maintenance can precede admission, but cannot settle pending facts.
	if after := loadApplyStatefile(t, statePath); !after.Equal(beforeState) {
		t.Fatal("capacity refusal changed pending state")
	}
	for _, path := range []string{registryPath, configPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("capacity refusal published %q: %v", path, err)
		}
	}
	retry, err = PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	result, err = ExecuteWithOptions(t.Context(), retry, noReplay)
	if err != nil || !result.ExecutionAttempted || len(result.HostRouteAttempts) != 0 {
		t.Fatalf("retry execution=%t attempts=%d error=%v", result.ExecutionAttempted, len(result.HostRouteAttempts), err)
	}
	if pending := loadApplyStatefile(t, statePath).PendingCarrierInstalls(); len(pending) != 0 {
		t.Fatalf("retry pending installs=%#v, want none", pending)
	}
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.Claims()) != 1 || registry.Claims()[0].Provenance() != durablecarrier.ClaimProvenanceInstalledObserved {
		t.Fatalf("retry global registry=%#v error=%v", registry.Claims(), err)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatal(err)
	}
	subsequent, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	result, err = ExecuteWithOptions(t.Context(), subsequent, noReplay)
	if err != nil || result.ExecutionAttempted {
		t.Fatalf("settled execution attempted=%t error=%v", result.ExecutionAttempted, err)
	}
}

func TestPlanWriteBlocksUnobservablePiProviderBeforeConfigMutation(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*testing.T, string)
	}{
		{
			name: "malformed package manifest",
			prepare: func(t *testing.T, root string) {
				writePiProviderInstallation(t, root, "2.15.0")
				writeApplyFile(
					t,
					filepath.Join(piProviderPackagePath(root), "package.json"),
					`{"name":"pi-mcp-adapter","version":`,
				)
			},
		},
		{
			name: "symlinked package manifest",
			prepare: func(t *testing.T, root string) {
				writePiProviderInstallation(t, root, "2.15.0")
				manifestPath := filepath.Join(piProviderPackagePath(root), "package.json")
				if err := os.Remove(manifestPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "outside.json"), manifestPath); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root, manifestPath := writePiProviderMCPFixture(t)
			test.prepare(t, root)
			configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)

			result, err := PlanWrite(t.Context(), CommandInput{
				ManifestPath:           manifestPath,
				ManageUnmanagedMatches: true,
			})
			if err == nil || !strings.Contains(err.Error(), "provider_version_unobserved") {
				t.Fatalf("PlanWrite error = %v, want unobserved provider blocker", err)
			}
			if len(result.MCPProjections) != 1 ||
				result.MCPProjections[0].Provider().Version() != "" {
				t.Fatalf("MCPProjections = %#v, want redaction-safe unobserved state", result.MCPProjections)
			}
			if _, statErr := os.Lstat(configPath); !os.IsNotExist(statErr) {
				t.Fatalf("Pi MCP config exists after unsafe provider planning: %v", statErr)
			}
		})
	}
}

func writePiProviderMCPFixture(t *testing.T) (string, string) {
	t.Helper()
	return writePiProviderMCPFixtureWithServers(t, `
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
`)
}

func writePiProviderMCPFixtureWithServers(
	t *testing.T,
	servers string,
) (string, string) {
	t.Helper()
	root := t.TempDir()
	manifestPath := filepath.Join(root, "daem.toml")
	writeApplyFile(t, manifestPath, `version = 1
targets = ["pi"]

[[extension]]
id = "pi-mcp-adapter-project"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

`+servers)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: manifestPath,
	}); err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}
	return root, manifestPath
}

func writeGlobalPiProviderMCPFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := newApplyCarrierFixtureRoot(t)
	agentRoot := filepath.Join(root, "custom-pi-agent")
	t.Setenv("PI_CODING_AGENT_DIR", agentRoot)
	manifestPath := filepath.Join(root, "daem.toml")
	writeApplyFile(t, manifestPath, `version = 1
targets = ["pi"]

[[extension]]
id = "pi-mcp-adapter-global"
carrier = "pi-package"
targets = ["pi"]
scope = "global"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "global"
transport = "stdio"
command = "node"
args = ["server.js"]
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: manifestPath,
	}); err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}
	return root, agentRoot, manifestPath
}

func writePiProviderInstallation(t *testing.T, root string, version string) {
	t.Helper()
	writeApplyFile(
		t,
		filepath.Join(root, ".pi", "settings.json"),
		`{"packages":["`+piProviderSource+`"]}`,
	)
	writePiProviderPackage(t, root, version)
}

func writePiProviderPackage(t *testing.T, root string, version string) {
	t.Helper()
	writeApplyFile(
		t,
		filepath.Join(piProviderPackagePath(root), "package.json"),
		`{"name":"pi-mcp-adapter","version":"`+version+`"}`,
	)
}

func piProviderPackagePath(root string) string {
	return filepath.Join(root, ".pi", "npm", "node_modules", "pi-mcp-adapter")
}
