package lock

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRunOutdatedIgnoresWorkingChangesWithoutWritingLockfile(t *testing.T) {
	tempDir := t.TempDir()
	manifestPath := filepath.Join(tempDir, "daem.toml")
	writeWorkflowTestFile(t, tempDir, "instructions/project.md", "before\n")
	writeWorkflowTestFile(t, tempDir, "daem.toml", `version = 1
targets = ["codex"]

[instructions.project]
source = "instructions/project.md"
targets = ["codex"]
`)

	written, err := RunLock(context.Background(), LockInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatalf("RunLock returned error: %v", err)
	}
	beforeLockfile, err := os.ReadFile(written.LockfilePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	writeWorkflowTestFile(t, tempDir, "instructions/project.md", "after\n")

	for _, parallelism := range []int{0, 1} {
		result, err := RunOutdated(context.Background(), OutdatedInput{MaxParallelSourceOps: parallelism, ManifestPath: manifestPath})
		if err != nil {
			t.Fatalf("RunOutdated returned error: %v", err)
		}
		if result.LockfilePath != written.LockfilePath {
			t.Fatalf("LockfilePath = %q, want %q", result.LockfilePath, written.LockfilePath)
		}
		if result.PreviousStatus() != PreviousComparable {
			t.Fatalf("previous status = %q, want comparable", result.PreviousStatus())
		}
		if requireComparison(t, result).HasChanges() {
			t.Fatal("outdated followed working edits")
		}
	}
	syncPreview, err := RunLock(t.Context(), LockInput{ManifestPath: manifestPath, DryRun: true})
	if err != nil || !requireComparison(t, syncPreview).HasChanges() {
		t.Fatalf("lock preview omitted working edits: %v", err)
	}
	afterLockfile, err := os.ReadFile(written.LockfilePath)
	if err != nil {
		t.Fatalf("ReadFile after outdated returned error: %v", err)
	}
	if string(afterLockfile) != string(beforeLockfile) {
		t.Fatal("RunOutdated changed lockfile bytes")
	}

	if err := os.Remove(filepath.Join(tempDir, "instructions/project.md")); err != nil {
		t.Fatal(err)
	}
	updated, err := RunUpdate(t.Context(), LockInput{ManifestPath: manifestPath}, nil)
	if err != nil || requireComparison(t, updated).HasChanges() {
		t.Fatalf("update read an unavailable working file: %v", err)
	}
	if data, err := os.ReadFile(written.LockfilePath); err != nil || string(data) != string(beforeLockfile) {
		t.Fatal("update changed the locked working input", err)
	}
}

func TestRunLockDefaultParallelismWritesSameLockfileAsSequential(t *testing.T) {
	tempDir := t.TempDir()
	sequentialManifestPath := writeLockCommandParallelismFixture(t, tempDir, "sequential")
	defaultManifestPath := writeLockCommandParallelismFixture(t, tempDir, "default")

	sequential, err := RunLock(context.Background(), LockInput{
		ManifestPath:         sequentialManifestPath,
		MaxParallelSourceOps: 1,
	})
	if err != nil {
		t.Fatalf("RunLock sequential returned error: %v", err)
	}
	defaulted, err := RunLock(context.Background(), LockInput{ManifestPath: defaultManifestPath})
	if err != nil {
		t.Fatalf("RunLock default returned error: %v", err)
	}
	sequentialContent, err := os.ReadFile(sequential.LockfilePath)
	if err != nil {
		t.Fatalf("ReadFile sequential lockfile returned error: %v", err)
	}
	defaultContent, err := os.ReadFile(defaulted.LockfilePath)
	if err != nil {
		t.Fatalf("ReadFile default lockfile returned error: %v", err)
	}
	if string(defaultContent) != string(sequentialContent) {
		t.Fatalf("default lockfile bytes differ from sequential:\n%s\n---\n%s", defaultContent, sequentialContent)
	}
}

func TestCommandMaxParallelSourceOpsUsesDefaultOnlyForCommandInputs(t *testing.T) {
	if got := commandMaxParallelSourceOps(0); got != defaultCommandMaxParallelSourceOps {
		t.Fatalf("commandMaxParallelSourceOps(0) = %d, want default %d", got, defaultCommandMaxParallelSourceOps)
	}
	if got := commandMaxParallelSourceOps(-3); got != defaultCommandMaxParallelSourceOps {
		t.Fatalf("commandMaxParallelSourceOps(-3) = %d, want default %d", got, defaultCommandMaxParallelSourceOps)
	}
	if got := commandMaxParallelSourceOps(1); got != 1 {
		t.Fatalf("commandMaxParallelSourceOps(1) = %d, want 1", got)
	}
}
