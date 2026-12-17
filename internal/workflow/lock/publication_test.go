package lock

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/effect/mutation"
	locksnapshot "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
)

func TestLockPublicationDoesNotReplaceAnEntryThatAppearedAfterObservation(t *testing.T) {
	for _, test := range []struct {
		name   string
		status PreviousLockStatus
	}{
		{"absent", PreviousMissing},
		{"damaged", PreviousDamaged},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			selected := filepath.Join(root, "daem.lock.toml")
			if test.status == PreviousDamaged {
				writeWorkflowTestFile(t, root, "daem.lock.toml", fmt.Sprintf("version = %d\n[[\n", locksnapshot.CurrentVersion))
			}
			revisions, err := mutation.CaptureBoundedFileRevisionSet(t.Context(), declarationartifact.MaximumBytes, selected)
			if err != nil {
				t.Fatal(err)
			}
			publication, previous, err := observeLockPublication(t.Context(), revisions, selected, true)
			if err != nil || previous.status != test.status {
				t.Fatalf("observed %q: %v", previous.status, err)
			}

			future := fmt.Sprintf("version = %d\n", locksnapshot.CurrentVersion+1)
			writeWorkflowTestFile(t, root, "arriving.toml", future)
			if err := os.Rename(filepath.Join(root, "arriving.toml"), selected); err != nil {
				t.Fatal(err)
			}
			// Exercise the last storage guard directly, without an earlier revision check.
			if err := publication.commit(t.Context(), []byte("replacement")); err == nil {
				t.Fatal("publication overwrote a competing entry")
			}
			if content, err := os.ReadFile(selected); err != nil || string(content) != future {
				t.Fatalf("competing entry changed: %q, %v", content, err)
			}
		})
	}
}

func TestUpdateRequiresAPlanAndRechecksItBeforePublication(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	path := filepath.Join(root, "daem.lock.toml")
	writeWorkflowTestFile(t, root, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	for _, before := range []string{"", "version = 5\n", "version = 6\nmalformed = [\n", "version = 9\n[[\n"} {
		if before != "" {
			writeWorkflowTestFile(t, root, "daem.lock.toml", before)
		}
		for _, dry := range []bool{true, false} {
			if _, err := RunUpdate(t.Context(), LockInput{ManifestPath: manifest, DryRun: dry}, nil); err == nil {
				t.Fatalf("accepted %q for update (dry run %t)", before, dry)
			}
		}
		if data, err := os.ReadFile(path); string(data) != before || (before == "" && !os.IsNotExist(err)) {
			t.Fatalf("replaced missing or unreadable lock: %q, %v", data, err)
		}
	}

	const legacy = "version = 6\n\n[locked]\n"
	writeWorkflowTestFile(t, root, "daem.lock.toml", legacy)
	input := LockInput{ManifestPath: manifest, DryRun: true}
	preview, err := RunUpdate(t.Context(), input, nil)
	if err != nil || preview.PreviousStatus() != PreviousComparable || requireComparison(t, preview).HasChanges() {
		t.Fatalf("legacy preview: %v", err)
	}
	input.DryRun = false
	const changed = "version = 8\n\n[locked]\n"
	input.PrepareResult = func(result Result) error {
		if result.Lockfile.Version != locksnapshot.CurrentVersion {
			t.Fatal("prepared an old format")
		}
		return os.WriteFile(path, []byte(changed), 0o600)
	}
	if _, err := RunUpdate(t.Context(), input, nil); err == nil {
		t.Fatal("overwrote changed baseline")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != changed {
		t.Fatalf("lost competing write: %q, %v", data, err)
	}
	input.PrepareResult = nil
	if result, err := RunUpdate(t.Context(), input, nil); err != nil || requireComparison(t, result).HasChanges() {
		t.Fatalf("migration: %v", err)
	}
	if file, err := lockfile.Load(t.Context(), path); err != nil || file.Version != locksnapshot.CurrentVersion {
		t.Fatalf("published version %d: %v", file.Version, err)
	}
}
