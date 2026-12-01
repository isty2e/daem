package cli_test

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	clipkg "github.com/isty2e/daem/internal/cli"
	"github.com/isty2e/daem/internal/effect/execute/delegate"
	"github.com/isty2e/daem/internal/realization/aggregate"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/subprocess"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/execcheck"
)

func TestMCPPublicCLIApplyNeverPrintsOrPersistsResolvedEnvironmentValue(t *testing.T) {
	for _, test := range []struct {
		name       string
		outputArgs []string
	}{
		{name: "human"},
		{name: "verbose", outputArgs: []string{"--verbose"}},
		{name: "json", outputArgs: []string{"--json"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const (
				sourceName = "DAEM_TEST_SECRET_ENV_REF"
				secret     = "super-secret-value"
			)
			t.Setenv(sourceName, secret)
			project := newMCPCLIProject(t)
			spec := mcpManifestSpec{
				Command: "secret-boundary-daem-test",
				Args:    []string{"--serve", "context7"},
				Env:     map[string]string{"API_TOKEN": sourceName},
			}
			writeMCPManifest(t, project.root, spec)
			runMCPLock(t, project)

			args := []string{"apply", "--manifest", project.manifestPath, "--target", "claude-code", "--yes"}
			args = append(args, test.outputArgs...)
			delegateRuns := 0
			exitCode, stdout, stderr := runMCPCLIWithOptions(t, args, clipkg.RunOptions{
				ApplyExecuteOptions: applyworkflow.ExecuteOptions{
					DelegateExecutor: delegate.NewExecutor(delegate.Options{
						Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
							delegateRuns++
							if !slices.Contains(request.Env, "API_TOKEN="+secret) {
								t.Fatal("delegate did not receive the launch-time API_TOKEN value")
							}
							return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
						},
					}),
				},
			})
			if exitCode != 0 || stderr != "" || delegateRuns != 1 {
				t.Fatalf("apply exitCode=%d delegateRuns=%d stdout=%q stderr=%q", exitCode, delegateRuns, stdout, stderr)
			}
			assertMCPDelegateNoSecretLeak(t, "stdout", stdout)
			assertMCPEnvironmentFilesContainNoSecret(t, project, filepath.Join(project.root, aggregate.ClaudeProjectMCPConfigPath))
		})
	}
}

func TestMCPPublicCLIApplyGlobalEnvironmentReferencesRemainSymbolic(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	const (
		sourceName  = "DAEM_TEST_CROSS_TARGET_SHARED"
		ambientName = "DAEM_TEST_CROSS_TARGET_AMBIENT"
	)
	for _, test := range []struct {
		name  string
		value string
	}{
		{name: "sources absent"},
		{name: "values remain runtime only", value: "super-secret-value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, name := range []string{sourceName, ambientName} {
				if test.value == "" {
					unsetEnvForMCPDelegateTest(t, name)
				} else {
					t.Setenv(name, test.value)
				}
			}
			project := newMCPCLIProject(t)
			home := filepath.Join(project.root, "host-home")
			t.Setenv("HOME", home)
			writeGlobalMCPEnvironmentManifest(t, project.root, sourceName, ambientName)
			runMCPLock(t, project)

			stdout := runMCPCLIExpect(t, 0, "apply symbolic environment references", "apply", "--manifest", project.manifestPath, "--yes", "--json")
			result := clijson.DecodeApplyResult(t, []byte(stdout))
			if result.HasErrors || result.ActionCount != 4 || len(result.DelegateAttempts) != 0 {
				t.Fatalf("result = %#v, want four config projections and no delegate attempts", result)
			}

			claudePath := filepath.Join(home, strings.TrimPrefix(aggregate.ClaudeGlobalMCPConfigPath, "~/"))
			codexPath := filepath.Join(home, strings.TrimPrefix(aggregate.CodexGlobalMCPConfigPath, "~/"))
			openCodePath := filepath.Join(home, strings.TrimPrefix(aggregate.OpenCodeGlobalMCPConfigPath, "~/"))
			antigravityPath := filepath.Join(home, strings.TrimPrefix(aggregate.AntigravityGlobalMCPConfigPath, "~/"))
			claude, present, err := mcpcodec.ExtractClaudeGlobalMCPServerProjection(testkit.ReadFile(t, claudePath), "claude-global")
			if err != nil || !present || !maps.Equal(claude.Env, map[string]string{"TOKEN": "${" + sourceName + "}"}) {
				t.Fatalf("Claude projection = %#v, present=%t, err=%v; want the aliased reference", claude, present, err)
			}
			codexBefore := testkit.ReadFile(t, codexPath)
			codex, present, err := mcpcodec.ExtractCodexGlobalMCPServerProjection(codexBefore, "codex-global")
			if err != nil || !present || !slices.Equal(codex.EnvVars, []string{sourceName}) {
				t.Fatalf("Codex projection = %#v, present=%t, err=%v; want the same-name reference", codex, present, err)
			}
			openCode, present, err := mcpcodec.ExtractOpenCodeGlobalMCPServerProjection(testkit.ReadFile(t, openCodePath), "opencode-global")
			if err != nil || !present || !maps.Equal(openCode.Environment, map[string]string{"TOKEN": "{env:" + sourceName + "}"}) {
				t.Fatalf("OpenCode projection = %#v, present=%t, err=%v; want the aliased reference", openCode, present, err)
			}
			antigravity, present, err := mcpcodec.ExtractAntigravityGlobalMCPServerProjection(testkit.ReadFile(t, antigravityPath), "antigravity-global")
			if err != nil || !present || antigravity.Command != "npx" || !slices.Equal(antigravity.Args, []string{"-y", "@example/antigravity-mcp"}) {
				t.Fatalf("Antigravity projection = %#v, present=%t, err=%v; want the entry without an env field", antigravity, present, err)
			}
			locked, err := lockfile.Load(t.Context(), project.lockfilePath)
			if err != nil {
				t.Fatalf("load lock: %v", err)
			}
			rows := locked.Locked.Subjects()
			ambientIndex := slices.IndexFunc(rows, func(row lock.LockedSubjectContract) bool { return row.SubjectID().Key() == "antigravity-global" })
			if ambientIndex < 0 || !slices.Equal(rows[ambientIndex].MCPEnvironmentSources(), []string{ambientName}) {
				t.Fatal("Antigravity lock row does not retain its ambient environment name")
			}
			assertMCPDelegateNoSecretLeak(t, "stdout", stdout)
			assertMCPEnvironmentFilesContainNoSecret(t, project, claudePath, codexPath, openCodePath, antigravityPath)

			if test.value == "" {
				assertMCPEnvironmentDoesNotBlockUnrelatedApply(t, project, codexPath, codexBefore)
			}
		})
	}
}

func assertMCPEnvironmentDoesNotBlockUnrelatedApply(t *testing.T, project mcpCLIProject, configPath string, before []byte) {
	t.Helper()
	const instructions = "Unrelated instructions update.\n"
	testkit.WriteFile(t, project.root, "instructions/AGENTS.md", instructions)
	manifest := testkit.ReadFile(t, project.manifestPath)
	testkit.WriteFile(t, project.root, "daem.toml", string(manifest)+`
[instructions.project]
source = "instructions/AGENTS.md"
targets = ["codex"]
`)
	runMCPLock(t, project)

	stdout := runMCPCLIExpect(t, 0, "apply with current MCP binding and an absent source", "apply", "--manifest", project.manifestPath, "--target", "codex", "--yes", "--json")
	result := clijson.DecodeApplyResult(t, []byte(stdout))
	if result.HasErrors || result.ActionCount != 1 {
		t.Fatalf("result = %#v, want one committed instruction change", result)
	}
	if got := testkit.ReadFile(t, filepath.Join(project.root, "AGENTS.md")); string(got) != instructions {
		t.Fatalf("applied instructions = %q, want %q", got, instructions)
	}
	if got := testkit.ReadFile(t, configPath); !bytes.Equal(got, before) {
		t.Fatal("apply changed the already-current Codex MCP config")
	}
}

func TestMCPPublicCLIApplyDelegatedRouteMissingEnvDoesNotLaunchRunner(t *testing.T) {
	const missingName = "DAEM_TEST_MISSING_ENV_REF"
	const presentName = "DAEM_TEST_PRESENT_ENV_REF"
	unsetEnvForMCPDelegateTest(t, missingName)
	t.Setenv(presentName, "super-secret-value")
	canary := execcheck.New(t, "must-not-run-daem-test")
	project := newMCPCLIProject(t)
	spec := mcpManifestSpec{
		Command: "must-not-run-daem-test",
		Args:    []string{"--serve", "context7"},
		Env:     map[string]string{"API_TOKEN": missingName, "AUX_TOKEN": presentName},
	}
	writeMCPManifest(t, project.root, spec)
	runMCPLock(t, project)

	stdout := runMCPCLIExpect(t, 1, "apply with missing delegate environment", "apply", "--manifest", project.manifestPath, "--target", "claude-code", "--yes", "--json")
	result := clijson.DecodeApplyResult(t, []byte(stdout))
	clijson.RequireApplyFailure(t, result, applyworkflow.FailureReasonDelegateAttemptFailed, applyworkflow.FailurePhaseExecution, applyworkflow.FailureOutcomeIncomplete)
	if result.ActionCount != 1 || len(result.DelegateActions) != 1 || len(result.DelegateAttempts) != 1 {
		t.Fatalf("result = %#v, want the committed projection and the failed delegate attempt", result)
	}
	assertMCPDelegateActionDisclosure(t, result.DelegateActions[0], "scheduled", "allow", true, "plain", spec)
	assertMCPDelegateAttemptJSON(t, result.DelegateAttempts[0], "failed", durableattempt.DelegateReasonMissingEnvRef)
	execcheck.AssertClean(t, canary, "missing delegate environment")

	configPath := filepath.Join(project.root, aggregate.ClaudeProjectMCPConfigPath)
	entry, present, err := mcpcodec.ExtractClaudeProjectMCPServerProjection(testkit.ReadFile(t, configPath), "context7")
	if err != nil || !present || !maps.Equal(entry.Env, map[string]string{"API_TOKEN": "${" + missingName + "}", "AUX_TOKEN": "${" + presentName + "}"}) {
		t.Fatalf("Claude project projection = %#v, present=%t, err=%v; want the symbolic references", entry, present, err)
	}
	state := loadMCPStatefile(t, project.root)
	assertMCPStateSubject(t, state, "context7")
	assertSingleMCPDelegateAttempt(t, state, durableattempt.DelegateStatusFailed, durableattempt.DelegateReasonMissingEnvRef)
	assertMCPDelegateNoSecretLeak(t, "stdout", stdout)
	assertMCPEnvironmentFilesContainNoSecret(t, project, configPath)
}

func writeGlobalMCPEnvironmentManifest(t *testing.T, root, sourceName, ambientName string) {
	t.Helper()
	testkit.WriteFile(t, root, "daem.toml", `version = 1
targets = ["claude-code", "codex", "opencode", "antigravity-cli"]

[[mcp_server]]
name = "claude-global"
targets = ["claude-code"]
scope = "global"
transport = "stdio"
command = "npx"
args = ["-y", "@example/claude-mcp"]
env = { TOKEN = { from_env = "`+sourceName+`" } }

[[mcp_server]]
name = "codex-global"
targets = ["codex"]
scope = "global"
transport = "stdio"
command = "npx"
args = ["-y", "@example/codex-mcp"]
env = { `+sourceName+` = { from_env = "`+sourceName+`" } }

[[mcp_server]]
name = "opencode-global"
targets = ["opencode"]
scope = "global"
transport = "stdio"
command = "npx"
args = ["-y", "@example/opencode-mcp"]
env = { TOKEN = { from_env = "`+sourceName+`" } }

[[mcp_server]]
name = "antigravity-global"
targets = ["antigravity-cli"]
scope = "global"
transport = "stdio"
command = "npx"
args = ["-y", "@example/antigravity-mcp"]
env = { `+ambientName+` = { from_env = "`+ambientName+`" } }
`)
}

func assertMCPEnvironmentFilesContainNoSecret(t *testing.T, project mcpCLIProject, configPaths ...string) {
	t.Helper()
	for _, path := range append([]string{project.lockfilePath, filepath.Join(project.root, ".daem", "state.json")}, configPaths...) {
		assertMCPDelegateNoSecretLeak(t, path, string(testkit.ReadFile(t, path)))
	}
	recoveryDir := filepath.Join(project.root, ".daem", "recovery")
	entries, err := os.ReadDir(recoveryDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read recovery directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("recovery entries = %#v, want no persisted transaction artifacts", entries)
	}
}
