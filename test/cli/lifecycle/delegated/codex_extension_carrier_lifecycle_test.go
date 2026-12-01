package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	clipkg "github.com/isty2e/daem/internal/cli"
	"github.com/isty2e/daem/internal/subprocess"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestUnavailableCodexInventoryPreservesIndependentWork(t *testing.T) {
	f := newCodexRemovalLifecycleFixture(t)
	f.install(t)
	claim := loadCLIGlobalCarrierClaims(t, f.manifestPath)[0]
	const manifest = `
version = 1
targets = ["codex", "claude-code"]
[[extension]]
id = "documents"
targets = ["codex"]
carrier = "codex-plugin"
scope = "global"
source = { marketplace = "documents@openai-primary-runtime" }
[instructions.project]
source = "instructions.md"
targets = ["claude-code"]
[instructions.project.target.claude-code]
render_to = "CLAUDE.md"
mode = "copy"
`
	const instructions = "Independent instructions.\n"
	testkit.WriteFile(t, f.root, "instructions.md", instructions)
	testkit.WriteFile(t, f.root, "daem.toml", manifest)
	runExtensionAuthoringLock(t, f.manifestPath, filepath.Join(f.root, "daem.lock.toml"))

	missing := filepath.Join(f.root, "missing-home")
	t.Setenv("CODEX_HOME", missing)
	exit, stdout, stderr := f.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("retaining Codex management must not invoke Codex")
		return subprocess.CommandResult{}
	})
	if exit != 0 {
		t.Fatalf("apply exit=%d: %s %s", exit, stdout, stderr)
	}
	testkit.AssertFileContent(t, filepath.Join(f.root, "CLAUDE.md"), instructions)
	testkit.AssertPathMissing(t, missing)
	claims := loadCLIGlobalCarrierClaims(t, f.manifestPath)
	if len(claims) != 1 || !claims[0].ExactEqual(claim) {
		t.Fatalf("apply changed the retained claim: %v", claims)
	}

	for _, tc := range []struct {
		name, home, config string
		wantSelected       bool
	}{
		{name: "unresolved home", home: missing},
		{name: "malformed document", home: f.codexHome, config: "[", wantSelected: true},
		{name: "unsupported entry", home: f.codexHome, config: `plugins."documents@openai-primary-runtime" = 42`, wantSelected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CODEX_HOME", tc.home)
			if tc.config != "" {
				testkit.WriteFile(t, tc.home, "config.toml", tc.config)
			}
			for _, check := range []bool{false, true} {
				args := []string{"status", "--manifest", f.manifestPath, "--json"}
				wantExit := 0
				if check {
					args = append(args, "--check")
					wantExit = 1
				}
				var out, stderr bytes.Buffer
				if exit := testkit.RunVerboseCLI(args, &out, &stderr); exit != wantExit {
					t.Fatalf("status check=%v: exit=%d want=%d: %s %s", check, exit, wantExit, &out, &stderr)
				}
				result := clijson.DecodePlan(t, out.Bytes())
				if *result.CheckClean || len(result.Actions) != 1 || result.Actions[0].Kind != "noop" || !slices.Equal(result.Actions[0].Targets, []string{"claude-code"}) ||
					len(result.RelationActions) != 1 || len(result.CarrierAdoptions) != 0 {
					t.Fatalf("unexpected check or selected work: %s", &out)
				}
				row := result.RelationActions[0]
				homes := row.CodexHome
				if row.Kind != "retain" || row.CorrelationState != "unavailable_evidence" || homes == nil || homes.Recorded == nil || *homes.Recorded != claim.CodexHome().Locator() ||
					(homes.Selected != nil) != tc.wantSelected || tc.wantSelected && *homes.Selected != claim.CodexHome().Locator() {
					t.Fatalf("incorrect retained management or evidence: %s", &out)
				}
			}
		})
	}
}

func TestCodexExtensionCarrierPublicCLIApplyYesDelegatesAdmittedHostRoute(t *testing.T) {
	tempDir := t.TempDir()
	codexHome := filepath.Join(tempDir, "codex-home")
	if err := os.Mkdir(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexHome)
	manifestPath := filepath.Join(tempDir, "daem.toml")
	testkit.WriteFile(t, tempDir, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	runExtensionAuthoringCLI(
		t,
		"add", "extension", "documents-managed", "documents@openai-primary-runtime",
		"--manifest", manifestPath,
		"--target", "codex",
		"--scope", "global",
	)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{"lock", "--manifest", manifestPath}, &stdout, &stderr)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("lock write exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	var requests []subprocess.CommandRequest
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(ctx context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			requests = append(requests, request)
			if err := os.WriteFile(
				filepath.Join(codexHome, "config.toml"),
				[]byte("[plugins.\"documents@openai-primary-runtime\"]\n"),
				0o600,
			); err != nil {
				return subprocess.CommandResult{Started: true, Err: err}
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})
	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLIWithOptions(
		[]string{"apply", "--manifest", manifestPath, "--dry-run", "--json"},
		clipkg.RunOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			ApplyExecuteOptions: applyworkflow.ExecuteOptions{
				HostRouteExecutor: executor,
			},
		},
	)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("apply --dry-run --json exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	if len(requests) != 0 {
		t.Fatalf("dry-run host route requests = %#v, want none", requests)
	}
	dryRunPayload := clijson.DecodePlan(t, stdout.Bytes())
	if len(dryRunPayload.HostRouteAttempts) != 0 {
		t.Fatalf("dry-run host_route_attempts = %#v, want none", dryRunPayload.HostRouteAttempts)
	}
	assertCLIHostRouteDryRunDisclosure(t, dryRunPayload.RelationActions, hostRouteDisclosureExpectation{
		namespace: "codex.plugin-carrier",
		name:      "documents-managed",
		target:    "codex",
		scope:     "global",
		routeID:   codexPluginRoute(t).RouteID(),
		attempt:   false,
	})
	assertNoCarrierInstallConvergenceClaims(t, stdout.String())

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLIWithOptions(
		[]string{"apply", "--manifest", manifestPath, "--yes", "--json"},
		clipkg.RunOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			ApplyExecuteOptions: applyworkflow.ExecuteOptions{
				HostRouteExecutor: executor,
			},
		},
	)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("apply --yes --json exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	if len(requests) != 1 ||
		requests[0].Command != "codex" ||
		!slices.Equal(requests[0].Args, []string{"plugin", "add", "documents@openai-primary-runtime", "--json"}) ||
		requests[0].WorkDir != tempDir {
		t.Fatalf("host route requests = %#v, want one Codex plugin add request", requests)
	}
	applyPayload := clijson.DecodeApplyResult(t, stdout.Bytes())
	assertCLICodexHostRouteAttemptJSON(t, applyPayload.HostRouteAttempts, "attempted_observed_present", "observed_present")
	assertCLIHostRouteAttemptObservedPresentCommandSuccessJSON(t, applyPayload.HostRouteAttempts[0])
	if len(applyPayload.DelegateAttempts) != 0 {
		t.Fatalf("delegate_attempts = %#v, want none for carrier host route", applyPayload.DelegateAttempts)
	}
	assertNoCarrierInstallConvergenceClaims(t, stdout.String())

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLI([]string{"status", "--manifest", manifestPath, "--json"}, &stdout, &stderr)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("status --json exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	statusPayload := clijson.DecodePlan(t, stdout.Bytes())
	assertCLICodexHostRouteAttemptJSON(t, statusPayload.HostRouteAttempts, "attempted_observed_present", "observed_present")
	assertCLIHostRouteConvergedDisclosure(t, statusPayload.RelationActions, hostRouteDisclosureExpectation{
		namespace: "codex.plugin-carrier",
		name:      "documents-managed",
		target:    "codex",
		scope:     "global",
		routeID:   codexPluginRoute(t).RouteID(),
	})
	assertNoCarrierInstallConvergenceClaims(t, stdout.String())

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLIWithOptions(
		[]string{"apply", "--manifest", manifestPath, "--yes", "--json"},
		clipkg.RunOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			ApplyExecuteOptions: applyworkflow.ExecuteOptions{
				HostRouteExecutor: executor,
			},
		},
	)
	if exitCode != 0 || stderr.Len() != 0 || len(requests) != 1 {
		t.Fatalf("repeat apply exitCode=%d requests=%#v stdout=%q stderr=%q, want no second host attempt", exitCode, requests, stdout.String(), stderr.String())
	}
	retryPayload := clijson.DecodeApplyResult(t, stdout.Bytes())
	if len(retryPayload.HostRouteAttempts) != 0 {
		t.Fatalf("repeat apply host_route_attempts = %#v, want none for converged relation", retryPayload.HostRouteAttempts)
	}
	assertNoCarrierInstallConvergenceClaims(t, stdout.String())
}
