package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestRunApplyDryRunPlansLockedHookContribution(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath := filepath.Join(tempDir, "daem.toml")
	testkit.WriteHookManifestAndLock(t, tempDir, `
version = 1
targets = ["claude-code"]

[[hook]]
name = "protect-env"
event = "PostToolUse"
command = "python3 hooks/protect.py"
targets = ["claude-code"]
`)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{"apply", "--manifest", manifestPath, "--dry-run"}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if !strings.Contains(stdout.String(), `reason=missing_output`) {
		t.Fatalf("stdout = %q, want missing_output action", stdout.String())
	}
	if !strings.Contains(stdout.String(), `resource="hook/protect-env"`) {
		t.Fatalf("stdout = %q, want canonical Hook subject action", stdout.String())
	}
}

func TestRunStatusReportsDirectoryAtManagedHookSettingsDestination(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath := filepath.Join(tempDir, "daem.toml")
	if err := os.MkdirAll(filepath.Join(tempDir, ".claude/settings.json"), 0o700); err != nil {
		t.Fatalf("MkdirAll returned error: %v", err)
	}

	testkit.WriteHookManifestAndLock(t, tempDir, `
version = 1
targets = ["claude-code"]

[[hook]]
name = "protect-env"
event = "PostToolUse"
command = "python3 hooks/protect.py"
targets = ["claude-code"]
`)
	testkit.WriteHookAggregateStateFromLock(t, tempDir)

	code, report, diagnostic := testkit.RunCapturedCLI("status", "--manifest", manifestPath, "--json")
	if code != 0 {
		t.Fatalf("status failed: %d %s %s", code, report, diagnostic)
	}
	plan := clijson.DecodePlan(t, []byte(report))
	requirePlanReason(t, plan, "missing_live_observation")
	code, preview, stderrText := testkit.RunCapturedCLI("apply", "--manifest", manifestPath, "--dry-run", "--json")
	if code != 1 || !strings.Contains(preview, "aggregate destination is not a regular file") || strings.Contains(preview, "native configuration rules") {
		t.Fatalf("apply preview did not report the ordinary file-type refusal: %d %s %s", code, preview, stderrText)
	}
}
