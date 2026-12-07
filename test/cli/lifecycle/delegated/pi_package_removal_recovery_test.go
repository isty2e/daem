package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/target"
)

func TestPiPackageAlreadyAbsentRetiresClaimWithoutHostInvocation(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := newPiRemovalLifecycleFixture(
				t,
				scope,
				"git",
				func(string) string { return "git:github.com/acme/pi-tools@v1" },
			)
			fixture.install(t)
			fixture.removeDeclaration(t)
			fixture.makeSelectedSourceAbsent(t)

			exitCode, stdout, stderr := fixture.runApplyWithRunnerAndFlags(
				t,
				func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
					t.Fatal("already-absent relation invoked Pi")
					return subprocess.CommandResult{}
				},
			)
			if exitCode != 0 || stderr != "" {
				t.Fatalf(
					"apply exitCode=%d stdout=%q stderr=%q",
					exitCode,
					stdout,
					stderr,
				)
			}
			if len(fixture.requests) != 1 {
				t.Fatalf("requests = %#v, want install only", fixture.requests)
			}
			_, rows, found := strings.Cut(stdout, "Apply results:\n")
			if !found || !strings.Contains(rows, "Retired daem record") ||
				!strings.Contains(rows, "extension/tools-managed  pi ("+string(scope)+")") {
				t.Fatalf("apply did not disclose the completed retirement: %s", stdout)
			}
			fixture.assertClaimCount(t, 0)
			fixture.assertRetainedBoundaries(t)
		})
	}
}

func TestPiApplyReportsCommittedRecordRetirementDespiteLaterInstallFailure(t *testing.T) {
	fixture := newPiRemovalLifecycleFixture(t, target.ScopeProject, "git", func(string) string {
		return "git:github.com/acme/pi-tools@v1"
	})
	fixture.install(t)
	fixture.removeDeclaration(t)
	fixture.makeSelectedSourceAbsent(t)
	runExtensionAuthoringCLI(t, "add", "extension", "later", "npm:later-fixture@1.0.0",
		"--manifest", fixture.manifestPath, "--target", "pi", "--scope", "project")

	code, stdout, stderr := fixture.runApplyWithRunnerAndFlags(
		t,
		func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			if len(request.Args) == 0 || request.Args[0] != "install" {
				t.Fatalf("unexpected host work: %#v", request)
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 1}
		},
	)
	if code != 1 || !strings.Contains(stderr, "apply failed:") ||
		!strings.Contains(stderr, "Retired daem record") || !strings.Contains(stderr, "extension/tools-managed") ||
		strings.Contains(stdout, "Apply results:") {
		t.Fatalf("partial apply exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	fixture.assertClaimCount(t, 0)
}

func TestPiApplyReportsCommittedRecordRetirementDespiteLaterRemovalFailure(t *testing.T) {
	fixture := newPiRemovalLifecycleFixture(t, target.ScopeGlobal, "git", func(string) string {
		return "git:github.com/acme/pi-tools@v1"
	})
	fixture.install(t)
	const otherSource = "npm:second-fixture@1.0.0"
	runExtensionAuthoringCLI(t, "add", "extension", "second", otherSource,
		"--manifest", fixture.manifestPath, "--target", "pi", "--scope", "global")

	code, stdout, stderr := fixture.runApplyWithRunner(t, func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
		if len(request.Args) != 2 || request.Args[0] != "install" || request.Args[1] != otherSource {
			t.Fatalf("unexpected fixture install %v", request.Args)
		}
		writePiPackageSettings(t, fixture.selectedSettings, []string{fixture.selectedStoredRef, otherSource, "npm:unrelated@9"})
		return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
	})
	if code != 0 || stderr != "" {
		t.Fatalf("seed second claim: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	fixture.assertClaimCount(t, 2)
	fixture.removeDeclaration(t)
	runExtensionAuthoringCLI(t, "remove", "extension", "second", "--manifest", fixture.manifestPath)
	fixture.makeSelectedSourceAbsent(t)
	writePiPackageSettings(t, fixture.selectedSettings, []string{otherSource, "npm:unrelated@9"})

	code, stdout, stderr = fixture.runApplyWithRunnerAndFlags(t, func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
		if len(request.Args) != 2 || request.Args[0] != "remove" || request.Args[1] != otherSource {
			t.Fatalf("unexpected retirement command %v", request.Args)
		}
		return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 1}
	})
	fixture.assertClaimCount(t, 1)
	_, retired, found := strings.Cut(stderr, "Retired daem record")
	if code != 1 || !strings.Contains(stderr, "apply failed:") || !found ||
		!strings.HasPrefix(strings.TrimSpace(retired), "extension/tools-managed  pi (global)") ||
		strings.Count(stderr, "Retired daem record") != 1 || strings.Contains(stdout, "Apply results:") {
		t.Fatalf("partial retirement exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestPiPackagePartialRemovalSettlesWithoutHostReinvocation(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := newPiRemovalLifecycleFixture(
				t,
				scope,
				"npm",
				func(string) string { return "npm:pi-tools@1.2.3" },
			)
			fixture.install(t)
			fixture.removeDeclaration(t)

			exitCode, stdout, stderr := fixture.runApplyWithRunner(
				t,
				func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
					fixture.assertRequest(t, request, "remove")
					writePiPackageSettings(
						t,
						fixture.selectedSettings,
						[]string{"npm:unrelated@9"},
					)
					return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
				},
			)
			if exitCode != 1 || stderr != "" {
				t.Fatalf(
					"partial apply exitCode=%d stdout=%q stderr=%q, want JSON failure",
					exitCode,
					stdout,
					stderr,
				)
			}
			if !strings.Contains(stdout, "effect_postcondition_unsatisfied") {
				t.Fatalf("partial apply stdout = %q, want unsatisfied effect", stdout)
			}
			fixture.assertClaimCount(t, 1)
			if err := os.RemoveAll(fixture.artifactPath); err != nil {
				t.Fatal(err)
			}

			exitCode, stdout, stderr = fixture.runApplyWithRunnerAndFlags(
				t,
				func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
					t.Fatal("pending settlement reinvoked Pi")
					return subprocess.CommandResult{}
				},
			)
			if exitCode != 0 || stderr != "" {
				t.Fatalf(
					"settlement apply exitCode=%d stdout=%q stderr=%q",
					exitCode,
					stdout,
					stderr,
				)
			}
			_, rows, found := strings.Cut(stdout, "Apply results:\n")
			if !found || !strings.Contains(rows, "Retired daem record") || !strings.Contains(rows, "extension/tools-managed") {
				t.Fatalf("pending removal settled without a confirmed retirement result: %s", stdout)
			}
			if len(fixture.requests) != 2 {
				t.Fatalf("requests = %#v, want install and one remove", fixture.requests)
			}
			fixture.assertClaimCount(t, 0)
			fixture.assertRetainedBoundaries(t)
		})
	}
}

func TestPiPackageFailedAttemptWithVerifiedEffectsConverges(t *testing.T) {
	results := []struct {
		name   string
		result subprocess.CommandResult
	}{
		{
			name: "nonzero",
			result: subprocess.CommandResult{
				Started:     true,
				HasExitCode: true,
				ExitCode:    17,
				Stderr:      "host reported failure after committing removal",
			},
		},
		{
			name: "timeout",
			result: subprocess.CommandResult{
				Started:  true,
				TimedOut: true,
				Err:      context.DeadlineExceeded,
			},
		},
	}
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, result := range results {
			t.Run(string(scope)+"/"+result.name, func(t *testing.T) {
				fixture := newPiRemovalLifecycleFixture(
					t,
					scope,
					"git",
					func(string) string { return "git:github.com/acme/pi-tools@v1" },
				)
				fixture.install(t)
				fixture.removeDeclaration(t)

				exitCode, stdout, stderr := fixture.runApplyWithRunner(
					t,
					func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
						fixture.assertRequest(t, request, "remove")
						fixture.makeSelectedSourceAbsent(t)
						return result.result
					},
				)
				if exitCode != 0 || stderr != "" {
					t.Fatalf(
						"apply exitCode=%d stdout=%q stderr=%q, want verified convergence",
						exitCode,
						stdout,
						stderr,
					)
				}
				if len(fixture.requests) != 2 {
					t.Fatalf("requests = %#v, want install and one remove", fixture.requests)
				}
				fixture.assertClaimCount(t, 0)
				fixture.assertPendingRemovalCount(t, 0)
				fixture.assertRetainedBoundaries(t)
			})
		}
	}
}

func TestPiPackagePartialAndUnsafeEffectsRequireFreshSettlement(t *testing.T) {
	tests := []struct {
		name           string
		sourceKind     string
		source         func(string) string
		beforeRemoval  func(*testing.T, *piRemovalLifecycleFixture)
		effect         func(*testing.T, *piRemovalLifecycleFixture)
		repair         func(*testing.T, *piRemovalLifecycleFixture)
		assertRetained bool
	}{
		{
			name:       "artifact-only",
			sourceKind: "npm",
			source:     func(string) string { return "npm:pi-tools@1.2.3" },
			effect: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.RemoveAll(fixture.artifactPath); err != nil {
					t.Fatal(err)
				}
			},
			repair: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				fixture.makeSelectedSourceAbsent(t)
			},
			assertRetained: true,
		},
		{
			name:       "local-source-mutated",
			sourceKind: "local",
			source:     func(root string) string { return filepath.Join(root, "local-pi-tools") },
			effect: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				writePiPackageSettings(t, fixture.selectedSettings, []string{"npm:unrelated@9"})
				if err := os.WriteFile(fixture.localCanary, []byte("mutated\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			repair: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.WriteFile(fixture.localCanary, []byte("retain me\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			assertRetained: true,
		},
		{
			name:       "settings-malformed",
			sourceKind: "npm",
			source:     func(string) string { return "npm:pi-tools@1.2.3" },
			effect: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.RemoveAll(fixture.artifactPath); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					fixture.selectedSettings,
					[]byte(`{"packages":null}`),
					0o644,
				); err != nil {
					t.Fatal(err)
				}
			},
			repair: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				writePiPackageSettings(t, fixture.selectedSettings, []string{"npm:unrelated@9"})
			},
			assertRetained: true,
		},
		{
			name:       "settings-symlink",
			sourceKind: "npm",
			source:     func(string) string { return "npm:pi-tools@1.2.3" },
			effect: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.RemoveAll(fixture.artifactPath); err != nil {
					t.Fatal(err)
				}
				decoy := filepath.Join(fixture.root, "decoy-settings.json")
				writePiPackageSettings(t, decoy, []string{"npm:unrelated@9"})
				if err := os.Remove(fixture.selectedSettings); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(decoy, fixture.selectedSettings); err != nil {
					t.Fatal(err)
				}
			},
			repair: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.Remove(fixture.selectedSettings); err != nil {
					t.Fatal(err)
				}
				writePiPackageSettings(t, fixture.selectedSettings, []string{"npm:unrelated@9"})
			},
			assertRetained: true,
		},
		{
			name:       "absent-local-source-created",
			sourceKind: "local",
			source:     func(root string) string { return filepath.Join(root, "local-pi-tools") },
			beforeRemoval: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.RemoveAll(filepath.Dir(fixture.localCanary)); err != nil {
					t.Fatal(err)
				}
			},
			effect: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				writePiPackageSettings(t, fixture.selectedSettings, []string{"npm:unrelated@9"})
				if err := os.MkdirAll(filepath.Dir(fixture.localCanary), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fixture.localCanary, []byte("created\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			repair: func(t *testing.T, fixture *piRemovalLifecycleFixture) {
				t.Helper()
				if err := os.RemoveAll(filepath.Dir(fixture.localCanary)); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, test := range tests {
			t.Run(string(scope)+"/"+test.name, func(t *testing.T) {
				fixture := newPiRemovalLifecycleFixture(
					t,
					scope,
					test.sourceKind,
					test.source,
				)
				fixture.install(t)
				if test.beforeRemoval != nil {
					test.beforeRemoval(t, fixture)
				}
				fixture.removeDeclaration(t)

				exitCode, stdout, stderr := fixture.runApplyWithRunner(
					t,
					func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
						fixture.assertRequest(t, request, "remove")
						test.effect(t, fixture)
						return subprocess.CommandResult{
							Started:     true,
							HasExitCode: true,
							ExitCode:    0,
						}
					},
				)
				assertPiRemovalDidNotConverge(t, exitCode, stdout, stderr)
				fixture.assertClaimCount(t, 1)
				fixture.assertPendingRemovalCount(t, 1)

				test.repair(t, fixture)
				exitCode, stdout, stderr = fixture.runApplyWithRunner(
					t,
					func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
						t.Fatal("repaired settlement reinvoked Pi")
						return subprocess.CommandResult{}
					},
				)
				if exitCode != 0 || stderr != "" {
					t.Fatalf(
						"settlement apply exitCode=%d stdout=%q stderr=%q",
						exitCode,
						stdout,
						stderr,
					)
				}
				fixture.assertClaimCount(t, 0)
				fixture.assertPendingRemovalCount(t, 0)
				if test.assertRetained {
					fixture.assertRetainedBoundaries(t)
				}
			})
		}
	}
}

func assertPiRemovalDidNotConverge(
	t *testing.T,
	exitCode int,
	stdout string,
	stderr string,
) {
	t.Helper()
	if exitCode != 1 || stderr != "" {
		t.Fatalf(
			"partial apply exitCode=%d stdout=%q stderr=%q, want JSON failure",
			exitCode,
			stdout,
			stderr,
		)
	}
	if !strings.Contains(stdout, "postcondition") &&
		!strings.Contains(stdout, "observation_") {
		t.Fatalf("partial apply stdout = %q, want postcondition failure", stdout)
	}
}
