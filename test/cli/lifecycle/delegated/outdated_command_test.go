package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/execcheck"
)

func TestOutdatedAndUpdateRefuseUnrelatedManifestEdits(t *testing.T) {
	root := t.TempDir()
	manifest, lockfile, _ := testkit.WriteLockDeltaFixture(t, root)
	before := testkit.ReadFile(t, lockfile)
	for _, args := range [][]string{{"outdated", "--check"}, {"update", "--dry-run"}, {"update"}} {
		code, stdout, stderr := testkit.RunCapturedCLI(append(args, "--manifest", manifest)...)
		if code != 1 || !strings.Contains(stderr, "daem lock") || stdout != "" {
			t.Fatalf("%v: exit %d: %s %s", args, code, stdout, stderr)
		}
		if !bytes.Equal(testkit.ReadFile(t, lockfile), before) {
			t.Fatal("changed the baseline")
		}
	}
	testkit.AssertPathMissing(t, filepath.Join(root, ".daem"))
}

func TestRunOutdatedCheckExitsZeroWhenLockIsCurrent(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath, lockfilePath, _ := testkit.WriteLockDeltaFixture(t, tempDir)

	var lockStdout bytes.Buffer
	var lockStderr bytes.Buffer
	lockExitCode := testkit.RunVerboseCLI([]string{"lock", "--manifest", manifestPath}, &lockStdout, &lockStderr)
	if lockExitCode != 0 {
		t.Fatalf("lock exitCode = %d, stderr = %q", lockExitCode, lockStderr.String())
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{"outdated", "--manifest", manifestPath, "--check"}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if !strings.Contains(stdout.String(), "outdated: selected source versions are current: "+lockfilePath) {
		t.Fatalf("stdout = %q, want current lockfile message", stdout.String())
	}
}

func TestRunOutdatedWithClaudeExtensionReportsLockRefreshOnly(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath := filepath.Join(tempDir, "daem.toml")
	lockfilePath := filepath.Join(tempDir, "daem.lock.toml")
	testkit.WriteFile(t, tempDir, "daem.toml", claudeGlobalExtensionManifest())

	var lockStdout bytes.Buffer
	var lockStderr bytes.Buffer
	lockExitCode := testkit.RunVerboseCLI([]string{"lock", "--manifest", manifestPath}, &lockStdout, &lockStderr)
	if lockExitCode != 0 {
		t.Fatalf("lock exitCode = %d, stdout = %q, stderr = %q", lockExitCode, lockStdout.String(), lockStderr.String())
	}
	beforeLockfile, err := os.ReadFile(lockfilePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{"outdated", "--manifest", manifestPath}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if !strings.Contains(stdout.String(), "outdated: selected source versions are current: "+lockfilePath) {
		t.Fatalf("stdout = %q, want current lockfile message", stdout.String())
	}
	assertNoClaudePluginUpdateClaims(t, stdout.String())
	afterLockfile, err := os.ReadFile(lockfilePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !bytes.Equal(afterLockfile, beforeLockfile) {
		t.Fatalf("outdated changed lockfile bytes")
	}

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLI([]string{"outdated", "--manifest", manifestPath, "--check", "--json"}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("json exitCode = %d, stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("json stderr = %q, want empty", stderr.String())
	}
	var payload clijson.Lock
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("Unmarshal returned error: %v\nstdout = %s", err, stdout.String())
	}
	if payload.Command != "outdated" || payload.Mode != "check" || payload.HasChanges == nil || *payload.HasChanges {
		t.Fatalf("payload command/mode/has_changes = %s/%s/%v", payload.Command, payload.Mode, payload.HasChanges)
	}
	if payload.EntryCounts.Subjects != 1 || payload.ChangeCounts.Unchanged != 1 {
		t.Fatalf("payload counts = entries %#v changes %#v, want one unchanged subject", payload.EntryCounts, payload.ChangeCounts)
	}
	assertNoClaudePluginUpdateClaims(t, stdout.String())
}

func TestLockPreviewWithChangedClaudeExtensionSourceReportsLockDeltaOnly(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath := filepath.Join(tempDir, "daem.toml")
	lockfilePath := filepath.Join(tempDir, "daem.lock.toml")
	testkit.WriteFile(t, tempDir, "daem.toml", claudeGlobalExtensionManifest())

	var lockStdout bytes.Buffer
	var lockStderr bytes.Buffer
	lockExitCode := testkit.RunVerboseCLI([]string{"lock", "--manifest", manifestPath}, &lockStdout, &lockStderr)
	if lockExitCode != 0 {
		t.Fatalf("lock exitCode = %d, stdout = %q, stderr = %q", lockExitCode, lockStdout.String(), lockStderr.String())
	}
	beforeLockfile, err := os.ReadFile(lockfilePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}

	changedManifest := strings.Replace(
		claudeGlobalExtensionManifest(),
		`source = { marketplace = "context7@market" }`,
		`source = { marketplace = "context8@market" }`,
		1,
	)
	if changedManifest == claudeGlobalExtensionManifest() {
		t.Fatalf("changed manifest fixture did not change the marketplace source")
	}
	testkit.WriteFile(t, tempDir, "daem.toml", changedManifest)
	canary := execcheck.New(t, "claude")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if code, _, stderr := testkit.RunCapturedCLI("outdated", "--manifest", manifestPath); code != 1 || !strings.Contains(stderr, "daem lock") {
		t.Fatalf("outdated accepted a manifest edit: %d %s", code, stderr)
	}
	exitCode := testkit.RunVerboseCLI([]string{"lock", "--dry-run", "--manifest", manifestPath}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	for _, want := range []string{
		"would write lockfile: " + lockfilePath,
		"lock entry changes: added=0 changed=1 removed=0 unchanged=0",
		"next: run " + testkit.ExpectedShellCommand(t, "daem", "lock", "--manifest", manifestPath),
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	assertNoClaudePluginUpdateClaims(t, stdout.String())
	afterLockfile, err := os.ReadFile(lockfilePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !bytes.Equal(afterLockfile, beforeLockfile) {
		t.Fatalf("lock preview changed lockfile bytes")
	}
	if _, err := os.Stat(filepath.Join(tempDir, ".daem")); !os.IsNotExist(err) {
		t.Fatalf("lock preview created .daem or stat failed unexpectedly: %v", err)
	}
	execcheck.AssertClean(t, canary, "lock preview changed Claude extension source")

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLI([]string{"lock", "--manifest", manifestPath, "--dry-run", "--json"}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("json exitCode = %d, want 0; stderr = %q", exitCode, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("json stderr = %q, want empty", stderr.String())
	}
	var payload clijson.Lock
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("Unmarshal returned error: %v\nstdout = %s", err, stdout.String())
	}
	if payload.Command != "lock" || payload.Mode != "dry-run" || payload.HasChanges == nil || !*payload.HasChanges {
		t.Fatalf("payload command/mode/has_changes = %s/%s/%v", payload.Command, payload.Mode, payload.HasChanges)
	}
	if payload.EntryCounts.Subjects != 1 || payload.ChangeCounts.Changed != 1 || len(payload.SubjectChanges) != 1 {
		t.Fatalf("payload counts = entries %#v changes %#v subject_changes=%d, want one changed subject", payload.EntryCounts, payload.ChangeCounts, len(payload.SubjectChanges))
	}
	change := payload.SubjectChanges[0]
	if change.Status != "changed" || change.Before == nil || change.After == nil ||
		change.Before.Realization == nil || change.After.Realization == nil {
		t.Fatalf("subject change = %#v, want changed delegated host relation", change)
	}
	if change.Before.Realization.CanonicalRequestHash == "" ||
		change.After.Realization.CanonicalRequestHash == "" ||
		change.Before.Realization.CanonicalRequestHash == change.After.Realization.CanonicalRequestHash {
		t.Fatalf(
			"canonical request hashes = %q -> %q, want a source-sensitive identity change",
			change.Before.Realization.CanonicalRequestHash,
			change.After.Realization.CanonicalRequestHash,
		)
	}
	assertNoClaudePluginUpdateClaims(t, stdout.String())
	execcheck.AssertClean(t, canary, "lock preview check changed Claude extension source")
}

func TestLockPreviewAndWriteShareDefaultLockChanges(t *testing.T) {
	root := t.TempDir()
	manifest, lockfile, _ := testkit.WriteLockDeltaFixture(t, root)
	before, err := os.ReadFile(lockfile)
	if err != nil {
		t.Fatal(err)
	}
	lockCode, lockPreview, lockErr := testkit.RunCapturedCLI("lock", "--manifest", manifest, "--dry-run")
	if lockCode != 0 || lockErr != "" {
		t.Fatalf("lock preview: %d %s", lockCode, lockErr)
	}

	list := func(output string) string {
		t.Helper()
		_, changes, found := strings.Cut(output, "Lockfile changes:\n")
		if !found {
			t.Fatalf("missing default lock comparison:\n%s", output)
		}
		changes, _, _ = strings.Cut(changes, "\nnext: run ")
		changes, _, _ = strings.Cut(changes, "\nPreview changes with: ")
		return strings.TrimSpace(changes)
	}
	if !strings.Contains(lockPreview, "next: run "+testkit.ExpectedShellCommand(t, "daem", "lock", "--manifest", manifest)) {
		t.Fatalf("lockPreview lost the selected manifest hint:\n%s", lockPreview)
	}
	after, err := os.ReadFile(lockfile)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("inspection changed the lockfile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".daem")); !os.IsNotExist(err) {
		t.Fatalf("inspection created managed state or stat failed unexpectedly: %v", err)
	}

	writeCode, written, writeErr := testkit.RunCapturedCLI("lock", "--manifest", manifest)
	if writeCode != 0 || writeErr != "" || list(written) != list(lockPreview) {
		t.Fatalf("written comparison differs: code=%d stdout=%s stderr=%s", writeCode, written, writeErr)
	}
}
