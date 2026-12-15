package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tomlsyntax "github.com/isty2e/daem/internal/encoding/toml"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	clipkg "github.com/isty2e/daem/internal/cli"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/execcheck"
)

func TestCodexWrongTypeDocumentDoesNotStopExplicitClaudeApply(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	t.Setenv("HOME", fixture.root)
	t.Setenv("CODEX_HOME", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(fixture.root, "preferences.toml")
	testkit.WriteFile(t, fixture.root, "preferences.toml", "model='local'\n")
	testkit.WriteFile(t, fixture.root, "daem.toml", fmt.Sprintf(`version = 1
targets = ["claude-code", "codex"]

[[agent_config]]
id = "preferences"
targets = ["codex"]
scope = "global"
source = %q
path = "config.toml"
ownership = "keys"

[[mcp_server]]
name = "independent-server"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "true"
`, source))
	runExtensionAuthoringLock(t, fixture.manifestPath, filepath.Join(fixture.root, "daem.lock.toml"))

	config := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeConfig := filepath.Join(fixture.root, ".mcp.json")

	var stdout, stderr bytes.Buffer
	args := []string{"apply", "--manifest", fixture.manifestPath, "--yes", "--json"}
	exit := testkit.RunVerboseCLI(args, &stdout, &stderr)
	if exit != 1 {
		t.Fatalf("apply admitted a selected document it could not read: exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	testkit.AssertPathMissing(t, claudeConfig)

	stdout.Reset()
	stderr.Reset()
	exit = testkit.RunVerboseCLI(append(args, "--target", "claude-code"), &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("independent apply exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	content, err := os.ReadFile(claudeConfig)
	if err != nil || !bytes.Contains(content, []byte("independent-server")) {
		t.Fatalf("selected Claude configuration not applied: %q, %v", content, err)
	}
	info, err := os.Stat(config)
	if err != nil || !info.IsDir() {
		t.Fatalf("Codex destination changed: %v, %v", info, err)
	}
}

func TestCodexRefreshDoesNotUseAnotherHomeOrOverlapRecordedRemoval(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	fixture.refresh(t, "documents", 0)
	const plugin = "[plugins.\"documents@openai-primary-runtime\"]\nenabled=true\n"
	other := filepath.Join(fixture.root, "other")
	testkit.WriteFile(t, other, "config.toml", plugin)
	t.Setenv("CODEX_HOME", other)
	fixture.refresh(t, "documents", 1)

	t.Setenv("CODEX_HOME", fixture.codexHome)
	fixture.removeDeclaration(t)
	code, _, _ := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		return subprocess.CommandResult{Started: true, HasExitCode: true}
	})
	if code == 0 {
		t.Fatal("fixture removal unexpectedly completed without host effects")
	}
	fixture.assertPendingRemovalCount(t, 1)
	testkit.WriteFile(t, fixture.root, "daem.toml", strings.ReplaceAll(codexGlobalRemovalManifest(), "documents", "sibling"))
	runExtensionAuthoringLock(t, fixture.manifestPath, filepath.Join(fixture.root, "daem.lock.toml"))
	const sibling = "[plugins.\"sibling@openai-primary-runtime\"]\nenabled=true\n"
	testkit.WriteFile(t, fixture.codexHome, "config.toml", plugin+sibling)
	if hint := fixture.refresh(t, "sibling", 1); !strings.Contains(hint, "daem apply") || strings.Contains(hint, "attach extension") {
		t.Fatalf("missing guidance to finish marketplace removal: %s", hint)
	}
	testkit.WriteFile(t, other, "config.toml", sibling)
	t.Setenv("CODEX_HOME", other)
	fixture.refresh(t, "sibling", 0)
	fixture.assertPendingRemovalCount(t, 1)
	fixture.assertClaimCount(t, 1)
}

func TestCodexIndependentInstallAtAnotherHomeDoesNotAuthorizeRemoval(t *testing.T) {
	t.Run("stale lock", func(t *testing.T) { codexIndependentInstallAtAnotherHome(t, false) })
	t.Run("updated lock", func(t *testing.T) { codexIndependentInstallAtAnotherHome(t, true) })
}

func codexIndependentInstallAtAnotherHome(t *testing.T, relock bool) {
	t.Helper()
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 {
		t.Fatalf("installed claims = %v, want one", claims)
	}

	otherHome := filepath.Join(fixture.root, "independent-home")
	testkit.WriteFile(t, otherHome, "config.toml", "")
	t.Setenv("CODEX_HOME", otherHome)
	retainExit, retainOut, retainErr := fixture.runApplyWithRunner(t, func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatalf("unchanged declaration invoked %s %v in the empty home", request.Command, request.Args)
		return subprocess.CommandResult{}
	})
	if retainExit != 0 {
		t.Fatalf("retain exit=%d stdout=%s stderr=%s", retainExit, retainOut, retainErr)
	}

	retained := clijson.DecodeApplyResult(t, []byte(retainOut)).RelationActions
	selectedHome, err := filepath.EvalSymlinks(otherHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(retained) != 1 || retained[0].Kind != "retain" || retained[0].CodexHome == nil ||
		retained[0].CodexHome.Recorded == nil || *retained[0].CodexHome.Recorded != claims[0].CodexHome().Locator() ||
		retained[0].CodexHome.Selected == nil || *retained[0].CodexHome.Selected != selectedHome {
		t.Fatalf("retained management did not identify both homes: %v", retained)
	}

	const independent = "[plugins.\"documents@openai-primary-runtime\"]\nenabled = true\n"
	testkit.WriteFile(t, otherHome, "config.toml", independent)
	if relock {
		fixture.removeDeclaration(t)
	} else {
		testkit.WriteFile(t, fixture.root, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	}

	exit, stdout, stderr := fixture.runApplyWithRunner(t, func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatalf("removing the declaration invoked %s %v at the independently managed home", request.Command, request.Args)
		return subprocess.CommandResult{}
	})
	if exit != 1 {
		t.Fatalf("apply exit=%d stdout=%s stderr=%s", exit, stdout, stderr)
	}
	result := clijson.DecodeApplyResult(t, []byte(stdout))
	if len(result.CarrierAbsences) != 1 {
		t.Fatalf("expected one blocked retirement, got %v", result.CarrierAbsences)
	}
	homes := result.CarrierAbsences[0].CodexHome
	if homes == nil || homes.Recorded == nil || homes.Selected == nil || *homes.Recorded != claims[0].CodexHome().Locator() || *homes.Selected != selectedHome {
		t.Fatalf("blocked retirement did not identify the original and selected homes: %v", homes)
	}
	remaining := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(remaining) != 1 || !remaining[0].ExactEqual(claims[0]) {
		t.Fatalf("retirement changed the original claim: %v", remaining)
	}
	fixture.assertPendingRemovalCount(t, 0)
	fixture.assertSelectedPresent(t)
	testkit.AssertFileContent(t, filepath.Join(otherHome, "config.toml"), independent)
}

func TestCodexLocatedClaimRepairsAndRemovesThroughHomeAlias(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	if err := os.Symlink(fixture.codexHome, filepath.Join(fixture.root, "home-link")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "home-link")
	fixture.install(t)
	fixture.assertClaimCount(t, 1)
	installed := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)[0]
	if !installed.QualifiesAt(testkit.MustObservedPathReference(t, fixture.codexHome)) {
		t.Fatalf("installation did not record its qualified home: %q", installed.CodexHome().Locator())
	}

	t.Setenv("CODEX_HOME", fixture.codexHome)
	fixture.writeConfig(t, false)
	fixture.runApply(t)
	repaired := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(repaired) != 1 || !repaired[0].ExactEqual(installed) {
		t.Fatalf("same-home repair changed the retained claim: %v", repaired)
	}

	testkit.WriteFile(t, fixture.root, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	fixture.runApply(t)
	if len(fixture.requests) != 3 {
		t.Fatalf("lifecycle requests = %#v, want install, repair, and remove", fixture.requests)
	}
	fixture.assertRequest(t, fixture.requests[1], "add")
	fixture.assertRequest(t, fixture.requests[2], "remove")
	home, err := filepath.EvalSymlinks(fixture.codexHome)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range fixture.requests {
		var selection []string
		for _, entry := range request.Env {
			if strings.HasPrefix(entry, "CODEX_HOME=") {
				selection = append(selection, entry)
			}
		}
		if len(selection) != 1 || selection[0] != "CODEX_HOME="+home {
			t.Fatalf("Codex child did not receive its qualified home: %v", selection)
		}
	}
	fixture.assertClaimCount(t, 0)
	fixture.assertPendingRemovalCount(t, 0)
	fixture.assertRemovalBoundaries(t)

	fixture.runApply(t)
	if len(fixture.requests) != 3 {
		t.Fatalf("converged retry requests = %#v, want no reinvocation", fixture.requests)
	}
}

func TestCodexAdoptionRecordsTheObservedHomeWithoutInvokingCodex(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.writeConfig(t, true)
	content, err := os.ReadFile(fixture.configPath)
	if err != nil {
		t.Fatal(err)
	}
	canary := execcheck.New(t, "codex")
	var stdout, stderr bytes.Buffer
	code := testkit.RunVerboseCLI(
		[]string{"apply", "--manifest", fixture.manifestPath, "--manage-existing", "--yes", "--json"},
		&stdout, &stderr,
	)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("state-only adoption exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 || claims[0].Provenance() != durablecarrier.ClaimProvenanceExplicitlyAdoptedObserved ||
		!claims[0].QualifiesAt(testkit.MustObservedPathReference(t, fixture.codexHome)) {
		t.Fatalf("adoption did not record the observed home: %+v", claims)
	}
	testkit.AssertFileContent(t, fixture.configPath, string(content))
	execcheck.AssertClean(t, canary, "Codex adoption")
}

func TestCodexStaleReplacementPreservesTheInstalledPlugin(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	installed := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)[0]

	changed := strings.Replace(codexGlobalRemovalManifest(), "documents@openai-primary-runtime", "documents@other", 1)
	testkit.WriteFile(t, fixture.root, "daem.toml", changed)
	code, stdout, stderr := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("unlocked replacement must neither remove the old plugin nor install the new one")
		return subprocess.CommandResult{}
	})
	if code != 1 {
		t.Fatalf("apply exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	plan := clijson.DecodeApplyResult(t, []byte(stdout))
	if len(plan.RelationActions) != 1 || plan.RelationActions[0].Reason != "carrier_lock_stale" ||
		plan.RelationActions[0].AllowsHostRouteInvocation || len(plan.CarrierAdoptions) != 0 {
		t.Fatalf("unexpected stale replacement plan: %s", stdout)
	}
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 || !claims[0].ExactEqual(installed) {
		t.Fatalf("stale replacement changed original claim: %v", claims)
	}
	fixture.assertSelectedPresent(t)
	fixture.assertPendingRemovalCount(t, 0)
}

func TestCodexLegacyRemovalRequiresAttachmentAtTheOriginalHome(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	legacy := fixture.installLegacyClaim(t)

	var status, statusErr bytes.Buffer
	exit := testkit.RunVerboseCLI([]string{"status", "--manifest", fixture.manifestPath, "--check", "--json"}, &status, &statusErr)
	retained := clijson.DecodePlan(t, status.Bytes()).RelationActions
	if exit != 0 || len(retained) != 1 || retained[0].Kind != "retain" || retained[0].CodexHome == nil ||
		retained[0].CodexHome.Recorded != nil || retained[0].CodexHome.Selected == nil {
		t.Fatalf("status assigned a home to legacy management or failed its check: %d %s %s", exit, &status, &statusErr)
	}

	testkit.WriteFile(t, fixture.root, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	code, stdout, stderr := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("the installed plugin is not evidence of where daem acquired the legacy claim")
		return subprocess.CommandResult{}
	})
	if code != 1 {
		t.Fatalf("apply exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	rows := clijson.DecodeApplyResult(t, []byte(stdout)).CarrierAbsences
	if len(rows) != 1 || rows[0].SelectedAction != "block_location" || rows[0].CodexHome == nil || rows[0].CodexHome.Recorded != nil {
		t.Fatalf("expected an unlocated, blocked retirement: %+v", rows)
	}
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 || !claims[0].ExactEqual(legacy) {
		t.Fatalf("unconfirmed original home changed the legacy claim: %+v", claims)
	}
	fixture.assertSelectedPresent(t)
	fixture.assertPendingRemovalCount(t, 0)

	fixture.attachAtOriginalHome(t)
	fixture.assertSelectedPresent(t)
	fixture.runApply(t)
	fixture.assertClaimCount(t, 0)
	fixture.assertPendingRemovalCount(t, 0)
	fixture.assertRemovalBoundaries(t)
}

func TestCodexLegacyRefreshGuidance(t *testing.T) {
	t.Run("settled", func(t *testing.T) {
		fixture := newCodexRemovalLifecycleFixture(t)
		fixture.installLegacyClaim(t)

		hint := fixture.refresh(t, "documents", 1)
		if !strings.Contains(hint, "attach extension") || !strings.Contains(hint, "--original-home") {
			t.Fatalf("no route to attach the settled claim: %s", hint)
		}
		fixture.attachAtOriginalHome(t)
		fixture.refresh(t, "documents", 0)
	})

	t.Run("workspace alias", func(t *testing.T) {
		fixture := newCodexRemovalLifecycleFixture(t)
		fixture.installLegacyClaim(t)
		original := fixture.manifestPath
		alias := filepath.Join(t.TempDir(), "workspace")
		if err := os.Symlink(filepath.Dir(original), alias); err != nil {
			t.Fatal(err)
		}
		fixture.manifestPath = filepath.Join(alias, filepath.Base(original))
		hint := fixture.refresh(t, "documents", 1)
		if !strings.Contains(hint, original) || !strings.Contains(hint, "attach extension") {
			t.Fatalf("no route from the workspace alias to the recorded manifest: %s", hint)
		}
		fixture.manifestPath = original
		fixture.attachAtOriginalHome(t)
		fixture.refresh(t, "documents", 0)
	})

	t.Run("overlapping unfinished install", func(t *testing.T) {
		fixture := newCodexRemovalLifecycleFixture(t)
		legacy := fixture.installLegacyClaim(t)
		pending, err := durablecarrier.NewPendingCarrierInstall(legacy.Owner(), legacy.Identity(), legacy.InstallRequest())
		if err != nil {
			t.Fatal(err)
		}
		paths, err := daempaths.Resolve(fixture.manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		state, err := statefile.LoadOptional(t.Context(), paths.StatefilePath)
		if err != nil {
			t.Fatal(err)
		}
		state, err = state.WithPendingCarrierInstalls([]durablecarrier.PendingCarrierInstall{pending})
		if err != nil {
			t.Fatal(err)
		}
		content, err := statefile.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		testkit.WriteFile(t, filepath.Dir(paths.StatefilePath), filepath.Base(paths.StatefilePath), string(content))

		hint := fixture.refresh(t, "documents", 1)
		if strings.Contains(hint, "attach extension") || !strings.Contains(hint, "unmanage") || !strings.Contains(hint, "release") {
			t.Fatalf("misleading guidance for unfinished work: %s", hint)
		}
	})
}

func TestCodexPluginFailedCommandWithVerifiedAbsenceConverges(t *testing.T) {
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
				Stderr:      "host failed after converging",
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

	for _, result := range results {
		t.Run(result.name, func(t *testing.T) {
			fixture := newCodexRemovalLifecycleFixture(t)
			fixture.install(t)
			fixture.removeDeclaration(t)

			exitCode, stdout, stderr := fixture.runApplyWithRunner(
				t,
				func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
					fixture.assertRequest(t, request, "remove")
					fixture.removeSelectedCache(t)
					fixture.writeConfig(t, false)
					return result.result
				},
			)
			if exitCode != 0 || stderr != "" {
				t.Fatalf("apply exitCode=%d stdout=%q stderr=%q, want verified convergence", exitCode, stdout, stderr)
			}
			fixture.assertClaimCount(t, 0)
			fixture.assertPendingRemovalCount(t, 0)
			fixture.assertRemovalBoundaries(t)
		})
	}
}

func TestCodexPluginRemovalRetriesIncompleteEffects(t *testing.T) {
	tests := []struct {
		name           string
		firstApply     func(*codexRemovalLifecycleFixture, *testing.T)
		reinvokesRoute bool
	}{
		{
			name: "native cache first leaves config relation",
			firstApply: func(fixture *codexRemovalLifecycleFixture, t *testing.T) {
				fixture.removeSelectedCache(t)
			},
			reinvokesRoute: true,
		},
		{
			name: "concurrent config removal leaves cache",
			firstApply: func(fixture *codexRemovalLifecycleFixture, t *testing.T) {
				fixture.writeConfig(t, false)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCodexRemovalLifecycleFixture(t)
			fixture.install(t)
			fixture.removeDeclaration(t)

			exitCode, stdout, stderr := fixture.runApplyWithRunner(
				t,
				func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
					fixture.assertRequest(t, request, "remove")
					test.firstApply(fixture, t)
					return subprocess.CommandResult{
						Started:     true,
						HasExitCode: true,
						ExitCode:    0,
					}
				},
			)
			if exitCode != 1 ||
				stderr != "" ||
				(!strings.Contains(stdout, "postcondition") &&
					!strings.Contains(stdout, "observed")) {
				t.Fatalf("incomplete apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
			}
			fixture.assertClaimCount(t, 1)
			fixture.assertPendingRemovalCount(t, 1)
			if len(fixture.requests) != 2 {
				t.Fatalf("first removal requests = %#v, want install and remove", fixture.requests)
			}

			if !test.reinvokesRoute {
				exitCode, stdout, stderr = fixture.runApplyWithRunner(
					t,
					func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
						t.Fatal("observation-only pending settlement reinvoked Codex")
						return subprocess.CommandResult{}
					},
				)
				if exitCode != 1 || stderr != "" {
					t.Fatalf("pending settlement exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
				}
				clijson.RequireApplyFailure(
					t,
					clijson.DecodeApplyResult(t, []byte(stdout)),
					applyworkflow.FailureReasonCarrierPostconditionFailed,
					applyworkflow.FailurePhasePreflight,
					applyworkflow.FailureOutcomeRefused,
				)
				if len(fixture.requests) != 2 {
					t.Fatalf("pending settlement requests = %#v, want no reinvocation", fixture.requests)
				}
				fixture.assertClaimCount(t, 1)
				fixture.assertPendingRemovalCount(t, 1)

				otherHome := filepath.Join(fixture.root, "empty-codex-home")
				testkit.WriteFile(t, otherHome, "config.toml", "")
				t.Setenv("CODEX_HOME", otherHome)
				exitCode, stdout, stderr = fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
					t.Fatal("pending removal invoked a command at the other home")
					return subprocess.CommandResult{}
				})
				if exitCode != 1 {
					t.Fatalf("pending removal at an empty, independent home: exit=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
				}
				fixture.assertClaimCount(t, 1)
				fixture.assertPendingRemovalCount(t, 1)

				t.Setenv("CODEX_HOME", fixture.codexHome)
				fixture.removeSelectedCache(t)
				exitCode, stdout, stderr = fixture.runApplyWithRunner(
					t,
					func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
						t.Fatal("freshly satisfied pending settlement reinvoked Codex")
						return subprocess.CommandResult{}
					},
				)
				if exitCode != 0 || stderr != "" {
					t.Fatalf("settled apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
				}
				if len(fixture.requests) != 2 {
					t.Fatalf("settled requests = %#v, want no reinvocation", fixture.requests)
				}
				fixture.assertClaimCount(t, 0)
				fixture.assertPendingRemovalCount(t, 0)
				fixture.assertRemovalBoundaries(t)
				return
			}

			exitCode, stdout, stderr = fixture.runApplyWithRunner(
				t,
				func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
					fixture.assertRequest(t, request, "remove")
					fixture.removeSelectedCache(t)
					fixture.writeConfig(t, false)
					return subprocess.CommandResult{
						Started:     true,
						HasExitCode: true,
						ExitCode:    0,
					}
				},
			)
			if exitCode != 0 || stderr != "" {
				t.Fatalf("retry apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
			}
			if len(fixture.requests) != 3 {
				t.Fatalf("retry requests = %#v, want exact removal reinvocation", fixture.requests)
			}
			fixture.assertClaimCount(t, 0)
			fixture.assertPendingRemovalCount(t, 0)
			fixture.assertRemovalBoundaries(t)
		})
	}
}

func TestCodexPluginAlreadyAbsentRetiresClaimWithoutPruningOrphanCache(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	fixture.removeDeclaration(t)
	fixture.writeConfig(t, false)

	exitCode, stdout, stderr := fixture.runApplyWithRunner(
		t,
		func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
			t.Fatal("already-absent Codex relation invoked host removal")
			return subprocess.CommandResult{}
		},
	)
	if exitCode != 0 || stderr != "" {
		t.Fatalf("already-absent apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
	}
	if len(fixture.requests) != 1 {
		t.Fatalf("already-absent requests = %#v, want install only", fixture.requests)
	}
	fixture.assertClaimCount(t, 0)
	fixture.assertPendingRemovalCount(t, 0)
	testkit.AssertFileContent(t, fixture.selectedCacheFile, "selected cache\n")
	fixture.assertRetainedCanaries(t)
}

func TestCodexSharedRemovalPreservesOnlyPotentialConsumers(t *testing.T) {
	for _, test := range []struct {
		name    string
		located bool
	}{
		{name: "unknown home remains a possible consumer"},
		{name: "disjoint home does not block", located: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCodexRemovalLifecycleFixture(t)
			fixture.install(t)
			claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
			if len(claims) != 1 {
				t.Fatalf("initial global claims = %#v, want one", claims)
			}
			otherRoot := filepath.Join(fixture.root, "other-project")
			owner, err := stateauthority.New(
				testkit.MustObservedPathAuthority(t, filepath.Join(otherRoot, ".daem", "state.json")),
				filepath.Join(otherRoot, "daem.toml"),
			)
			if err != nil {
				t.Fatal(err)
			}
			sharedClaim, err := durablecarrier.NewManagedCarrierClaim(
				owner,
				claims[0].Identity(),
				claims[0].InstallRequest(),
				claims[0].Provenance(),
			)
			if err != nil {
				t.Fatal(err)
			}
			var otherHome string
			if test.located {
				otherHome = filepath.Join(fixture.root, "disjoint-codex-home")
				testkit.WriteFile(t, otherHome, "config.toml", "[plugins.\"documents@openai-primary-runtime\"]\nenabled=true\n")
				sharedClaim, err = sharedClaim.WithCodexHome(testkit.MustObservedPathReference(t, otherHome))
				if err != nil {
					t.Fatal(err)
				}
			}
			paths, err := daempaths.Resolve(fixture.manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Upsert(t.Context(), sharedClaim, testkit.MustObservedPathReference(t, sharedClaim.Owner().StatefileKey())); err != nil {
				t.Fatal(err)
			}
			fixture.removeDeclaration(t)

			if test.located {
				fixture.runApply(t)
				claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
				if len(claims) != 1 || !claims[0].ExactEqual(sharedClaim) {
					t.Fatalf("same-carrier removal changed the disjoint claim: %v", claims)
				}
				fixture.assertRemovalBoundaries(t)
				testkit.AssertFileContent(t, filepath.Join(otherHome, "config.toml"), "[plugins.\"documents@openai-primary-runtime\"]\nenabled=true\n")
				return
			}

			exitCode, stdout, stderr := fixture.runApplyWithRunner(
				t,
				func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
					t.Fatal("shared global carrier removal invoked Codex")
					return subprocess.CommandResult{}
				},
			)
			if exitCode != 1 ||
				stderr != "" ||
				!strings.Contains(stdout, "remaining_daem_known_consumers") {
				t.Fatalf("shared-carrier apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
			}
			if len(fixture.requests) != 1 {
				t.Fatalf("shared-carrier requests = %#v, want install only", fixture.requests)
			}
			fixture.assertClaimCount(t, 2)
			fixture.assertPendingRemovalCount(t, 0)
		})
	}
}

func TestCodexPluginUnmanageRetainsHostRelationAndCache(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	canary := execcheck.New(t, "codex")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI(
		[]string{
			"unmanage", "extension", "documents",
			"--manifest", fixture.manifestPath,
			"--target", "codex",
			"--scope", "global",
			"--json",
		},
		&stdout,
		&stderr,
	)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("unmanage exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	fixture.assertClaimCount(t, 1)
	code, out, problem := testkit.RunCapturedCLI("release", "extension", "documents", "--manifest", fixture.manifestPath, "--yes")
	if code != 0 {
		t.Fatalf("release: %d %s %s", code, out, problem)
	}
	fixture.assertClaimCount(t, 0)
	fixture.assertPendingRemovalCount(t, 0)
	fixture.assertSelectedPresent(t)
	fixture.assertRetainedCanaries(t)
	for _, args := range [][]string{{"lock"}, {"manage", "extension", "documents"}, {"adopt", "extension", "documents", "--yes", "--json"}} {
		code, data, diagnostic := testkit.RunCapturedCLI(append(args, "--manifest", fixture.manifestPath)...)
		if code != 0 {
			t.Fatalf("re-entry %v: %d %s %s", args, code, data, diagnostic)
		}
	}
	fixture.assertClaimCount(t, 1)
	fixture.assertSelectedPresent(t)
	fixture.assertRetainedCanaries(t)
	execcheck.AssertClean(t, canary, "Codex release and re-entry")
}

type codexRemovalLifecycleFixture struct {
	root              string
	manifestPath      string
	codexHome         string
	configPath        string
	selectedCacheRoot string
	selectedCacheFile string
	requests          []subprocess.CommandRequest
	canaries          map[string]string
}

func newCodexRemovalLifecycleFixture(t *testing.T) *codexRemovalLifecycleFixture {
	t.Helper()
	root := t.TempDir()
	testkit.SetDataRootEnv(t, root)
	codexHome := filepath.Join(root, "codex-home")
	if err := os.Mkdir(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexHome)
	manifestPath := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", codexGlobalRemovalManifest())
	runExtensionAuthoringLock(t, manifestPath, filepath.Join(root, "daem.lock.toml"))

	selectedCacheRoot := filepath.Join(
		codexHome,
		"plugins",
		"cache",
		"openai-primary-runtime",
		"documents",
	)
	selectedCacheFile := filepath.Join(selectedCacheRoot, "1.0.0", "plugin.txt")
	canaries := map[string]string{
		filepath.Join(codexHome, "plugins", "cache", "private", "documents", "2.0.0", "plugin.txt"):              "other marketplace cache\n",
		filepath.Join(codexHome, "plugins", "cache", "openai-primary-runtime", "sibling", "3.0.0", "plugin.txt"): "sibling cache\n",
		filepath.Join(codexHome, "plugins", "marketplaces", "openai-primary-runtime", "marketplace.json"):        "marketplace snapshot\n",
		filepath.Join(codexHome, "credentials.json"):                                                             "credentials\n",
	}
	for path, content := range canaries {
		testkit.WriteFile(t, filepath.Dir(path), filepath.Base(path), content)
	}
	fixture := &codexRemovalLifecycleFixture{
		root:              root,
		manifestPath:      manifestPath,
		codexHome:         codexHome,
		configPath:        filepath.Join(codexHome, "config.toml"),
		selectedCacheRoot: selectedCacheRoot,
		selectedCacheFile: selectedCacheFile,
		canaries:          canaries,
	}
	fixture.writeConfig(t, false)
	return fixture
}

func codexGlobalRemovalManifest() string {
	return `
version = 1
targets = ["codex"]

[[extension]]
id = "documents"
carrier = "codex-plugin"
scope = "global"
source = { marketplace = "documents@openai-primary-runtime" }
`
}

func (fixture *codexRemovalLifecycleFixture) install(t *testing.T) {
	t.Helper()
	fixture.runApply(t)
	if len(fixture.requests) != 1 {
		t.Fatalf("install requests = %#v, want one", fixture.requests)
	}
	fixture.assertRequest(t, fixture.requests[0], "add")
}

func (fixture *codexRemovalLifecycleFixture) installLegacyClaim(t *testing.T) durablecarrier.ManagedCarrierClaim {
	t.Helper()
	fixture.install(t)
	installed := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)[0]
	legacy, err := durablecarrier.NewManagedCarrierClaim(installed.Owner(), installed.Identity(), installed.InstallRequest(), installed.Provenance())
	if err != nil {
		t.Fatal(err)
	}
	paths, err := daempaths.Resolve(fixture.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Remove(t.Context(), installed); err != nil {
		t.Fatal(err)
	}
	owner := testkit.MustObservedPathReference(t, paths.StatefilePath)
	if _, err := store.Upsert(t.Context(), legacy, owner); err != nil {
		t.Fatal(err)
	}
	return legacy
}

func (fixture *codexRemovalLifecycleFixture) attachAtOriginalHome(t *testing.T) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	exit := clipkg.RunWithOptions([]string{"attach", "extension", "documents", "--manifest", fixture.manifestPath, "--original-home", fixture.codexHome}, clipkg.RunOptions{
		Context: t.Context(), Stdin: strings.NewReader("yes\n"), Stdout: &out, Stderr: &diagnostic,
		StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
		ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) { return "yes", nil },
	})
	if exit != 0 {
		t.Fatalf("attach exit=%d stdout=%s stderr=%s", exit, &out, &diagnostic)
	}
}

func (fixture *codexRemovalLifecycleFixture) refresh(t *testing.T, id string, wantExit int) string {
	t.Helper()
	var out, stderr bytes.Buffer
	calls := 0
	options := clipkg.RunOptions{Stdout: &out, Stderr: &stderr}
	options.RefreshExecuteOptions.CommandOptions.Runner = func(_ context.Context, req subprocess.CommandRequest) subprocess.CommandResult {
		calls++
		home, err := filepath.EvalSymlinks(os.Getenv("CODEX_HOME"))
		if err != nil || req.Command != "codex" || !slices.Contains(req.Env, "CODEX_HOME="+home) {
			t.Fatalf("refresh child did not use the selected home %q: %v", home, err)
		}
		return subprocess.CommandResult{Started: true, HasExitCode: true}
	}
	exit := testkit.RunVerboseCLIWithOptions([]string{"refresh", "extension", id, "--manifest", fixture.manifestPath, "--yes", "--json"}, options)
	var report struct {
		Result struct {
			Reason      string   `json:"reason_code"`
			Remediation []string `json:"remediation"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("refresh %s: invalid report: %v; stderr=%s", id, err, &stderr)
	}
	if exit != wantExit || wantExit == 0 && calls != 1 || wantExit != 0 && (calls != 0 || report.Result.Reason != "mutation_authority") {
		t.Fatalf("refresh %s: exit=%d calls=%d report=%s stderr=%s", id, exit, calls, &out, &stderr)
	}
	return strings.Join(report.Result.Remediation, "\n")
}

func (fixture *codexRemovalLifecycleFixture) removeDeclaration(t *testing.T) {
	t.Helper()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI(
		[]string{
			"remove", "extension", "documents",
			"--manifest", fixture.manifestPath,
			"--json",
		},
		&stdout,
		&stderr,
	)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf(
			"remove declaration exitCode=%d stdout=%q stderr=%q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}

func (fixture *codexRemovalLifecycleFixture) runApply(t *testing.T) {
	t.Helper()
	exitCode, stdout, stderr := fixture.runApplyWithRunner(
		t,
		func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			switch {
			case len(request.Args) >= 2 && request.Args[1] == "add":
				fixture.writeConfig(t, true)
				testkit.WriteFile(
					t,
					filepath.Dir(fixture.selectedCacheFile),
					filepath.Base(fixture.selectedCacheFile),
					"selected cache\n",
				)
			case len(request.Args) >= 2 && request.Args[1] == "remove":
				fixture.removeSelectedCache(t)
				fixture.writeConfig(t, false)
			default:
				t.Fatalf("unexpected Codex request: %#v", request)
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	)
	if exitCode != 0 || stderr != "" {
		t.Fatalf("apply exitCode=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
	}
}

func (fixture *codexRemovalLifecycleFixture) runApplyWithRunner(
	t *testing.T,
	runner subprocess.CommandRunner,
) (int, string, string) {
	t.Helper()
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(ctx context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			fixture.requests = append(fixture.requests, request)
			return runner(ctx, request)
		},
	})
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLIWithOptions(
		[]string{"apply", "--manifest", fixture.manifestPath, "--yes", "--json"},
		clipkg.RunOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			ApplyExecuteOptions: applyworkflow.ExecuteOptions{
				HostRouteExecutor: executor,
			},
		},
	)
	return exitCode, stdout.String(), stderr.String()
}

func (fixture *codexRemovalLifecycleFixture) writeConfig(
	t *testing.T,
	selectedPresent bool,
) {
	t.Helper()
	selected := ""
	if selectedPresent {
		selected = `
[plugins."documents@openai-primary-runtime"]
enabled = true
`
	}
	content := `model = "gpt-test"

[marketplaces.openai-primary-runtime]
source = "https://example.invalid/openai-primary-runtime.git"
` + selected + `
[plugins."documents@private"]
enabled = false

[plugins."sibling@openai-primary-runtime"]
`
	testkit.WriteFile(t, fixture.codexHome, "config.toml", content)
}

func (fixture *codexRemovalLifecycleFixture) removeSelectedCache(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(fixture.selectedCacheRoot); err != nil {
		t.Fatal(err)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertRequest(
	t *testing.T,
	request subprocess.CommandRequest,
	operation string,
) {
	t.Helper()
	wantArgs := []string{
		"plugin",
		operation,
		"documents@openai-primary-runtime",
		"--json",
	}
	if request.Command != "codex" ||
		!slices.Equal(request.Args, wantArgs) ||
		request.WorkDir != fixture.root {
		t.Fatalf("request = %#v, want codex %v in %q", request, wantArgs, fixture.root)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertClaimCount(t *testing.T, want int) {
	t.Helper()
	if got := len(loadCLIGlobalCarrierClaims(t, fixture.manifestPath)); got != want {
		t.Fatalf("global claims = %d, want %d", got, want)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertPendingRemovalCount(
	t *testing.T,
	want int,
) {
	t.Helper()
	snapshot, err := statefile.Load(
		t.Context(),
		filepath.Join(fixture.root, ".daem", "state.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(snapshot.PendingCarrierRemovals()); got != want {
		t.Fatalf("pending removals = %d, want %d", got, want)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertRemovalBoundaries(t *testing.T) {
	t.Helper()
	testkit.AssertPathMissing(t, fixture.selectedCacheRoot)
	fixture.assertRetainedCanaries(t)

	var document map[string]any
	content, err := os.ReadFile(fixture.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tomlsyntax.DecodeAdmitted(t.Context(), content, &document); err != nil {
		t.Fatal(err)
	}
	plugins, ok := document["plugins"].(map[string]any)
	if !ok {
		t.Fatalf("Codex plugins config = %#v, want table", document["plugins"])
	}
	if _, present := plugins["documents@openai-primary-runtime"]; present {
		t.Fatalf("selected Codex plugin relation remains: %#v", plugins)
	}
	for _, key := range []string{
		"documents@private",
		"sibling@openai-primary-runtime",
	} {
		if _, present := plugins[key]; !present {
			t.Fatalf("retained Codex plugin relation %q is absent: %#v", key, plugins)
		}
	}
	if document["model"] != "gpt-test" {
		t.Fatalf("unrelated Codex config model = %#v, want retained", document["model"])
	}
	marketplaces, ok := document["marketplaces"].(map[string]any)
	if !ok {
		t.Fatalf("Codex marketplaces config = %#v, want retained table", document["marketplaces"])
	}
	if _, present := marketplaces["openai-primary-runtime"]; !present {
		t.Fatalf("selected marketplace registration is absent: %#v", marketplaces)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertSelectedPresent(t *testing.T) {
	t.Helper()
	testkit.AssertFileContent(t, fixture.selectedCacheFile, "selected cache\n")

	var document map[string]any
	content, err := os.ReadFile(fixture.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tomlsyntax.DecodeAdmitted(t.Context(), content, &document); err != nil {
		t.Fatal(err)
	}
	plugins, ok := document["plugins"].(map[string]any)
	if !ok {
		t.Fatalf("Codex plugins config = %#v, want table", document["plugins"])
	}
	if _, present := plugins["documents@openai-primary-runtime"]; !present {
		t.Fatalf("selected Codex plugin relation is absent: %#v", plugins)
	}
}

func (fixture *codexRemovalLifecycleFixture) assertRetainedCanaries(t *testing.T) {
	t.Helper()
	for path, content := range fixture.canaries {
		testkit.AssertFileContent(t, path, content)
	}
}
