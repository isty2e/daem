package fileset

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func TestCommitRenameResumesOnlyQualifiedCleanup(t *testing.T) {
	ctx := t.Context()
	input, expected := retainedCommitFixture(t)
	phaseDir := filepath.Join(input.StateDir, "release-journal", "local")
	ready := filepath.Join(phaseDir, "ready")
	writeFixture(t, ready, releaseWitness, 0o600)
	journal, err := rootedpath.CaptureRootNoFollow(phaseDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	rename, err := BindCommitRename(journal, "ready", "committed", []byte(releaseWitness), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	files, err := canonicalTargets(append(input.Targets[1:], rename.target))
	if err != nil {
		t.Fatal(err)
	}
	marker, err := prepareMarker(ctx, input.StateDir, files)
	if err != nil {
		t.Fatal(err)
	}
	if err := (operations{commitRename: &rename}).confirmTerminalImages(ctx, marker, CommitPointBefore); err != nil {
		t.Fatal(err)
	}

	// Model a crash after one exact unlink in terminal cleanup.
	root, err := rename.openCleanupRoot(ctx, input.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.root.Close() })
	entries, seal, err := rename.qualifyCleanupSeal(ctx, root, marker, CommitPointBefore)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.publishSeal(ctx, seal); err != nil {
		t.Fatal(err)
	}
	if err := root.remove(ctx, entries.files[0]); err != nil {
		t.Fatal(err)
	}
	sealPath := commitCleanupPath(input.StateDir)
	sealContent, err := os.ReadFile(sealPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, sealPath, "not a cleanup seal", 0o600)
	if err := observeClearFence(ctx, input.StateDir); !errors.Is(err, ErrFileSetEvidenceInvalid) {
		t.Fatalf("invalid seal reported as valid published evidence: %v", err)
	}
	writeFixture(t, sealPath, string(sealContent), 0o600)
	other, err := BindCommitRename(journal, "ready", "committed", []byte("different release witness"), commitPointTestBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.InspectCleanup(ctx, input.StateDir); !errors.Is(err, ErrRecoveryIntentMismatch) {
		t.Fatalf("another release qualified this seal: %v", err)
	}
	approved, err := rename.InspectCleanup(ctx, input.StateDir)
	if err != nil || approved.Phase() != CommitPointBefore {
		t.Fatalf("partial cleanup could not be qualified: %q, %v", approved.Phase(), err)
	}

	remaining := filepath.Join(input.StateDir, entries.files[1].name)
	original, err := os.ReadFile(remaining)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, remaining, "unrelated contents", 0o600)
	writeFixture(t, expected[0].Path, "later declaration", 0o640)
	if _, err := rename.RecoverCleanup(ctx, input.StateDir, approved); !errors.Is(err, ErrRecoveryIntentMismatch) {
		t.Fatalf("changed backup did not block cleanup: %v", err)
	}
	assertContent(t, remaining, "unrelated contents")
	if _, err := os.Lstat(markerPath(input.StateDir)); err != nil {
		t.Fatal("refused cleanup lost its marker", err)
	}

	writeFixture(t, remaining, string(original), 0o600)
	phase, err := rename.RecoverCleanup(ctx, input.StateDir, approved)
	if err != nil || phase != CommitPointBefore {
		t.Fatalf("retry did not complete owned cleanup: %q, %v", phase, err)
	}
	assertMissing(t, transactionDir(input.StateDir))
	assertMissing(t, commitCleanupPath(input.StateDir))
	assertContent(t, ready, releaseWitness)
	assertContent(t, expected[0].Path, "later declaration")

	// The directory can disappear one unlink before the seal does.
	writeFixture(t, sealPath, string(sealContent), 0o600)
	_, pairErr := ObserveCommittedPair(ctx, input.StateDir, expected[0].Path, expected[1].Path)
	_, recoveryErr := ObservePairRecovery(ctx, input.StateDir, expected[0].Path, expected[1].Path)
	_, previewErr := InspectFileSetRecovery4(ctx, input.StateDir, nil)
	_, referenceErr := ReadFileSetReferenceEvidence4(ctx, input.StateDir, expected[0].Path)
	for reader, err := range map[string]error{
		"committed pair": pairErr, "pair recovery": recoveryErr, "preview": previewErr, "reference": referenceErr,
	} {
		if !errors.Is(err, ErrInterruptedFileSetTransaction) {
			t.Errorf("%s ignored a published cleanup seal: %v", reader, err)
		}
	}
}
