package fileset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

func TestCommitRenameRefusesEvidenceOverlapThroughDirectoryAlias(t *testing.T) {
	input, _ := retainedCommitFixture(t)
	stateDir := input.StateDir
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Dir(stateDir), alias); err != nil {
		t.Fatal(err)
	}

	phaseDir := filepath.Join(stateDir, "release-journal", "local")
	ready := filepath.Join(phaseDir, "ready")
	writeFixture(t, ready, releaseWitness, 0o600)
	journal, err := rootedpath.CaptureRootNoFollow(phaseDir)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	rename, err := BindCommitRename(journal, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}

	path := transactionDir(stateDir)
	control, err := NewFileRetain(path)
	if err != nil {
		t.Fatal(err)
	}
	proposed := []FileTarget{control}
	expected := []RecoveryTarget{{Path: path}}
	for _, selected := range []string{stateDir, filepath.Join(alias, filepath.Base(stateDir))} {
		err := rename.Commit(t.Context(), FileSetInput{StateDir: selected, Targets: proposed}, expected)
		if !errors.Is(err, ErrRecoveryIntentMismatch) {
			t.Fatalf("control overlapping its own evidence was not refused for %q: %v", selected, err)
		}
	}
	assertContent(t, ready, releaseWitness)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created evidence for an overlapping control: %v", err)
	}
}

func TestCommitRenameKeepsItsJournalParentThroughSettlement(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		interrupted bool
		phase       CommitPointPhase
	}{
		{name: "commit", phase: CommitPointAfter},
		{name: "finish last write", interrupted: true, phase: CommitPointAfter},
		{name: "undo last write", interrupted: true, phase: CommitPointBefore},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := t.Context()
			input, expected := retainedCommitFixture(t)
			input.Targets, expected = input.Targets[1:], expected[:2]
			journal := filepath.Join(input.StateDir, "release-journal")
			phaseDir := filepath.Join(journal, "local")
			ready, committed := filepath.Join(phaseDir, "ready"), filepath.Join(phaseDir, "committed")
			writeFixture(t, ready, releaseWitness, 0o600)
			parentBefore, err := storagecommit.CaptureEntryIdentity(ctx, journal)
			if err != nil {
				t.Fatal(err)
			}
			root, err := rootedpath.CaptureRootNoFollow(phaseDir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			rename, err := BindCommitRename(root, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
			if err != nil {
				t.Fatal(err)
			}

			if scenario.interrupted {
				files, err := canonicalTargets(append(input.Targets, rename.target))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := prepareMarker(ctx, input.StateDir, files); err != nil {
					t.Fatal(err)
				}
				if scenario.phase == CommitPointAfter {
					writeFixture(t, expected[0].Path, "declaration-after", 0o640)
				}
				if err := rename.move(ctx, CommitPointAfter); err != nil {
					t.Fatal(err)
				}
				if scenario.phase == CommitPointBefore {
					writeFixture(t, ready, releaseWitness, 0o600)
					phase, err := rename.Recover(ctx, input.StateDir, expected, RecoveryRollback)
					if phase != "" || !errors.Is(err, ErrRecoveryIntentMismatch) {
						t.Fatalf("contradictory names authorized recovery: %q, %v", phase, err)
					}
					assertContent(t, committed, releaseWitness)
					if _, err := os.Lstat(markerPath(input.StateDir)); err != nil {
						t.Fatal("refusal removed the file-set marker", err)
					}
					if err := os.Remove(ready); err != nil {
						t.Fatal(err)
					}
				}
			} else if err := rename.Commit(ctx, input, expected); err != nil {
				t.Fatal(err)
			}

			var phase CommitPointPhase
			if scenario.interrupted {
				disposition := RecoveryFinalize
				if scenario.phase == CommitPointBefore {
					disposition = RecoveryRollback
				}
				phase, err = rename.Recover(ctx, input.StateDir, expected, disposition)
			} else {
				phase, err = rename.ObserveSettled(ctx, input.StateDir)
			}
			if err != nil || phase != scenario.phase {
				t.Fatalf("recovered phase = %q, %v; want %q", phase, err, scenario.phase)
			}
			assertMissing(t, transactionDir(input.StateDir))
			assertContent(t, expected[1].Path, "unchanged-state")
			if phase == CommitPointBefore {
				assertContent(t, ready, releaseWitness)
				assertMissing(t, committed)
				assertContent(t, expected[0].Path, "declaration-before")
			} else {
				assertContent(t, committed, releaseWitness)
				assertMissing(t, ready)
				assertContent(t, expected[0].Path, "declaration-after")
			}
			parentAfter, err := storagecommit.CaptureEntryIdentity(ctx, journal)
			if err != nil || !parentAfter.Equal(parentBefore) {
				t.Fatal("settling changed the active journal directory identity", err)
			}
		})
	}
}

func TestCommitRenameRetainsMarkerUntilRestoredControlIsDurable(t *testing.T) {
	ctx := t.Context()
	input, expected := retainedCommitFixture(t)
	input.Targets, expected = input.Targets[1:], expected[:2]
	declaration, err := filepath.EvalSymlinks(expected[0].Path)
	if err != nil {
		t.Fatal(err)
	}

	phaseDir := filepath.Join(input.StateDir, "release-journal", "local")
	ready := filepath.Join(phaseDir, "ready")
	writeFixture(t, ready, releaseWitness, 0o600)
	root, err := rootedpath.CaptureRootNoFollow(phaseDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	// An earlier rollback restored the visible bytes and witness. The live
	// marker still needs confirmation of the declaration in another directory.
	rename, err := BindCommitRename(root, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	files, err := canonicalTargets(append(input.Targets, rename.target))
	if err != nil {
		t.Fatal(err)
	}
	marker, err := prepareMarker(ctx, input.StateDir, files)
	if err != nil {
		t.Fatal(err)
	}

	syncFailed := errors.New("injected control sync failure")
	ops := operations{
		commitRename: &rename,
		confirmControlFile: func(ctx context.Context, capability rootedpath.CommitCapability, identity storagecommit.EntryIdentity) error {
			path, err := capability.Destination().LexicalPath()
			if err != nil {
				return err
			}
			if path == declaration {
				return syncFailed
			}
			return storagecommit.ConfirmRootedFilePersistence(ctx, capability, identity)
		},
	}
	if err := recoverLoadedFileSet(ctx, input.StateDir, marker, ops); !errors.Is(err, syncFailed) {
		t.Fatalf("recovery did not return the selected control sync failure: %v", err)
	}
	if _, err := os.Stat(markerPath(input.StateDir)); err != nil {
		t.Fatal("recovery lost the marker while confirmation was blocked", err)
	}
	assertContent(t, ready, releaseWitness)
	assertContent(t, declaration, "declaration-before")

	retry, err := BindCommitRename(root, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	if phase, err := retry.Recover(ctx, input.StateDir, expected, RecoveryRollback); err != nil || phase != CommitPointBefore {
		t.Fatalf("retry could not finish confirmation: phase=%q err=%v", phase, err)
	}
	assertMissing(t, transactionDir(input.StateDir))
}
