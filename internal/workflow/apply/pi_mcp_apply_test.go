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

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/mutation"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

const piPackageSource = "npm:pi-mcp-adapter@^2.13.0"

func TestExecuteProjectsPiMCPBeforeOrdinaryPackageInstall(t *testing.T) {
	const sourceName = "DAEM_TEST_PI_PACKAGE_MCP_SOURCE"
	t.Setenv(sourceName, "present until package install")
	root, manifestPath := writePiPackageMCPFixtureWithServers(t, `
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
			if _, err := os.Stat(configPath); err != nil {
				t.Fatalf("Pi MCP config missing before package route: %v", err)
			}
			writePiPackageInstallation(t, root, "3.0.0-alpha.1")
			if err := os.Unsetenv(sourceName); err != nil {
				t.Fatalf("unset the runtime source during the package route: %v", err)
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
		!slices.Equal(requests[0].Args, []string{"install", piPackageSource, "-l"}) {
		t.Fatalf("package route requests = %#v", requests)
	}
	if len(result.HostRouteAttempts) != 1 {
		t.Fatalf("HostRouteAttempts = %#v, want one package attempt", result.HostRouteAttempts)
	}
	if !result.ExecutionAttempted {
		t.Fatal("package execution did not report crossing the effect boundary")
	}
	if len(result.MCPProjections) != 1 {
		t.Fatalf("unexpected projections: %#v", result.MCPProjections)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read Pi MCP config after package verification: %v", err)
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

func TestPiMCPDoesNotRepairUnobservedPackageArtifacts(t *testing.T) {
	root, manifest := writePiPackageMCPFixture(t)
	applyInitialPiPackageMCP(t, root, manifest)
	if err := os.RemoveAll(piAdapterInstallationPath(root)); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
			t.Fatal("file management replayed a configured package installation")
			return subprocess.CommandResult{}
		},
	})
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{HostRouteExecutor: executor})
	if err != nil || result.ExecutionAttempted || len(result.HostRouteAttempts) != 0 {
		t.Fatalf("unexpected repair: attempted=%t err=%v", result.ExecutionAttempted, err)
	}
}

func TestPiMCPRemainsPublishedWhenOrdinaryPackageInstallFails(t *testing.T) {
	root, manifest := writePiPackageMCPFixture(t)
	plan, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			calls++
			if request.Command != "pi" || !slices.Equal(request.Args, []string{"install", piPackageSource, "-l"}) {
				t.Fatalf("unexpected request: %v", request)
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 23}
		},
	})
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{HostRouteExecutor: executor})
	if err == nil || calls != 1 || len(result.HostRouteAttempts) != 1 || !result.ExecutionAttempted {
		t.Fatalf("package failure calls=%d attempts=%d err=%v", calls, len(result.HostRouteAttempts), err)
	}
	if _, err := os.Stat(filepath.Join(root, aggregate.PiProjectMCPConfigPath)); err != nil {
		t.Fatal(err)
	}
	if len(loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json")).ManagedAggregates()) != 1 {
		t.Fatal("package failure lost committed management")
	}
}

func TestExecuteReservesCompleteStateDirEnvelopeBeforePackageInvocation(t *testing.T) {
	_, manifestPath := writePiPackageMCPFixture(t)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	planned := prepared.lifecycle.planned
	packageCalls := 0
	reservationCalls := 0
	result, err := executeWithReservation(t.Context(), prepared, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				packageCalls++
				return subprocess.CommandResult{Started: true, HasExitCode: true}
			},
		}),
	}, func(
		_ recoverygate.EffectAuthority,
		structure operationplan.EffectStructure,
		path string,
	) (*recoverygate.ForwardEffectAuthority, error) {
		demand, err := structure.StatefileDemand(path)
		if err != nil {
			t.Fatal(err)
		}
		reservationCalls++
		alternatives, alternativesErr := structure.DemandAlternatives()
		if alternativesErr != nil || len(alternatives) == 0 {
			t.Fatalf("forward effect structure alternatives = %d, %v", len(alternatives), alternativesErr)
		}
		if demand.EnsureCalls() != 1 || demand.BarrierValidationCalls() != 0 ||
			demand.DescendantPath() != planned.assessment.StatePath ||
			demand.DescendantValidations() == 0 || demand.DescendantFileCommits() == 0 {
			t.Fatalf("forward StateDir demand = %#v, want one ordinary envelope", demand)
		}
		return nil, errors.New("injected complete operation capacity refusal")
	})
	if err == nil || !strings.Contains(err.Error(), "injected complete operation capacity refusal") {
		t.Fatalf("ExecuteWithOptions error = %v, want reservation refusal", err)
	}
	if reservationCalls != 1 || packageCalls != 0 || result.ExecutionAttempted {
		t.Fatalf(
			"reservation/package/execution = %d/%d/%t, want 1/0/false",
			reservationCalls,
			packageCalls,
			result.ExecutionAttempted,
		)
	}
	for _, path := range []string{planned.assessment.StatePath, planned.context.Paths.RecoveryDir} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Fatalf("pre-effect reservation failure created %q: %v", path, statErr)
		}
	}
}

func TestExecuteInstallsGlobalPiPackageAtCustomAgentRoot(t *testing.T) {
	root, agentRoot, manifestPath := writeGlobalPiPackageMCPFixture(t)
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
				`{"packages":["`+piPackageSource+`"]}`,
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
		!slices.Equal(requests[0].Args, []string{"install", piPackageSource}) {
		t.Fatalf("global package route requests = %#v", requests)
	}
	if len(result.MCPProjections) != 1 {
		t.Fatalf("unexpected projections: %#v", result.MCPProjections)
	}
	if _, err := os.Stat(filepath.Join(agentRoot, "mcp.json")); err != nil {
		t.Fatalf("global Pi MCP config was not projected at custom root: %v", err)
	}
	if _, err := os.Stat(carrierRegistryPath); err != nil {
		t.Fatalf("global package claim was not persisted in the isolated registry: %v", err)
	}
}

func TestExecuteRejectsGlobalPiRootChangeBeforePackageRoute(t *testing.T) {
	root, _, manifestPath := writeGlobalPiPackageMCPFixture(t)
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
			"changed root package calls=%d attempts=%#v, want no effect",
			calls,
			result.HostRouteAttempts,
		)
	}
}

func TestExecuteCancellationAfterPiPackageRoutePreservesConfigProjection(t *testing.T) {
	root, manifestPath := writePiPackageMCPFixture(t)
	configPath := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	ctx, cancel := context.WithCancel(t.Context())
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			writePiPackageInstallation(t, root, "2.15.0")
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
	if _, statErr := os.Stat(configPath); statErr != nil {
		t.Fatalf("Pi MCP config missing after cancellation: %v", statErr)
	}
	state := loadApplyStatefile(t, filepath.Join(root, ".daem", "state.json"))
	if len(state.PendingCarrierInstalls()) != 1 {
		t.Fatalf(
			"PendingCarrierInstalls = %#v, want interrupted package boundary",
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
			"retry package calls=%d attempts=%#v, want fresh observation without replay",
			retryCalls,
			retryResult.HostRouteAttempts,
		)
	}
	if _, statErr := os.Stat(configPath); statErr != nil {
		t.Fatalf("Pi MCP config lost during recovery retry: %v", statErr)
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

func TestExecuteCompletesInterruptedFirstGlobalPiPackageInstall(t *testing.T) {
	root, agentRoot, manifestPath := writeGlobalPiPackageMCPFixture(t)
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
				writeApplyFile(t, filepath.Join(agentRoot, "settings.json"), `{"packages":["`+piPackageSource+`"]}`)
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
	if _, err := os.Stat(configPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(registryPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted install published registry: %v", err)
	}
	retry, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	noReplay := ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				t.Fatal("retry replayed the installed global package")
				return subprocess.CommandResult{}
			},
		}),
	}
	capacityErr := errors.New("injected pending settlement capacity refusal")
	beforeState := loadApplyStatefile(t, statePath)
	reservationCalls := 0
	result, err := executeWithReservation(t.Context(), retry, noReplay, func(
		_ recoverygate.EffectAuthority,
		structure operationplan.EffectStructure,
		path string,
	) (*recoverygate.ForwardEffectAuthority, error) {
		demand, err := structure.StatefileDemand(path)
		if err != nil {
			t.Fatal(err)
		}
		reservationCalls++
		if demand.DescendantPath() != statePath || demand.DescendantValidations() == 0 || demand.DescendantFileCommits() == 0 {
			t.Fatalf("pending promotion demand=%#v, want reserved statefile work", demand)
		}
		return nil, capacityErr
	})
	if !errors.Is(err, capacityErr) || reservationCalls != 1 || result.ExecutionAttempted {
		t.Fatalf("capacity refusal calls=%d attempted=%t error=%v", reservationCalls, result.ExecutionAttempted, err)
	}
	// Format maintenance can precede admission, but cannot settle pending facts.
	if after := loadApplyStatefile(t, statePath); !after.Equal(beforeState) {
		t.Fatal("capacity refusal changed pending state")
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(registryPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capacity refusal published registry: %v", err)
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

func writePiPackageMCPFixture(t *testing.T) (string, string) {
	t.Helper()
	return writePiPackageMCPFixtureWithServers(t, `
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
`)
}

func writePiPackageMCPFixtureWithServers(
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

func writeGlobalPiPackageMCPFixture(t *testing.T) (string, string, string) {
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

func writePiPackageInstallation(t *testing.T, root string, version string) {
	t.Helper()
	writeApplyFile(
		t,
		filepath.Join(root, ".pi", "settings.json"),
		`{"packages":["`+piPackageSource+`"]}`,
	)
	writePiAdapterMetadata(t, root, version)
}

func writePiAdapterMetadata(t *testing.T, root string, version string) {
	t.Helper()
	writeApplyFile(
		t,
		filepath.Join(piAdapterInstallationPath(root), "package.json"),
		`{"name":"pi-mcp-adapter","version":"`+version+`"}`,
	)
}

func piAdapterInstallationPath(root string) string {
	return filepath.Join(root, ".pi", "npm", "node_modules", "pi-mcp-adapter")
}
