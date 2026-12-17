package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/delegate"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestExecutePackageInstallDoesNotResetRelationOrderRiskBaseline(t *testing.T) {
	fixture := writePackageOrderAuthorizationFixture(t)
	planned := fixture.initialPlan(t)
	runnerCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: fixture.packageExecutor(t, &runnerCalls, fixture.postPackageContent),
	})
	if !errors.Is(err, ErrRelationOrderRiskExpansion) {
		t.Fatalf("ExecuteWithOptions error = %v, want relation-order risk expansion", err)
	}
	if runnerCalls != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf(
			"package calls=%d attempts=%#v, want one completed package route",
			runnerCalls,
			result.HostRouteAttempts,
		)
	}
	fixture.assertSettings(t, fixture.postPackageContent)

	retry := fixture.plan(t)
	retryCalls := 0
	retryResult, err := ExecuteWithOptions(t.Context(), retry, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				retryCalls++
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 0,
				}
			},
		}),
	})
	if err != nil {
		t.Fatalf("retry ExecuteWithOptions returned error: %v", err)
	}
	if retryCalls != 0 || len(retryResult.HostRouteAttempts) != 0 {
		t.Fatalf(
			"retry package calls=%d attempts=%#v, want no package replay",
			retryCalls,
			retryResult.HostRouteAttempts,
		)
	}
	fixture.assertSettings(t, fixture.convergedContent)
}

func TestExecutePackageRiskExpansionSuppressesLaterDelegate(t *testing.T) {
	fixture := writePackageOrderAuthorizationFixtureWithDelegate(t)
	planned := fixture.initialPlan(t)
	if len(planned.Reconciliation.Delegates()) != 1 {
		t.Fatalf(
			"initial delegates = %#v, want one later delegated action",
			planned.Reconciliation.Delegates(),
		)
	}

	packageCalls := 0
	delegateCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: fixture.packageExecutor(
			t,
			&packageCalls,
			fixture.postPackageContent,
		),
		DelegateExecutor: delegate.NewExecutor(delegate.Options{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				delegateCalls++
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 0,
				}
			},
		}),
	})
	if !errors.Is(err, ErrRelationOrderRiskExpansion) {
		t.Fatalf("ExecuteWithOptions error = %v, want relation-order risk expansion", err)
	}
	if packageCalls != 1 || delegateCalls != 0 ||
		len(result.HostRouteAttempts) != 1 ||
		len(result.DelegateAttempts) != 0 {
		t.Fatalf(
			"package calls=%d delegate calls=%d host attempts=%#v delegate attempts=%#v",
			packageCalls,
			delegateCalls,
			result.HostRouteAttempts,
			result.DelegateAttempts,
		)
	}
	fixture.assertSettings(t, fixture.postPackageContent)
}

func TestExecutePackageRiskExpansionRequiresFreshAuthorization(t *testing.T) {
	authorizationErr := errors.New("confirmation output failed")
	for _, test := range []struct {
		name             string
		authorize        bool
		authorizationErr error
		wantErr          error
		wantContent      func(packageOrderAuthorizationFixture) string
		wantOutcome      RelationOrderOutcome
		wantChanged      bool
	}{
		{
			name:    "declined",
			wantErr: ErrRelationOrderNotAuthorized,
			wantContent: func(fixture packageOrderAuthorizationFixture) string {
				return fixture.postPackageContent
			},
			wantOutcome: RelationOrderNotAttempted,
		},
		{
			name:             "authorization error",
			authorizationErr: authorizationErr,
			wantErr:          authorizationErr,
			wantContent: func(fixture packageOrderAuthorizationFixture) string {
				return fixture.postPackageContent
			},
			wantOutcome: RelationOrderNotAttempted,
		},
		{
			name:      "accepted",
			authorize: true,
			wantContent: func(fixture packageOrderAuthorizationFixture) string {
				return fixture.convergedContent
			},
			wantOutcome: RelationOrderConverged,
			wantChanged: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := writePackageOrderAuthorizationFixture(t)
			planned := fixture.initialPlan(t)
			runnerCalls := 0
			authorizationCalls := 0
			result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
				HostRouteExecutor: fixture.packageExecutor(
					t,
					&runnerCalls,
					fixture.postPackageContent,
				),
				RelationOrderRiskAuthorizer: func(
					_ context.Context,
					expansion RelationOrderRiskExpansion,
				) (bool, error) {
					authorizationCalls++
					if expansion.AddedRiskCount() != 2 ||
						len(expansion.Deltas()) != 1 {
						t.Fatalf("risk expansion = %#v, want two risks in one decision", expansion)
					}
					return test.authorize, test.authorizationErr
				},
			})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("ExecuteWithOptions error = %v, want %v", err, test.wantErr)
			}
			if runnerCalls != 1 || authorizationCalls != 1 {
				t.Fatalf(
					"package calls=%d authorization calls=%d, want one each",
					runnerCalls,
					authorizationCalls,
				)
			}
			if len(result.RelationOrderResults) != 1 ||
				result.RelationOrderResults[0].Outcome() != test.wantOutcome ||
				result.RelationOrderResults[0].Changed() != test.wantChanged {
				t.Fatalf(
					"relation order results = %#v, want outcome=%s changed=%t",
					result.RelationOrderResults,
					test.wantOutcome,
					test.wantChanged,
				)
			}
			fixture.assertSettings(t, test.wantContent(fixture))
		})
	}
}

func TestExecutePackageInstallWithoutNewRiskDoesNotReauthorize(t *testing.T) {
	fixture := writePackageOrderAuthorizationFixture(t)
	noRiskContent := `{"packages":["` + piPackageSource + `","` +
		fixture.betaSource + `","` + fixture.foreignSource + `"]}`
	planned := fixture.initialPlan(t)
	runnerCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		HostRouteExecutor: fixture.packageExecutor(t, &runnerCalls, noRiskContent),
		RelationOrderRiskAuthorizer: func(
			context.Context,
			RelationOrderRiskExpansion,
		) (bool, error) {
			t.Fatal("unchanged order risk requested fresh authorization")
			return false, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteWithOptions returned error: %v", err)
	}
	if runnerCalls != 1 || len(result.RelationOrderResults) != 1 ||
		result.RelationOrderResults[0].Outcome() != RelationOrderExact {
		t.Fatalf(
			"package calls=%d relation order results=%#v, want one route and exact order",
			runnerCalls,
			result.RelationOrderResults,
		)
	}
	fixture.assertSettings(t, noRiskContent)
}

func TestExecutePackageInstallRejectsStaleDeclarationBeforeOrderAuthorization(
	t *testing.T,
) {
	for _, test := range []struct {
		name   string
		mutate func(*testing.T, packageOrderAuthorizationFixture)
	}{
		{
			name: "manifest",
			mutate: func(t *testing.T, fixture packageOrderAuthorizationFixture) {
				content, readErr := os.ReadFile(fixture.manifestPath)
				if readErr != nil {
					t.Fatalf("read manifest: %v", readErr)
				}
				changed := strings.Replace(
					string(content),
					"npm:@acme/beta@1.0.0",
					"npm:@acme/beta@2.0.0",
					1,
				)
				if changed == string(content) {
					t.Fatal("manifest fixture lacks beta source")
				}
				writeApplyFile(t, fixture.manifestPath, changed)
			},
		},
		{
			name: "lockfile",
			mutate: func(t *testing.T, fixture packageOrderAuthorizationFixture) {
				content, readErr := os.ReadFile(fixture.lockfilePath)
				if readErr != nil {
					t.Fatalf("read lockfile: %v", readErr)
				}
				writeApplyFile(t, fixture.lockfilePath, string(content)+"\n# changed\n")
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := writePackageOrderAuthorizationFixture(t)
			planned := fixture.initialPlan(t)
			runnerCalls := 0
			authorizationCalls := 0
			result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
				PlanWasDisclosed: true,
				HostRouteExecutor: fixture.packageExecutorAfter(
					t,
					&runnerCalls,
					fixture.postPackageContent,
					func() { test.mutate(t, fixture) },
				),
				RelationOrderRiskAuthorizer: func(
					context.Context,
					RelationOrderRiskExpansion,
				) (bool, error) {
					authorizationCalls++
					return true, nil
				},
			})
			var stale mutation.StalePlanError
			if !errors.As(err, &stale) {
				t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
			}
			if runnerCalls != 1 || authorizationCalls != 0 ||
				len(result.HostRouteAttempts) != 1 ||
				len(result.RelationOrderResults) != 0 {
				t.Fatalf(
					"package calls=%d authorization calls=%d attempts=%#v orders=%#v",
					runnerCalls,
					authorizationCalls,
					result.HostRouteAttempts,
					result.RelationOrderResults,
				)
			}
			fixture.assertSettings(t, fixture.postPackageContent)
		})
	}
}

func TestExecutePackageInstallRejectsDeclarationChangeDuringRenewedConsent(
	t *testing.T,
) {
	for _, test := range []struct {
		name   string
		mutate func(*testing.T, packageOrderAuthorizationFixture)
	}{
		{
			name: "manifest",
			mutate: func(t *testing.T, fixture packageOrderAuthorizationFixture) {
				content, err := os.ReadFile(fixture.manifestPath)
				if err != nil {
					t.Fatalf("read manifest: %v", err)
				}
				changed := strings.Replace(
					string(content),
					"must-not-run-daem-test",
					"changed-after-authorization",
					1,
				)
				if changed == string(content) {
					t.Fatal("manifest fixture lacks delegated command")
				}
				writeApplyFile(t, fixture.manifestPath, changed)
			},
		},
		{
			name: "lockfile",
			mutate: func(t *testing.T, fixture packageOrderAuthorizationFixture) {
				content, err := os.ReadFile(fixture.lockfilePath)
				if err != nil {
					t.Fatalf("read lockfile: %v", err)
				}
				writeApplyFile(t, fixture.lockfilePath, string(content)+"\n# changed\n")
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := writePackageOrderAuthorizationFixtureWithDelegate(t)
			planned := fixture.initialPlan(t)
			packageCalls := 0
			delegateCalls := 0
			authorizationCalls := 0
			result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
				PlanWasDisclosed: true,
				HostRouteExecutor: fixture.packageExecutor(
					t,
					&packageCalls,
					fixture.postPackageContent,
				),
				DelegateExecutor: delegate.NewExecutor(delegate.Options{
					Runner: func(
						context.Context,
						subprocess.CommandRequest,
					) subprocess.CommandResult {
						delegateCalls++
						return subprocess.CommandResult{
							Started: true, HasExitCode: true, ExitCode: 0,
						}
					},
				}),
				RelationOrderRiskAuthorizer: func(
					context.Context,
					RelationOrderRiskExpansion,
				) (bool, error) {
					authorizationCalls++
					test.mutate(t, fixture)
					return true, nil
				},
			})
			var stale mutation.StalePlanError
			if !errors.As(err, &stale) {
				t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
			}
			if packageCalls != 1 || authorizationCalls != 1 || delegateCalls != 0 ||
				len(result.HostRouteAttempts) != 1 ||
				len(result.DelegateAttempts) != 0 ||
				len(result.RelationOrderResults) != 1 ||
				result.RelationOrderResults[0].Outcome() != RelationOrderNotAttempted {
				t.Fatalf(
					"package=%d authorize=%d delegate=%d host_attempts=%#v delegate_attempts=%#v orders=%#v",
					packageCalls,
					authorizationCalls,
					delegateCalls,
					result.HostRouteAttempts,
					result.DelegateAttempts,
					result.RelationOrderResults,
				)
			}
			fixture.assertSettings(t, fixture.postPackageContent)
		})
	}
}

func TestExecutePackageRouteFailurePreservesStaleDeclarationEvidence(
	t *testing.T,
) {
	fixture := writePackageOrderAuthorizationFixture(t)
	planned := fixture.initialPlan(t)
	packageCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		PlanWasDisclosed: true,
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(
				context.Context,
				subprocess.CommandRequest,
			) subprocess.CommandResult {
				packageCalls++
				content, readErr := os.ReadFile(fixture.manifestPath)
				if readErr != nil {
					t.Fatalf("read manifest during failed package route: %v", readErr)
				}
				writeApplyFile(
					t,
					fixture.manifestPath,
					string(content)+"\n# changed during failed package route\n",
				)
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 1,
				}
			},
		}),
	})
	var stale mutation.StalePlanError
	if !errors.As(err, &stale) ||
		!strings.Contains(err.Error(), "host route attempt failed") {
		t.Fatalf(
			"ExecuteWithOptions error = %v, want stale plan joined with route failure",
			err,
		)
	}
	if packageCalls != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf(
			"package calls=%d attempts=%#v, want one retained failed attempt",
			packageCalls,
			result.HostRouteAttempts,
		)
	}
	fixture.assertSettings(t, fixture.initialContent)
}

func TestExecuteRejectsDeclarationChangeBetweenOrderAndDelegate(
	t *testing.T,
) {
	fixture := writePackageOrderAuthorizationFixtureWithDelegate(t)
	planned := fixture.initialPlan(t)
	packageCalls := 0
	delegateCalls := 0
	orderCompleted := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		PlanWasDisclosed: true,
		HostRouteExecutor: fixture.packageExecutor(
			t,
			&packageCalls,
			fixture.postPackageContent,
		),
		RelationOrderRiskAuthorizer: func(
			context.Context,
			RelationOrderRiskExpansion,
		) (bool, error) {
			return true, nil
		},
		ExecuteEvents: func(event executionevent.Event) {
			if event.Kind != executionevent.RelationOrderDone {
				return
			}
			orderCompleted++
			content, readErr := os.ReadFile(fixture.manifestPath)
			if readErr != nil {
				t.Fatalf("read manifest after order convergence: %v", readErr)
			}
			writeApplyFile(
				t,
				fixture.manifestPath,
				string(content)+"\n# changed before delegate\n",
			)
		},
		DelegateExecutor: delegate.NewExecutor(delegate.Options{
			Runner: func(
				context.Context,
				subprocess.CommandRequest,
			) subprocess.CommandResult {
				delegateCalls++
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 0,
				}
			},
		}),
	})
	var stale mutation.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
	}
	if packageCalls != 1 || orderCompleted != 1 || delegateCalls != 0 ||
		len(result.HostRouteAttempts) != 1 ||
		len(result.RelationOrderResults) != 1 ||
		result.RelationOrderResults[0].Outcome() != RelationOrderConverged ||
		len(result.DelegateAttempts) != 0 {
		t.Fatalf(
			"package=%d order_done=%d delegate=%d host_attempts=%#v orders=%#v delegates=%#v",
			packageCalls,
			orderCompleted,
			delegateCalls,
			result.HostRouteAttempts,
			result.RelationOrderResults,
			result.DelegateAttempts,
		)
	}
	fixture.assertSettings(t, fixture.convergedContent)
}

func TestExecutePreservesAttemptWhenDeclarationChangesDuringDelegate(
	t *testing.T,
) {
	fixture := writePackageOrderAuthorizationFixtureWithDelegate(t)
	planned := fixture.initialPlan(t)
	packageCalls := 0
	delegateCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		PlanWasDisclosed: true,
		HostRouteExecutor: fixture.packageExecutor(
			t,
			&packageCalls,
			fixture.postPackageContent,
		),
		RelationOrderRiskAuthorizer: func(
			context.Context,
			RelationOrderRiskExpansion,
		) (bool, error) {
			return true, nil
		},
		DelegateExecutor: delegate.NewExecutor(delegate.Options{
			Runner: func(
				context.Context,
				subprocess.CommandRequest,
			) subprocess.CommandResult {
				delegateCalls++
				content, readErr := os.ReadFile(fixture.manifestPath)
				if readErr != nil {
					t.Fatalf("read manifest during delegate attempt: %v", readErr)
				}
				writeApplyFile(
					t,
					fixture.manifestPath,
					string(content)+"\n# changed during delegate attempt\n",
				)
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 0,
				}
			},
		}),
	})
	var stale mutation.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
	}
	if packageCalls != 1 || delegateCalls != 1 ||
		len(result.HostRouteAttempts) != 1 ||
		len(result.RelationOrderResults) != 1 ||
		result.RelationOrderResults[0].Outcome() != RelationOrderConverged ||
		len(result.DelegateAttempts) != 1 {
		t.Fatalf(
			"package=%d delegate=%d host_attempts=%#v orders=%#v delegates=%#v",
			packageCalls,
			delegateCalls,
			result.HostRouteAttempts,
			result.RelationOrderResults,
			result.DelegateAttempts,
		)
	}
	fixture.assertSettings(t, fixture.convergedContent)
}

func TestExecuteStopsDelegatesAfterDeclarationChanges(t *testing.T) {
	fixture := writePackageOrderAuthorizationFixtureWithTwoDelegates(t)
	planned := fixture.initialPlan(t)
	if len(planned.Reconciliation.Delegates()) != 2 {
		t.Fatalf(
			"initial delegates = %#v, want two delegated actions",
			planned.Reconciliation.Delegates(),
		)
	}
	packageCalls := 0
	delegateCalls := 0
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{
		PlanWasDisclosed: true,
		HostRouteExecutor: fixture.packageExecutor(
			t,
			&packageCalls,
			fixture.postPackageContent,
		),
		RelationOrderRiskAuthorizer: func(
			context.Context,
			RelationOrderRiskExpansion,
		) (bool, error) {
			return true, nil
		},
		DelegateExecutor: delegate.NewExecutor(delegate.Options{
			Runner: func(
				context.Context,
				subprocess.CommandRequest,
			) subprocess.CommandResult {
				delegateCalls++
				content, readErr := os.ReadFile(fixture.manifestPath)
				if readErr != nil {
					t.Fatalf("read manifest during delegate attempt: %v", readErr)
				}
				writeApplyFile(
					t,
					fixture.manifestPath,
					string(content)+"\n# changed after first delegate\n",
				)
				return subprocess.CommandResult{
					Started: true, HasExitCode: true, ExitCode: 0,
				}
			},
		}),
	})
	var stale mutation.StalePlanError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteWithOptions error = %v, want stale disclosed plan", err)
	}
	if packageCalls != 1 || delegateCalls != 1 ||
		len(result.HostRouteAttempts) != 1 ||
		len(result.RelationOrderResults) != 1 ||
		result.RelationOrderResults[0].Outcome() != RelationOrderConverged ||
		len(result.DelegateAttempts) != 1 {
		t.Fatalf(
			"package=%d delegate=%d host_attempts=%#v orders=%#v delegates=%#v",
			packageCalls,
			delegateCalls,
			result.HostRouteAttempts,
			result.RelationOrderResults,
			result.DelegateAttempts,
		)
	}
	fixture.assertSettings(t, fixture.convergedContent)
}

type packageOrderAuthorizationFixture struct {
	root               string
	manifestPath       string
	lockfilePath       string
	settingsPath       string
	betaSource         string
	foreignSource      string
	initialContent     string
	postPackageContent string
	convergedContent   string
}

func writePackageOrderAuthorizationFixture(t *testing.T) packageOrderAuthorizationFixture {
	t.Helper()

	return writePackageOrderAuthorizationFixtureWithOptions(t, false)
}

func writePackageOrderAuthorizationFixtureWithDelegate(
	t *testing.T,
) packageOrderAuthorizationFixture {
	t.Helper()

	return writePackageOrderAuthorizationFixtureWithOptions(t, true)
}

func writePackageOrderAuthorizationFixtureWithTwoDelegates(
	t *testing.T,
) packageOrderAuthorizationFixture {
	t.Helper()

	fixture := writePackageOrderAuthorizationFixtureWithDelegate(t)
	content, err := os.ReadFile(fixture.manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	writeApplyFile(t, fixture.manifestPath, string(content)+`

[[mcp_server]]
name = "delegated-second"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "must-not-run-second-daem-test"
args = ["--serve"]
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: fixture.manifestPath,
	}); err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}
	return fixture
}

func writePackageOrderAuthorizationFixtureWithOptions(
	t *testing.T,
	includeDelegate bool,
) packageOrderAuthorizationFixture {
	t.Helper()

	root := t.TempDir()
	manifestPath := filepath.Join(root, "daem.toml")
	settingsPath := filepath.Join(root, ".pi", "settings.json")
	const betaSource = "npm:@acme/beta@1.0.0"
	const foreignSource = "../foreign-extension"

	targets := `["pi"]`
	delegateDeclaration := ""
	if includeDelegate {
		targets = `["pi", "claude-code"]`
		delegateDeclaration = `

[[mcp_server]]
name = "delegated"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "must-not-run-daem-test"
args = ["--serve"]
`
	}
	writeApplyFile(t, manifestPath, `version = 1
targets = `+targets+`

[[extension]]
id = "pi-mcp-adapter-project"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }

[[extension]]
id = "beta"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:@acme/beta@1.0.0" }

[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
`+delegateDeclaration)
	initialContent := `{"packages":["` + betaSource + `","` + foreignSource + `"]}`
	writeApplyFile(t, settingsPath, initialContent)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: manifestPath,
	}); err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}

	return packageOrderAuthorizationFixture{
		root:               root,
		manifestPath:       manifestPath,
		lockfilePath:       filepath.Join(root, "daem.lock.toml"),
		settingsPath:       settingsPath,
		betaSource:         betaSource,
		foreignSource:      foreignSource,
		initialContent:     initialContent,
		postPackageContent: `{"packages":["` + betaSource + `","` + foreignSource + `","` + piPackageSource + `"]}`,
		convergedContent:   `{"packages":["` + piPackageSource + `","` + foreignSource + `","` + betaSource + `"]}`,
	}
}

func (fixture packageOrderAuthorizationFixture) plan(t *testing.T) *PreparedWrite {
	t.Helper()

	planned, err := PlanWrite(t.Context(), CommandInput{
		ManifestPath:           fixture.manifestPath,
		ManageUnmanagedMatches: true,
	})
	if err != nil {
		t.Fatalf("PlanWrite returned error: %v", err)
	}
	return planned
}

func (fixture packageOrderAuthorizationFixture) initialPlan(t *testing.T) *PreparedWrite {
	t.Helper()

	planned := fixture.plan(t)
	initialOrders := planned.Reconciliation.RelationOrders()
	if len(initialOrders) != 1 ||
		initialOrders[0].Kind() != reconcile.OrderConditionalAfterCarrierChange ||
		len(initialOrders[0].PrecedenceChanges()) != 0 {
		t.Fatalf("initial relation orders = %#v, want risk-free conditional plan", initialOrders)
	}
	return planned
}

func (fixture packageOrderAuthorizationFixture) packageExecutor(
	t *testing.T,
	calls *int,
	settingsContent string,
) subprocess.CommandExecutor {
	t.Helper()

	return fixture.packageExecutorAfter(t, calls, settingsContent, nil)
}

func (fixture packageOrderAuthorizationFixture) packageExecutorAfter(
	t *testing.T,
	calls *int,
	settingsContent string,
	after func(),
) subprocess.CommandExecutor {
	t.Helper()

	return subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
			*calls = *calls + 1
			writeApplyFile(t, fixture.settingsPath, settingsContent)
			if after != nil {
				after()
			}
			return subprocess.CommandResult{
				Started: true, HasExitCode: true, ExitCode: 0,
			}
		},
	})
}

func (fixture packageOrderAuthorizationFixture) assertSettings(t *testing.T, want string) {
	t.Helper()

	content, readErr := os.ReadFile(fixture.settingsPath)
	if readErr != nil {
		t.Fatalf("read Pi settings: %v", readErr)
	}
	if string(content) != want {
		t.Fatalf("Pi settings = %s, want %s", content, want)
	}
}
