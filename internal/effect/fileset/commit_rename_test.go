package fileset

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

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
					phase, err := rename.Recover(ctx, input.StateDir, expected)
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

			phase, err := rename.Recover(ctx, input.StateDir, expected)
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
	before := strings.Repeat("recorded declaration\n", 512)
	writeFixture(t, expected[0].Path, before, expected[0].BeforeMode)
	expected[0].BeforeHash = hashBytes([]byte(before))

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
	work := commitPointTestBudget(t)
	if err := work.AdmitPhysicalWork(0, 0, work.RemainingBytes()-(maximumMarkerBytes+4096)); err != nil {
		t.Fatal(err)
	}
	rename, err := BindCommitRename(root, "ready", "committed", []byte(releaseWitness), work)
	if err != nil {
		t.Fatal(err)
	}
	files, err := canonicalTargets(append(input.Targets, rename.target))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareMarker(ctx, input.StateDir, files); err != nil {
		t.Fatal(err)
	}
	if phase, err := rename.Recover(ctx, input.StateDir, expected); err == nil || phase != "" {
		t.Fatalf("recovery bypassed confirmation of the restored image: phase=%q err=%v", phase, err)
	}
	if _, err := os.Stat(markerPath(input.StateDir)); err != nil {
		t.Fatal("recovery lost the marker while confirmation was blocked", err)
	}
	assertContent(t, ready, releaseWitness)
	assertContent(t, expected[0].Path, before)

	retry, err := BindCommitRename(root, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	if phase, err := retry.Recover(ctx, input.StateDir, expected); err != nil || phase != CommitPointBefore {
		t.Fatalf("retry could not finish confirmation: phase=%q err=%v", phase, err)
	}
	assertMissing(t, transactionDir(input.StateDir))
}
