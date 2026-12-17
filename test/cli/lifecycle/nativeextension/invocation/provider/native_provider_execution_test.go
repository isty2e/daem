//go:build darwin || linux

package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestNativePiAdapterMCPWithManagedKeys(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, reinstall := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reinstall=%t", scope, reinstall), func(t *testing.T) {
				fixture := newNativePiAdapterFixture(t, scope, reinstall)
				fixture.Require(t, "status", "--json")
				if _, err := applyworkflow.PlanDryRun(t.Context(), applyworkflow.CommandInput{ManifestPath: fixture.Manifest}); err != nil {
					t.Fatal("package/native schedule admission", err)
				}
				fixture.Require(t, "apply", "--yes", "--json")
				var settings struct {
					Theme    string   `json:"theme"`
					Packages []string `json:"packages"`
				}
				if err := json.Unmarshal(testkit.ReadFile(t, fixture.Settings), &settings); err != nil || settings.Theme != "fixture-theme" {
					t.Fatal("adapter application lost its selected key", err)
				}
				var config struct {
					Servers map[string]struct {
						Args []string `json:"args"`
					} `json:"mcpServers"`
				}
				mcpPath := filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")
				if err := json.Unmarshal(testkit.ReadFile(t, mcpPath), &config); err != nil || len(config.Servers["context7"].Args) != 1 || config.Servers["context7"].Args[0] != "updated-server.js" {
					t.Fatal("Pi MCP did not publish after package installation", err)
				}
				expectedCalls := "package\n"
				if reinstall {
					expectedCalls += "package\n"
					if row := fixture.LaunchProtection(t); row.Phase() != ownership.ProtectionBound {
						t.Fatal("package was not bound to its durable protection before release")
					}
					var before struct {
						Theme string `json:"theme"`
					}
					if err := json.Unmarshal(testkit.ReadFile(t, fixture.BeforeCommand), &before); err != nil || before.Theme != "fixture-theme" {
						t.Fatal("package installation preceded selected key settlement", err)
					}
				}
				fixture.Require(t, "status", "--check", "--json")
				fixture.Require(t, "apply", "--yes", "--json")
				testkit.AssertFileContent(t, fixture.Calls, expectedCalls)
				testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
			})
		}
	}
}

func TestNativePiAdapterPackageWorkflow(t *testing.T) {
	fixture := newNativePiAdapterFixture(t, target.ScopeProject, true)
	planned, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: fixture.Manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyworkflow.ExecuteWithOptions(t.Context(), planned, applyworkflow.ExecuteOptions{}); err != nil {
		t.Fatal("package workflow", err)
	}
}

func TestNativePiAdapterPackageDefersNewOutputConflict(t *testing.T) {
	fixture := newNativePiAdapterFixture(t, target.ScopeProject, true)
	fixture.AddInstructions(t, "declared instructions\n")
	t.Setenv("DAEM_TEST_PACKAGE_FAULT", "instructions")

	code, stdout, stderr := fixture.Run("apply", "--ignore", "--yes", "--json")
	if code != 0 {
		t.Fatalf("package/suffix exit=%d: %s %s", code, stdout, stderr)
	}
	report := clijson.DecodeApplyResult(t, []byte(stdout))
	if report.HasErrors || report.Selection != "ready" || len(report.DeferredOutputs) != 1 ||
		!report.DeferredOutputs[0].Late || report.DeferredOutputs[0].Destination != "AGENTS.md" || len(report.HostRouteAttempts) != 1 {
		t.Fatalf("package settlement and deferral were not reported separately: %s", stdout)
	}
	testkit.AssertFileContent(t, filepath.Join(fixture.Workspace, "AGENTS.md"), "host instructions\n")
	if !bytes.Contains(testkit.ReadFile(t, filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")), []byte("updated-server.js")) {
		t.Fatal("the independent MCP output did not apply")
	}
	fixture.LaunchProtection(t)
	testkit.AssertFileContent(t, fixture.Calls, "package\npackage\n")
	testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
}

func TestNativePiAdapterGlobalPendingCompletionWorkflow(t *testing.T) {
	fixture := newNativePiAdapterFixture(t, target.ScopeGlobal, true)
	t.Setenv("DAEM_TEST_PACKAGE_FAULT", "key")
	planned, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: fixture.Manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyworkflow.ExecuteWithOptions(t.Context(), planned, applyworkflow.ExecuteOptions{}); err == nil {
		t.Fatal("bad key did not stop package execution")
	}
	t.Setenv("DAEM_TEST_PACKAGE_FAULT", "")
	testkit.WriteFile(t, filepath.Dir(fixture.Settings), "settings.json", `{"theme":"fixture-theme","foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}`)
	planned, err = applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: fixture.Manifest})
	if err != nil {
		t.Fatal("global pending completion admission", err)
	}
	if _, err := applyworkflow.ExecuteWithOptions(t.Context(), planned, applyworkflow.ExecuteOptions{}); err != nil {
		t.Fatal("global pending completion execution", err)
	}
}

func TestNativePiAdapterPackageFailuresStopMCPAndRetainActualEffects(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, fault := range []string{"nonzero", "key", "outside", "malformed", "mode"} {
			t.Run(string(scope)+"/"+fault, func(t *testing.T) {
				fixture := newNativePiAdapterFixture(t, scope, true)
				mcpPath := filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")
				beforeMCP := testkit.ReadFile(t, mcpPath)
				beforeMode, err := os.Stat(fixture.Settings)
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("DAEM_TEST_PACKAGE_FAULT", fault)
				if code, stdout, stderr := fixture.Run("apply", "--yes", "--json"); code == 0 {
					t.Fatalf("failed package allowed MCP publication: %s %s", stdout, stderr)
				}
				fixture.LaunchProtection(t)
				testkit.AssertFileContent(t, mcpPath, string(beforeMCP))
				testkit.AssertFileContent(t, os.Getenv("DAEM_TEST_MCP_BEFORE"), string(beforeMCP))
				actual := testkit.ReadFile(t, fixture.Settings)
				if fault == "key" && !bytes.Contains(actual, []byte(`"host-changed"`)) || fault == "outside" && !bytes.Contains(actual, []byte(`"retained":false`)) || fault == "malformed" && string(actual) != "[" {
					t.Fatal("package installation silently repaired host content", string(actual))
				}
				afterMode, err := os.Stat(fixture.Settings)
				if err != nil || afterMode.Mode().Perm()&^beforeMode.Mode().Perm() != 0 {
					t.Fatal("package left widened access bits", err)
				}

				t.Setenv("DAEM_TEST_PACKAGE_FAULT", "")
				packages := `["npm:pi-mcp-adapter@^2.13.0"]`
				if fault == "nonzero" {
					packages = `[]`
				}
				testkit.WriteFile(t, filepath.Dir(fixture.Settings), "settings.json", fmt.Sprintf(`{"theme":"fixture-theme","foreign":{"retained":true},"packages":%s}`, packages))
				fixture.Require(t, "apply", "--yes", "--json")
				fixture.Require(t, "status", "--check", "--json")
				expectedCalls := "package\npackage\n"
				if fault == "nonzero" {
					expectedCalls += "package\n"
				}
				testkit.AssertFileContent(t, fixture.Calls, expectedCalls)
				testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
			})
		}
	}
}

func TestNativePiAdapterMissingArtifactDoesNotTriggerServerRepair(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := newNativePiAdapterFixture(t, scope, false)
			packageRoot := filepath.Join(filepath.Dir(fixture.Settings), "npm", "node_modules", "pi-mcp-adapter")
			if err := os.Remove(filepath.Join(packageRoot, "package.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(packageRoot); err != nil {
				t.Fatal(err)
			}
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertPathMissing(t, packageRoot)
			fixture.Require(t, "status", "--check", "--json")
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func TestNativePiAdapterPackageSuffixProcessLossDoesNotReplayInstall(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, boundary := range []string{"host", "state"} {
			t.Run(string(scope)+"/"+boundary, func(t *testing.T) {
				fixture := newNativePiAdapterFixture(t, scope, true)
				mcpPath := filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")
				before := testkit.ReadFile(t, mcpPath)
				code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, nativefixture.RecoveryFixture{Manifest: fixture.Manifest, Destination: mcpPath}, "native-ordinary-"+boundary, "apply", "--yes")
				if code != nativefixture.RecoveryExit {
					t.Fatalf("package suffix missed process-loss boundary: %d %s %s", code, stdout, stderr)
				}
				fixture.LaunchProtection(t)
				fixture.Require(t, "recover", "--dry-run")
				fixture.Require(t, "recover", "--yes")
				if boundary == "host" {
					requireRestoredMCPDocument(t, mcpPath, before)
				}
				fixture.Require(t, "apply", "--yes", "--json")
				fixture.Require(t, "status", "--check", "--json")
				testkit.AssertFileContent(t, fixture.Calls, "package\npackage\n")
				testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
			})
		}
	}
}

func TestNativePiAdapterPackageSuffixReturnedErrorsKeepAttempt(t *testing.T) {
	for _, boundary := range []string{"return-error", "return-state-error"} {
		t.Run(boundary, func(t *testing.T) {
			fixture := newNativePiAdapterFixture(t, target.ScopeProject, true)
			mcpPath := filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")
			before := testkit.ReadFile(t, mcpPath)
			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, nativefixture.RecoveryFixture{Manifest: fixture.Manifest, Destination: mcpPath}, "native-ordinary-"+boundary, "apply", "--yes", "--json")
			if code == 0 || code == nativefixture.RecoveryExit {
				t.Fatalf("expected returned MCP publication error: %d %s %s", code, stdout, stderr)
			}
			var result struct {
				ActionCount int `json:"action_count"`
				Attempts    []struct {
					Class    string `json:"result_class"`
					ExitCode *int   `json:"exit_code"`
				} `json:"host_route_attempts"`
			}
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatal(err)
			}
			expectedCount := 1
			if boundary == "return-state-error" {
				expectedCount = 2
			} else {
				requireRestoredMCPDocument(t, mcpPath, before)
			}
			if result.ActionCount != expectedCount || len(result.Attempts) != 1 || result.Attempts[0].Class != "attempted_observed_present" || result.Attempts[0].ExitCode == nil || *result.Attempts[0].ExitCode != 0 {
				t.Fatalf("MCP failure lost actual retained work or the completed package: %s", stdout)
			}
			fixture.Require(t, "apply", "--yes", "--json")
			fixture.Require(t, "status", "--check", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\npackage\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func requireRestoredMCPDocument(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := configdocument.Parse(t.Context(), testkit.ReadFile(t, path), configdocument.JSON, nativefixture.LifecycleLimits())
	if err != nil {
		t.Fatal("MCP restoration returned invalid JSON", err)
	}
	before, err := configdocument.Parse(t.Context(), expected, configdocument.JSON, nativefixture.LifecycleLimits())
	if err != nil {
		t.Fatal(err)
	}
	actualRoot, _, err := actual.Lookup(output.KeyPath{})
	if err != nil {
		t.Fatal(err)
	}
	beforeRoot, _, err := before.Lookup(output.KeyPath{})
	if err != nil || !actualRoot.Equal(beforeRoot) {
		t.Fatal("MCP restoration changed complete native document meaning", err)
	}
}

func TestNativePiAdapterFirstInstallWithKeysAndPendingRetry(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, failKey := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/key-failure=%t", scope, failKey), func(t *testing.T) {
				fixture := prepareNativePiAdapterFixture(t, scope)
				declareNativePiAdapterKeys(t, fixture, scope)
				if failKey {
					t.Setenv("DAEM_TEST_PACKAGE_FAULT", "key")
				}
				code, stdout, stderr := fixture.Run("apply", "--yes", "--json")
				if failKey {
					if code == 0 {
						t.Fatal("first package changed selected key without refusal")
					}
					t.Setenv("DAEM_TEST_PACKAGE_FAULT", "")
					testkit.WriteFile(t, filepath.Dir(fixture.Settings), "settings.json", `{"theme":"fixture-theme","foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}`)
					fixture.Require(t, "apply", "--yes", "--json")
				} else if code != 0 {
					t.Fatalf("first protected package install failed: %d %s %s", code, stdout, stderr)
				}
				fixture.LaunchProtection(t)
				fixture.Require(t, "status", "--check", "--json")
				fixture.Require(t, "apply", "--yes", "--json")
				testkit.AssertFileContent(t, fixture.Calls, "package\n")
				testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
			})
		}
	}
}

func TestNativePiAdapterPackageWithEmptyKeySelection(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := prepareNativePiAdapterFixture(t, scope)
			declareNativePiAdapterKeys(t, fixture, scope)
			testkit.WriteFile(t, fixture.Workspace, "preferences.json", `{}`)
			fixture.Require(t, "lock")
			t.Setenv("DAEM_TEST_PACKAGE_RESULT", `{"foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}`)
			planned, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: fixture.Manifest})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := applyworkflow.ExecuteWithOptions(t.Context(), planned, applyworkflow.ExecuteOptions{}); err != nil {
				t.Fatal("empty key package continuation", err)
			}
			fixture.Require(t, "status", "--check", "--json")
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func TestNativePiAdapterPackagePrecedesLastKeyRetirement(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := newNativePiAdapterFixture(t, scope, false)
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.WriteFile(t, fixture.Workspace, "preferences.json", `{}`)
			testkit.WriteFile(t, filepath.Dir(fixture.Settings), "settings.json", `{"theme":"fixture-theme","foreign":{"retained":true},"packages":[]}`)
			packageRoot := filepath.Join(filepath.Dir(fixture.Settings), "npm", "node_modules", "pi-mcp-adapter")
			if err := os.Remove(filepath.Join(packageRoot, "package.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(packageRoot); err != nil {
				t.Fatal(err)
			}
			fixture.Require(t, "lock")
			fixture.Require(t, "apply", "--yes", "--json")
			fixture.LaunchProtection(t)
			var before, after map[string]json.RawMessage
			if err := json.Unmarshal(testkit.ReadFile(t, fixture.BeforeCommand), &before); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(testkit.ReadFile(t, fixture.Settings), &after); err != nil {
				t.Fatal(err)
			}
			if _, present := before["theme"]; !present {
				t.Fatal("package could not consume the retiring key")
			}
			if _, retained := after["theme"]; retained {
				t.Fatal("retiring key remained after package installation")
			}
			fixture.Require(t, "status", "--check", "--json")
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\npackage\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func TestNativePiAdapterMultipleServersDoNotDuplicatePackageInstall(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := prepareNativePiAdapterFixture(t, scope)
			declareNativePiAdapterKeys(t, fixture, scope)
			body := string(testkit.ReadFile(t, fixture.Manifest)) + fmt.Sprintf("\n[[mcp_server]]\nname='other'\ntargets=['pi']\nscope=%q\ntransport='stdio'\ncommand='node'\nargs=['other.js']\n", scope)
			testkit.WriteFile(t, fixture.Workspace, "daem.toml", body)
			fixture.Require(t, "lock")
			fixture.Require(t, "apply", "--yes", "--json")
			fixture.LaunchProtection(t)
			fixture.Require(t, "status", "--check", "--json")
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func TestNativePiAdapterUnversionedPackageDoesNotAuthorizeReinstall(t *testing.T) {
	fixture := newNativePiAdapterFixture(t, target.ScopeProject, false)
	testkit.WriteFile(t, filepath.Dir(fixture.Settings), "npm/node_modules/pi-mcp-adapter/package.json", `{"name":"pi-mcp-adapter"}`)
	fixture.Require(t, "apply", "--yes", "--json")
	fixture.Require(t, "status", "--check", "--json")
	testkit.AssertFileContent(t, filepath.Join(filepath.Dir(fixture.Settings), "npm/node_modules/pi-mcp-adapter/package.json"), `{"name":"pi-mcp-adapter"}`)
	testkit.AssertFileContent(t, fixture.Calls, "package\n")
	testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
}

func TestNativePiAdapterPackageVersionDoesNotGateMCP(t *testing.T) {
	for _, fault := range []string{"badversion", "unversioned"} {
		t.Run(fault, func(t *testing.T) {
			fixture := newNativePiAdapterFixture(t, target.ScopeProject, true)
			t.Setenv("DAEM_TEST_PACKAGE_FAULT", fault)
			fixture.Require(t, "apply", "--yes", "--json")
			fixture.LaunchProtection(t)
			fixture.Require(t, "status", "--check", "--json")
			if !bytes.Contains(testkit.ReadFile(t, filepath.Join(filepath.Dir(fixture.Settings), "mcp.json")), []byte("updated-server.js")) {
				t.Fatal("package version suppressed the server update")
			}
			testkit.AssertFileContent(t, fixture.Calls, "package\npackage\n")
		})
	}
}

func TestNativePiAdapterPackageThenAnotherProtectedExtension(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := prepareNativePiAdapterFixture(t, scope)
			declareNativePiAdapterKeys(t, fixture, scope)
			fixture.Require(t, "add", "extension", "extra", "npm:@acme/extra@1", "--target", "pi", "--scope", string(scope))
			fixture.Require(t, "lock")
			fixture.Require(t, "apply", "--yes", "--json")
			fixture.LaunchProtection(t)
			fixture.Require(t, "status", "--check", "--json")
			fixture.Require(t, "apply", "--yes", "--json")
			testkit.AssertFileContent(t, fixture.Calls, "package\nextra\n")
			testkit.AssertNoRecoveryArtifacts(t, fixture.Workspace)
		})
	}
}

func prepareNativePiAdapterFixture(t *testing.T, scope target.Scope) nativefixture.PiInvocation {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	base := filepath.Join(workspace, ".pi")
	if scope == target.ScopeGlobal {
		base = os.Getenv("PI_CODING_AGENT_DIR")
	}
	fixture := nativefixture.PiInvocation{Workspace: workspace, Manifest: filepath.Join(workspace, "daem.toml"), Settings: filepath.Join(base, "settings.json"), BeforeCommand: filepath.Join(root, "package-before.json"), Calls: filepath.Join(root, "package-calls")}
	fixture.LaunchState, fixture.LaunchRegistry = filepath.Join(root, "package-state.json"), filepath.Join(root, "package-registry.json")
	body := fmt.Sprintf(`version=1
targets=['pi']
[[extension]]
id='adapter-package'
carrier='pi-package'
targets=['pi']
scope=%q
source={ host_source='npm:pi-mcp-adapter@^2.13.0' }
[[mcp_server]]
name='context7'
targets=['pi']
scope=%q
transport='stdio'
command='node'
args=['server.js']
`, scope, scope)
	testkit.WriteFile(t, workspace, "daem.toml", body)
	testkit.WriteFile(t, base, "settings.json", `{"foreign":{"retained":true},"packages":[]}`)
	bin := filepath.Join(root, "bin")
	testkit.WriteFile(t, bin, "pi", `#!/bin/sh
set -eu
[ "$1" = install ] || exit 97
case "$2" in 'npm:pi-mcp-adapter@^2.13.0'|'npm:@acme/extra@1') ;; *) exit 97 ;; esac
if [ "$DAEM_TEST_SCOPE" = project ]; then
  [ "$#" -eq 3 ] && [ "$3" = -l ] || exit 97
else
  [ "$#" -eq 2 ] || exit 97
fi
if [ -f "$DAEM_TEST_SETTINGS" ]; then /bin/cp "$DAEM_TEST_SETTINGS" "$DAEM_TEST_COMMAND_BEFORE"; fi
if [ "$2" = 'npm:@acme/extra@1' ]; then printf 'extra\n' >> "$DAEM_TEST_COMMAND_CALLS"; else printf 'package\n' >> "$DAEM_TEST_COMMAND_CALLS"; fi
if [ "$DAEM_TEST_INSTALL_PHASE" = native ]; then
  /bin/cp .daem/state.json "$DAEM_TEST_LAUNCH_STATE"
  if [ -f "$DAEM_TEST_REGISTRY" ]; then /bin/cp "$DAEM_TEST_REGISTRY" "$DAEM_TEST_LAUNCH_REGISTRY"; fi
  if [ -f "$DAEM_TEST_PACKAGE_BASE/mcp.json" ]; then
    /bin/cp "$DAEM_TEST_PACKAGE_BASE/mcp.json" "$DAEM_TEST_MCP_BEFORE"
  else
    printf 'absent\n' > "$DAEM_TEST_MCP_BEFORE"
  fi
  if [ "$DAEM_TEST_PACKAGE_FAULT" = nonzero ]; then exit 23; fi
fi
if [ "$2" = 'npm:@acme/extra@1' ]; then
  printf '%s\n' '{"theme":"fixture-theme","foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0","npm:@acme/extra@1"]}' > "$DAEM_TEST_SETTINGS"
  exit 0
fi
/bin/mkdir -p "$DAEM_TEST_PACKAGE_BASE/npm/node_modules/pi-mcp-adapter"
printf '%s\n' '{"name":"pi-mcp-adapter","version":"2.15.0"}' > "$DAEM_TEST_PACKAGE_BASE/npm/node_modules/pi-mcp-adapter/package.json"
if [ "$DAEM_TEST_INSTALL_PHASE" = baseline ]; then
  printf '%s\n' '{"foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}' > "$DAEM_TEST_SETTINGS"
else
  printf '%s\n' "$DAEM_TEST_PACKAGE_RESULT" > "$DAEM_TEST_SETTINGS"
  case "$DAEM_TEST_PACKAGE_FAULT" in
    key) printf '%s\n' '{"theme":"host-changed","foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}' > "$DAEM_TEST_SETTINGS" ;;
    outside) printf '%s\n' '{"theme":"fixture-theme","foreign":{"retained":false},"packages":["npm:pi-mcp-adapter@^2.13.0"]}' > "$DAEM_TEST_SETTINGS" ;;
    malformed) printf '[' > "$DAEM_TEST_SETTINGS" ;;
    instructions) printf 'host instructions\n' > AGENTS.md ;;
    mode) /bin/chmod 666 "$DAEM_TEST_SETTINGS" ;;
    badversion) printf '%s\n' '{"name":"pi-mcp-adapter","version":"99.0.0"}' > "$DAEM_TEST_PACKAGE_BASE/npm/node_modules/pi-mcp-adapter/package.json" ;;
    unversioned) printf '%s\n' '{"name":"pi-mcp-adapter"}' > "$DAEM_TEST_PACKAGE_BASE/npm/node_modules/pi-mcp-adapter/package.json" ;;
  esac
fi
`)
	if err := os.Chmod(filepath.Join(bin, "pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DAEM_TEST_SCOPE", string(scope))
	t.Setenv("DAEM_TEST_SETTINGS", fixture.Settings)
	t.Setenv("DAEM_TEST_COMMAND_BEFORE", fixture.BeforeCommand)
	t.Setenv("DAEM_TEST_COMMAND_CALLS", fixture.Calls)
	t.Setenv("DAEM_TEST_PACKAGE_BASE", base)
	t.Setenv("DAEM_TEST_PACKAGE_FAULT", "")
	t.Setenv("DAEM_TEST_PACKAGE_RESULT", `{"theme":"fixture-theme","foreign":{"retained":true},"packages":["npm:pi-mcp-adapter@^2.13.0"]}`)
	t.Setenv("DAEM_TEST_MCP_BEFORE", filepath.Join(root, "mcp-before.json"))
	t.Setenv("DAEM_TEST_LAUNCH_STATE", fixture.LaunchState)
	t.Setenv("DAEM_TEST_LAUNCH_REGISTRY", fixture.LaunchRegistry)
	paths, err := daempaths.Resolve(fixture.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAEM_TEST_REGISTRY", paths.OwnershipRegistryPath)
	t.Setenv("DAEM_TEST_INSTALL_PHASE", "baseline")
	return fixture
}

func newNativePiAdapterFixture(t *testing.T, scope target.Scope, reinstall bool) nativefixture.PiInvocation {
	t.Helper()
	fixture := prepareNativePiAdapterFixture(t, scope)
	base := filepath.Dir(fixture.Settings)
	fixture.Require(t, "lock")
	fixture.Require(t, "apply", "--yes")
	if reinstall {
		testkit.WriteFile(t, base, "settings.json", `{"foreign":{"retained":true},"packages":[]}`)
		if err := os.Remove(filepath.Join(base, "npm", "node_modules", "pi-mcp-adapter", "package.json")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(base, "npm", "node_modules", "pi-mcp-adapter")); err != nil {
			t.Fatal(err)
		}
	}
	declareNativePiAdapterKeys(t, fixture, scope)
	return fixture
}

func declareNativePiAdapterKeys(t *testing.T, fixture nativefixture.PiInvocation, scope target.Scope) {
	t.Helper()
	workspace := fixture.Workspace
	body := fmt.Sprintf(`version=1
targets=['pi']
[[extension]]
id='adapter-package'
carrier='pi-package'
targets=['pi']
scope=%q
source={ host_source='npm:pi-mcp-adapter@^2.13.0' }
[[mcp_server]]
name='context7'
targets=['pi']
scope=%q
transport='stdio'
command='node'
args=['updated-server.js']
[[agent_config]]
id='preferences'
scope=%q
path='settings.json'
source=%q
ownership='keys'
`, scope, scope, scope, filepath.Join(workspace, "preferences.json"))
	testkit.WriteFile(t, workspace, "daem.toml", body)
	testkit.WriteFile(t, workspace, "preferences.json", `{"theme":"fixture-theme"}`)
	t.Setenv("DAEM_TEST_INSTALL_PHASE", "native")
	fixture.Require(t, "lock")
}
