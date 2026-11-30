package cli_test

import (
	"bytes"
	"context"
	"fmt"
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
	refreshworkflow "github.com/isty2e/daem/internal/workflow/refresh"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/execcheck"
)

func TestCodexLocatedClaimRepairsAndRemovesThroughHomeAlias(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	if err := os.Symlink(fixture.codexHome, filepath.Join(fixture.root, "home-link")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "home-link")
	fixture.install(t)
	fixture.assertClaimCount(t, 1)
	installed := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)[0]
	if !durablecarrier.CodexHomeQualifies(installed.CodexHome(), testkit.MustObservedPathReference(t, fixture.codexHome)) {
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
		!durablecarrier.CodexHomeQualifies(claims[0].CodexHome(), testkit.MustObservedPathReference(t, fixture.codexHome)) {
		t.Fatalf("adoption did not record the observed home: %+v", claims)
	}
	testkit.AssertFileContent(t, fixture.configPath, string(content))
	execcheck.AssertClean(t, canary, "Codex adoption")
}

func TestCodexRefreshDoesNotUseAnotherHomeOrOverlapRecordedRemoval(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	refresh := func(id string) (refreshworkflow.CommandResult, error) {
		t.Helper()
		return refreshworkflow.PlanDryRun(t.Context(), refreshworkflow.CommandInput{
			ManifestPath: fixture.manifestPath, ExtensionID: id,
		}, refreshworkflow.PlanOptions{})
	}
	if _, err := refresh("documents"); err != nil {
		t.Fatalf("exact owned plugin could not refresh at its recorded home: %v", err)
	}
	const plugin = "[plugins.\"documents@openai-primary-runtime\"]\nenabled=true\n"
	other := filepath.Join(fixture.root, "other")
	testkit.WriteFile(t, other, "config.toml", plugin)
	t.Setenv("CODEX_HOME", other)
	if result, err := refresh("documents"); err == nil || result.ReasonCode != refreshworkflow.ReasonMutationAuthority {
		t.Fatalf("owned plugin refresh accepted another home: %+v, %v", result, err)
	}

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
	if result, err := refresh("sibling"); err == nil || result.ReasonCode != refreshworkflow.ReasonMutationAuthority {
		t.Fatalf("same-marketplace refresh overlapped an unfinished removal: %+v, %v", result, err)
	}
	testkit.WriteFile(t, other, "config.toml", sibling)
	t.Setenv("CODEX_HOME", other)
	if _, err := refresh("sibling"); err != nil {
		t.Fatalf("external plugin refresh was blocked by a disjoint home: %v", err)
	}
	fixture.assertPendingRemovalCount(t, 1)
	fixture.assertClaimCount(t, 1)
}

func TestCodexUnreadableInventoryKeepsUnchangedClaimAndAllowsIndependentApply(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	before := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)[0]

	manifest := strings.Replace(codexGlobalRemovalManifest(), `targets = ["codex"]`, `targets = ["codex", "claude-code"]`, 1)
	manifest = strings.Replace(manifest, `carrier = "codex-plugin"`, "carrier = \"codex-plugin\"\ntargets = [\"codex\"]", 1)
	manifest += `
[[mcp_server]]
name = "independent-server"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "true"
`
	testkit.WriteFile(t, fixture.root, "daem.toml", manifest)
	runExtensionAuthoringLock(t, fixture.manifestPath, filepath.Join(fixture.root, "daem.lock.toml"))

	const malformed = "[plugins.\n"
	testkit.WriteFile(t, fixture.codexHome, "config.toml", malformed)
	exitCode, stdout, stderr := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("unchanged Codex management invoked a host route")
		return subprocess.CommandResult{}
	})
	if exitCode != 0 || stderr != "" {
		t.Fatalf("independent apply exit=%d stdout=%q stderr=%q", exitCode, stdout, stderr)
	}
	config, err := os.ReadFile(filepath.Join(fixture.root, ".mcp.json"))
	if err != nil || !bytes.Contains(config, []byte("independent-server")) {
		t.Fatalf("independent Claude MCP change was not applied: %q, %v", config, err)
	}
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 || !claims[0].ExactEqual(before) {
		t.Fatalf("unreadable Codex config changed the prior claim: %v", claims)
	}
	testkit.AssertFileContent(t, fixture.configPath, malformed)

	var statusOut, statusErr bytes.Buffer
	checkExit := testkit.RunVerboseCLI(
		[]string{"status", "--manifest", fixture.manifestPath, "--check", "--json"},
		&statusOut, &statusErr,
	)
	report := clijson.DecodePlan(t, statusOut.Bytes())
	if checkExit != 1 || report.CheckClean == nil || *report.CheckClean ||
		len(report.RelationActions) != 1 || report.RelationActions[0].Kind != "retain" {
		t.Fatalf("status did not show retained management separately from a clean observation: %s; %s", statusOut.String(), statusErr.String())
	}
}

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

func TestCodexLegacyClaimDoesNotAuthorizeWorkAtAnotherHome(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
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

	otherHome := filepath.Join(fixture.root, "other-codex-home")
	if err := os.Mkdir(otherHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", otherHome)
	noRunner := func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("legacy management invoked Codex at an unproved home")
		return subprocess.CommandResult{}
	}
	exit, stdout, stderr := fixture.runApplyWithRunner(t, noRunner)
	if exit != 0 || stderr != "" {
		t.Fatalf("unchanged legacy declaration exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	var out, errOut bytes.Buffer
	exit = testkit.RunVerboseCLI([]string{"status", "--manifest", fixture.manifestPath, "--check", "--json"}, &out, &errOut)
	rows := clijson.DecodePlan(t, out.Bytes()).RelationActions
	selected, err := filepath.EvalSymlinks(otherHome)
	if err != nil {
		t.Fatal(err)
	}
	if exit != 0 || len(rows) != 1 || rows[0].Kind != "retain" || rows[0].CorrelationState != "missing" ||
		rows[0].CodexHome == nil || rows[0].CodexHome.Recorded != nil ||
		rows[0].CodexHome.Selected == nil || *rows[0].CodexHome.Selected != selected {
		t.Fatalf("legacy status did not distinguish retained management from presence: exit=%d %s %s", exit, &out, &errOut)
	}

	testkit.WriteFile(t, fixture.root, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	refuseRetirement := func() {
		t.Helper()
		code, report, diagnostics := fixture.runApplyWithRunner(t, noRunner)
		if code != 1 || diagnostics != "" || !strings.Contains(report, "block_location") {
			t.Fatalf("unqualified retirement exit=%d stdout=%q stderr=%q", code, report, diagnostics)
		}
		claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
		if len(claims) != 1 || !claims[0].ExactEqual(legacy) {
			t.Fatalf("unqualified retirement changed the legacy claim: %v", claims)
		}
		fixture.assertPendingRemovalCount(t, 0)
		fixture.assertSelectedPresent(t)
	}
	refuseRetirement() // The removed declaration still has a lock row.
	runExtensionAuthoringLock(t, fixture.manifestPath, filepath.Join(fixture.root, "daem.lock.toml"))
	refuseRetirement() // Absence at the other home cannot retire the old claim.
	testkit.AssertPathMissing(t, filepath.Join(otherHome, "config.toml"))

	const copyAtOtherHome = "[plugins.\"documents@openai-primary-runtime\"]\nenabled = true\n"
	testkit.WriteFile(t, otherHome, "config.toml", copyAtOtherHome)
	refuseRetirement() // Exact presence at the other home is not authority either.
	testkit.AssertFileContent(t, filepath.Join(otherHome, "config.toml"), copyAtOtherHome)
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
	fixture.assertClaimCount(t, 0)
	fixture.assertPendingRemovalCount(t, 0)
	fixture.assertSelectedPresent(t)
	fixture.assertRetainedCanaries(t)
	execcheck.AssertClean(t, canary, "Codex unmanage")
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
