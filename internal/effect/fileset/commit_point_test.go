package fileset

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

const releaseWitness = "sha256:2c1c7f12e94dbf4fae8372344ab274879d5ceb59a6e670fd545e2997748882a4"

func TestRetainedCommitPointSurvivesAnUnchangedSnapshot(t *testing.T) {
	input, expected := retainedCommitFixture(t)
	declaration, err := NewFileRetain(expected[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	input.Targets = []FileTarget{input.Targets[0], input.Targets[1], declaration}
	expected[0].Write = false
	expected[0].AfterHash = ""

	point := expected[2]
	requireCommitPointPhase(t, input.StateDir, point, CommitPointBefore)
	if err := CommitFreshFileSetForIntent(t.Context(), input, expected); err != nil {
		t.Fatal(err)
	}

	assertMissing(t, transactionDir(input.StateDir))
	assertContent(t, expected[0].Path, "declaration-before")
	assertContent(t, expected[1].Path, "unchanged-state")
	assertContent(t, point.Path, releaseWitness)
	writeFixture(t, expected[0].Path, "later-declaration", 0o640)
	requireCommitPointPhase(t, input.StateDir, point, CommitPointAfter)
	assertContent(t, expected[0].Path, "later-declaration")
}

func TestRetainedCommitPointUsesLocalRecoveryBeforeClassifying(t *testing.T) {
	for _, transaction := range []struct {
		name        string
		declaration bool
		witness     bool
	}{
		{name: "no writes"},
		{name: "ordinary write only", declaration: true},
		{name: "interrupted rollback of the last write", witness: true},
		{name: "all writes", declaration: true, witness: true},
	} {
		t.Run(transaction.name, func(t *testing.T) {
			input, expected := retainedCommitFixture(t)
			declaration, state, point := expected[0], expected[1], expected[2]
			targets, err := canonicalTargets(input.Targets)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepareMarker(t.Context(), input.StateDir, targets); err != nil {
				t.Fatal(err)
			}
			if transaction.declaration {
				writeFixture(t, declaration.Path, "declaration-after", 0o640)
			}
			if transaction.witness {
				writeFixture(t, point.Path, releaseWitness, 0o600)
			}
			if phase, err := observeCommitPoint(t, input.StateDir, point, point.Path); err == nil || phase != "" {
				t.Fatalf("pending transaction produced a phase: %q, %v", phase, err)
			}

			allWrites := transaction.declaration && transaction.witness
			if allWrites {
				writeFixture(t, state.Path, "drifted-state", state.BeforeMode)
				if err := RecoverFileSetForIntent(t.Context(), input.StateDir, expected); err == nil {
					t.Fatal("recovery let the commit point override changed retained State")
				}
				if _, err := os.Stat(markerPath(input.StateDir)); err != nil {
					t.Fatal("refused recovery lost its marker", err)
				}
				assertContent(t, state.Path, "drifted-state")
				assertContent(t, declaration.Path, "declaration-after")
				assertContent(t, point.Path, releaseWitness)
				writeFixture(t, state.Path, "unchanged-state", state.BeforeMode)
			}

			if err := RecoverFileSetForIntent(t.Context(), input.StateDir, expected); err != nil {
				t.Fatal(err)
			}

			assertMissing(t, transactionDir(input.StateDir))
			assertContent(t, state.Path, "unchanged-state")
			if allWrites {
				requireCommitPointPhase(t, input.StateDir, point, CommitPointAfter)
				assertContent(t, declaration.Path, "declaration-after")
			} else {
				requireCommitPointPhase(t, input.StateDir, point, CommitPointBefore)
				assertMissing(t, point.Path)
				assertContent(t, declaration.Path, "declaration-before")
			}
		})
	}
}

func TestRetainedCommitPointRefusesDifferentImagesAndAuthority(t *testing.T) {
	input, expected := retainedCommitFixture(t)
	point := expected[2]
	writeFixture(t, point.Path, "different-journal", 0o600)
	if phase, err := observeCommitPoint(t, input.StateDir, point, point.Path); phase != "" || !errors.Is(err, ErrRecoveryIntentMismatch) {
		t.Fatalf("foreign witness returned phase %q, %v", phase, err)
	}
	writeFixture(t, point.Path, releaseWitness, 0o640)
	if phase, err := observeCommitPoint(t, input.StateDir, point, point.Path); phase != "" || !errors.Is(err, ErrRecoveryIntentMismatch) {
		t.Fatalf("witness with different permissions returned phase %q, %v", phase, err)
	}
	otherPath := filepath.Join(filepath.Dir(point.Path), "different-name")
	writeFixture(t, otherPath, releaseWitness, 0o600)
	if phase, err := observeCommitPoint(t, input.StateDir, point, otherPath); phase != "" || !errors.Is(err, ErrRecoveryIntentMismatch) {
		t.Fatalf("different entry with matching bytes returned phase %q, %v", phase, err)
	}
}

func TestRetainedCommitPointRequiresItsParentAndDoesNotFollowFinalLink(t *testing.T) {
	input, expected := retainedCommitFixture(t)
	point := expected[2]
	actual := filepath.Join(filepath.Dir(point.Path), "different-name")
	writeFixture(t, actual, releaseWitness, 0o600)
	if err := os.Symlink(actual, point.Path); err != nil {
		t.Skipf("cannot create a symlink on this host: %v", err)
	}
	if phase, err := observeCommitPoint(t, input.StateDir, point, point.Path); phase != "" || err == nil {
		t.Fatalf("linked witness returned phase %q, %v", phase, err)
	}
	if err := os.Remove(point.Path); err != nil {
		t.Fatal(err)
	}

	capability := captureCommitPoint(t, point.Path)
	if err := os.Remove(actual); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(point.Path)); err != nil {
		t.Fatal(err)
	}
	phase, err := ObserveSettledIntentCommitPoint(t.Context(), input.StateDir, point, capability, storagecommit.Adapter{}, commitPointTestBudget(t))
	if phase != "" || err == nil {
		t.Fatalf("missing parent returned phase %q, %v", phase, err)
	}
}

func retainedCommitFixture(t *testing.T) (FileSetInput, []RecoveryTarget) {
	t.Helper()
	root := t.TempDir()
	stateDir := mustCanonicalStateDir(t, filepath.Join(root, ".daem"))
	journalDir := filepath.Join(stateDir, "release-journal")
	if err := os.MkdirAll(journalDir, 0o700); err != nil {
		t.Fatal(err)
	}
	declaration := mustWriteTarget(t, filepath.Join(root, "manifest.toml"), "declaration-after")
	state, err := NewFileRetain(filepath.Join(stateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, declaration.Path(), "declaration-before", 0o640)
	writeFixture(t, state.Path(), "unchanged-state", 0o600)
	witness := mustCommitPointTarget(t, filepath.Join(journalDir, "local-commit"), releaseWitness)
	input := FileSetInput{StateDir: stateDir, Targets: []FileTarget{witness, state, declaration}}
	expected := []RecoveryTarget{
		{Path: declaration.Path(), BeforeExists: true, BeforeHash: hashBytes([]byte("declaration-before")), BeforeMode: 0o640, AfterHash: hashBytes([]byte("declaration-after")), Write: true},
		{Path: state.Path(), BeforeExists: true, BeforeHash: hashBytes([]byte("unchanged-state")), BeforeMode: 0o600},
		{Path: witness.Path(), AfterHash: hashBytes([]byte(releaseWitness)), Write: true, CommitPoint: true},
	}
	return input, expected
}

func captureCommitPoint(t *testing.T, selectedPath string) rootedpath.CommitCapability {
	t.Helper()
	root, destination, err := rootedpath.CaptureDestinationNoFollow(selectedPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	capability, err := root.Acquire(destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = capability.Close() })
	return capability
}

func commitPointTestBudget(t *testing.T) *physicalwork.Budget {
	t.Helper()
	budget, err := physicalwork.NewBudget(1)
	if err != nil {
		t.Fatal(err)
	}
	return budget
}

func observeCommitPoint(t *testing.T, stateDir string, point RecoveryTarget, selectedPath string) (CommitPointPhase, error) {
	t.Helper()
	return ObserveSettledIntentCommitPoint(t.Context(), stateDir, point, captureCommitPoint(t, selectedPath), storagecommit.Adapter{}, commitPointTestBudget(t))
}

func requireCommitPointPhase(t *testing.T, stateDir string, point RecoveryTarget, want CommitPointPhase) {
	t.Helper()
	if got, err := observeCommitPoint(t, stateDir, point, point.Path); got != want || err != nil {
		t.Fatalf("commit-point phase = %q (%v), want %q", got, err, want)
	}
}
