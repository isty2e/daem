//go:build darwin || linux

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/recoverygate"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
	"github.com/isty2e/daem/internal/workflow/workspacecleanup"
	"github.com/isty2e/daem/test/ownershiptest"
	"github.com/isty2e/daem/test/testkit/clijson"
)

const (
	originalReleaseState = "  {\"version\": 1}\n"
	proposedReleaseState = "{\"version\":2}\n"
)

func writeStateReleaseFixture(t *testing.T, phase string, before, after string) managementReleaseCLIFixture {
	t.Helper()
	fixture, input := managementReleaseCLIInputs(t, phase == journalrecord.ReleaseReadyName)
	root, err := rootedpath.CaptureRootNoFollow(fixture.paths.StateDir)
	requireManagementReleaseFixture(t, err)
	defer root.Close()
	authority, err := root.Authority()
	requireManagementReleaseFixture(t, err)
	parent, err := authority.Provenance()
	requireManagementReleaseFixture(t, err)
	input.Storage = journalrecord.StateStorage{Parent: parent, BeforeBytes: int64(len(before)), AfterBytes: int64(len(after))}
	if before != "" {
		input.Storage.BeforeSHA256 = journalrecord.Fingerprint([]byte(before))
		input.Storage.BeforeMode = 0o640
		writeApplyConfirmationFile(t, fixture.operationDir, journalrecord.StateBeforeName, before)
	}
	if after != "" {
		input.Storage.AfterSHA256 = journalrecord.Fingerprint([]byte(after))
		writeApplyConfirmationFile(t, fixture.operationDir, journalrecord.StateAfterName, after)
	}
	release, err := journalrecord.NewManagementRelease(input)
	requireManagementReleaseFixture(t, err)
	writeApplyConfirmationFile(t, fixture.operationDir, journalrecord.FileName, string(release.Encode()))
	writeApplyConfirmationFile(t, filepath.Join(fixture.operationDir, journalrecord.ReleasePhaseDirectory), phase, string(release.Witness()))
	return fixture
}

func (fixture managementReleaseCLIFixture) assertStatePreview(t *testing.T, action, outcome string) {
	t.Helper()
	preview := fixture.run(t, "--dry-run", nil, 0)
	assertManagementReleasePreview(t, preview)
	want := clijson.RecoveryControl{Role: "state", Action: action, Path: fixture.paths.StatefilePath}
	if !slices.Equal(preview.Actions[0].Controls, []clijson.RecoveryControl{want}) || !strings.Contains(preview.Actions[0].Detail, outcome) {
		t.Fatalf("incomplete recovery action: %+v", preview.Actions[0])
	}
	stdout, stderr, exit := runCLIEdge(t, []string{"recover", "--manifest", fixture.paths.ManifestPath, "--dry-run"}, RunOptions{})
	if exit != 0 || !strings.Contains(stdout, action+" state:") || !strings.Contains(stdout, outcome) || !strings.Contains(stdout, fixture.paths.StatefilePath) {
		t.Fatalf("human State preview: %d %q %q", exit, stdout, stderr)
	}
}

func TestRunRecoverManagementReleaseStateThroughRetirement(t *testing.T) {
	f := writeStateReleaseFixture(t, journalrecord.ReleaseCommittedName, originalReleaseState, proposedReleaseState)
	writeApplyConfirmationFile(t, f.paths.ManifestRoot, "selected.toml", "newer editor contents = [\n")
	writeApplyConfirmationFile(t, f.paths.ManifestRoot, filepath.Base(f.paths.LockfilePath), "newer lock\n")
	path := f.paths.StatefilePath
	if err := recoverygate.RequireClear(t.Context(), f.paths); !errors.Is(err, journal.ErrInterruptedApply) {
		t.Fatalf("ordinary readiness: %v", err)
	}
	if _, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: f.paths.ManifestPath, ReleaseOutputOwnership: true}); !errors.Is(err, journal.ErrInterruptedApply) {
		t.Fatalf("missing-State release: %v", err)
	}
	f.assertStatePreview(t, "recreate", "finish the recorded management release")
	f.assertCarriers(t, true)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote State: %v", err)
	}

	stop := &stopManagementReleaseRetirement{directory: f.operationDir, Store: storagecommit.Adapter{}}
	if result := f.run(t, "--yes", stop, 1); stop.calls != 1 || result.Phase != "active_authority_retained" {
		t.Fatalf("prepared retirement: %+v", result)
	}
	requireStateFile(t, path, proposedReleaseState, 0o600)
	f.assertCarriers(t, false)
	f.assertLaterEdits(t)

	requireManagementReleaseFixture(t, os.Remove(path))
	f.assertStatePreview(t, "recreate", "prepared journal retirement")
	residue := &failActiveRetirementRecordAdvanceStore{Store: storagecommit.Adapter{}}
	if result := f.run(t, "--yes", residue, 1); residue.attempts != 1 || result.AuthorityKind != "journal_cleanup" {
		t.Fatalf("retained cleanup: %+v", result)
	}
	requireStateFile(t, path, proposedReleaseState, 0o600)

	requireManagementReleaseFixture(t, os.Remove(path))
	barrier, err := recoverygate.NewEffectAuthority(t.Context(), f.paths)
	requireManagementReleaseFixture(t, err)
	pending, err := workspacecleanup.Observe(t.Context(), barrier, barrier.Validate(t.Context()))
	if err != nil || pending == nil {
		t.Fatalf("ordinary cleanup could not qualify the retired journal: %v", err)
	}
	requireManagementReleaseFixture(t, pending.Validate(t.Context()))

	f.assertLaterEdits(t)
	for _, registry := range []string{f.paths.OwnershipRegistryPath, f.paths.CarrierClaimRegistryPath} {
		requireManagementReleaseFixture(t, os.Remove(registry))
	}
	assertManagementReleaseCompleted(t, f.run(t, "--yes", nil, 0))
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup restored State after retirement: %v", err)
	}
}

func TestRunRecoverManagementReleaseUndoKeepsManagement(t *testing.T) {
	f := writeStateReleaseFixture(t, journalrecord.ReleaseReadyName, originalReleaseState, proposedReleaseState)
	path := f.paths.StatefilePath
	registry := readCLIRecoveryFile(t, f.paths.OwnershipRegistryPath)
	requireManagementReleaseFixture(t, os.WriteFile(path, []byte(proposedReleaseState), 0o600))
	requireManagementReleaseFixture(t, os.Chmod(path, 0o644))
	f.assertStatePreview(t, "undo", "keep the recorded management")
	requireStateFile(t, path, proposedReleaseState, 0o644)

	assertManagementReleaseCompleted(t, f.run(t, "--yes", nil, 0))
	requireStateFile(t, path, originalReleaseState, 0o644)
	f.assertCarriers(t, true)
	if !bytes.Equal(registry, readCLIRecoveryFile(t, f.paths.OwnershipRegistryPath)) {
		t.Fatal("undo released output ownership")
	}
}

func TestRunRecoverManagementReleaseRefusesChangedAction(t *testing.T) {
	f := writeStateReleaseFixture(t, journalrecord.ReleaseReadyName, originalReleaseState, proposedReleaseState)
	path := f.paths.StatefilePath
	input := recoverworkflow.PlanInput{ManifestPath: f.paths.ManifestPath}
	plan, err := recoverworkflow.Plan(t.Context(), input)
	requireManagementReleaseFixture(t, err)
	defer plan.Close()
	requireManagementReleaseFixture(t, os.WriteFile(path, []byte(proposedReleaseState), 0o600))
	if _, err := recoverworkflow.Execute(t.Context(), plan, recoverworkflow.ExecuteOptions{}); err == nil {
		t.Fatal("approved recreation became replacement")
	}
	requireStateFile(t, path, proposedReleaseState, 0o600)
	f.assertCarriers(t, true)

	ownershiptest.WritePendingDocumentProtection(t, f.paths.ManifestPath, path)
	_, err = recoverworkflow.Plan(t.Context(), input)
	var protected *ownership.ProtectionPendingError
	if !errors.As(err, &protected) {
		t.Fatalf("pending State protection did not block recovery: %v", err)
	}
}

func TestRunRecoverManagementReleaseStateSelection(t *testing.T) {
	for _, tc := range []struct{ name, phase, before, after, action, want string }{
		{"ready", journalrecord.ReleaseReadyName, originalReleaseState, proposedReleaseState, "recreate", originalReleaseState},
		{"retained", journalrecord.ReleaseCommittedName, originalReleaseState, "", "recreate", originalReleaseState},
		{"absent", journalrecord.ReleaseCommittedName, "", "", "confirm", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := writeStateReleaseFixture(t, tc.phase, tc.before, tc.after)
			preview := f.run(t, "--dry-run", nil, 0)
			assertManagementReleasePreview(t, preview)
			if len(preview.Actions[0].Controls) != 1 || preview.Actions[0].Controls[0].Action != tc.action {
				t.Fatalf("wrong State action: %+v", preview.Actions)
			}
			assertManagementReleaseCompleted(t, f.run(t, "--yes", nil, 0))
			if tc.want != "" {
				requireStateFile(t, f.paths.StatefilePath, tc.want, 0o600)
			} else if _, err := os.Lstat(f.paths.StatefilePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recorded absence: %v", err)
			}
			f.assertCarriers(t, tc.phase == journalrecord.ReleaseReadyName)
		})
	}
}

func TestRunRecoverManagementReleaseRefusesConflictingEvidence(t *testing.T) {
	for _, reason := range []string{"old State after commit", "symlink", "missing before image", "unavailable registry", "orphan stage", "cleanup seal", "different parent"} {
		t.Run(reason, func(t *testing.T) {
			f := writeStateReleaseFixture(t, journalrecord.ReleaseCommittedName, originalReleaseState, proposedReleaseState)
			path := f.paths.StatefilePath
			switch reason {
			case "old State after commit":
				requireManagementReleaseFixture(t, os.WriteFile(path, []byte(originalReleaseState), 0o600))
			case "symlink":
				requireManagementReleaseFixture(t, os.Symlink("lost", path))
			case "missing before image":
				requireManagementReleaseFixture(t, os.Remove(filepath.Join(f.operationDir, journalrecord.StateBeforeName)))
			case "unavailable registry":
				requireManagementReleaseFixture(t, os.Remove(f.paths.OwnershipRegistryPath))
			case "orphan stage":
				requireManagementReleaseFixture(t, os.Mkdir(filepath.Join(f.paths.StateDir, ".daem-tmp-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), 0o700))
			case "cleanup seal":
				writeApplyConfirmationFile(t, f.paths.StateDir, "metadata-transaction-cleanup.json", "{}")
			case "different parent":
				saved := f.paths.StateDir + "-previous"
				requireManagementReleaseFixture(t, os.Rename(f.paths.StateDir, saved))
				requireManagementReleaseFixture(t, os.Mkdir(f.paths.StateDir, 0o700))
				requireManagementReleaseFixture(t, os.Rename(filepath.Join(saved, filepath.Base(f.paths.RecoveryDir)), f.paths.RecoveryDir))
			}

			_, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: f.paths.ManifestPath})
			if err == nil {
				t.Fatal("qualified conflicting release evidence")
			}
			f.assertCarriers(t, true)
			if reason == "old State after commit" {
				requireStateFile(t, path, originalReleaseState, 0o600)
			} else if reason == "symlink" {
				if dest, err := os.Readlink(path); err != nil || dest != "lost" {
					t.Fatal("changed State link")
				}
			} else if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("created State: %v", err)
			}
		})
	}
}

func requireStateFile(t *testing.T, path, want string, mode os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	requireManagementReleaseFixture(t, err)
	if info.Mode() != mode || string(readCLIRecoveryFile(t, path)) != want {
		t.Fatalf("wrong State contents or permissions (mode %v)", info.Mode())
	}
}
