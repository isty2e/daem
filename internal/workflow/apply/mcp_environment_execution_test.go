package apply

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/delegate"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestApplyAcceptsEmptyMCPEnvironmentAndRemovesBindingWithoutIt(t *testing.T) {
	const sourceName = "DAEM_MENV_TEST_SOURCE"
	t.Setenv(sourceName, "")
	root := t.TempDir()
	paths := applyTestPaths(t, root)
	writeApplyFile(t, paths.ManifestPath, `version = 1
targets = ["claude-code"]

[[mcp_server]]
name = "menv-test"
scope = "project"
transport = "stdio"
command = "npx"
args = ["-y", "@example/server@1.0.0"]
env = { TOKEN = { from_env = "`+sourceName+`" } }
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatalf("lock MCP binding: %v", err)
	}

	input := CommandInput{ManifestPath: paths.ManifestPath}
	prepared, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatalf("plan MCP binding: %v", err)
	}
	runs := 0
	executor := delegate.NewExecutor(delegate.Options{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			runs++
			if !slices.Contains(request.Env, "TOKEN=") {
				t.Fatal("delegate did not receive the present, empty TOKEN value")
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true}
		},
	})
	if _, err := ExecuteWithOptions(t.Context(), prepared, ExecuteOptions{DelegateExecutor: executor}); err != nil || runs != 1 {
		t.Fatalf("apply MCP binding: runs=%d, err=%v; want one successful delegate launch", runs, err)
	}

	if err := os.Unsetenv(sourceName); err != nil {
		t.Fatalf("unset removed binding's source: %v", err)
	}
	writeApplyFile(t, paths.ManifestPath, `version = 1
targets = ["claude-code"]
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatalf("lock MCP removal: %v", err)
	}
	removal, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatalf("plan MCP removal: %v", err)
	}
	result, err := ExecuteWithOptions(t.Context(), removal, ExecuteOptions{DelegateExecutor: executor})
	if err != nil || result.ActionCount != 1 || len(result.DelegateAttempts) != 0 {
		t.Fatalf("apply MCP removal: actions=%d attempts=%d err=%v; want removal only", result.ActionCount, len(result.DelegateAttempts), err)
	}
	assertApplyMCPConfigMissing(t, filepath.Join(root, aggregate.ClaudeProjectMCPConfigPath), "menv-test")
	assertApplyMCPStateSubjectMissing(t, loadApplyStatefile(t, paths.StatefilePath), "menv-test")
}
