//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/recoverygate"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
	"github.com/isty2e/daem/test/ownershiptest"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/metadatatx"
)

func TestRunRecoverManagementReleaseResumesAndRetiresWithoutReplaying(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, false)
	// The first registry has already settled. The current declaration is
	// deliberately not parseable; recovery must continue from the journal.
	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, "selected.toml", "newer editor contents = [\n")
	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, filepath.Base(fixture.paths.LockfilePath), "newer lock\n")
	preview := fixture.run(t, "--dry-run", nil, 0)
	assertManagementReleasePreview(t, preview)
	fixture.assertCarriers(t, true)
	fixture.assertLaterEdits(t)

	preparedFault := &stopManagementReleaseRetirement{directory: fixture.operationDir, Store: storagecommit.Adapter{}}
	result := fixture.run(t, "--yes", preparedFault, 1)
	if preparedFault.calls != 1 || result.Phase != "active_authority_retained" ||
		result.AuthorityKind != "active_journal" || !result.HasErrors ||
		len(result.Actions) != 1 || result.Actions[0].Kind != "settle_management_release" {
		t.Fatalf("prepared retirement result = %+v (fault calls: %d)", result, preparedFault.calls)
	}
	fixture.assertCarriers(t, false)
	fixture.assertLaterEdits(t)
	assertManagementReleasePreview(t, fixture.run(t, "--dry-run", nil, 0))

	residueFault := &failActiveRetirementRecordAdvanceStore{Store: storagecommit.Adapter{}}
	result = fixture.run(t, "--yes", residueFault, 1)
	if residueFault.attempts != 1 || result.Phase != "cleanup_authority_retained" ||
		result.AuthorityKind != "journal_cleanup" || result.OperationDir != "" ||
		len(result.Actions) != 1 || result.Actions[0].Kind != "finalize_journal_cleanup" {
		t.Fatalf("residue result = %+v (fault calls: %d)", result, residueFault.attempts)
	}
	fixture.assertCarriers(t, false)
	fixture.assertLaterEdits(t)

	// Cleanup must not need the original stores once the journal is retired.
	for _, path := range []string{fixture.paths.OwnershipRegistryPath, fixture.paths.CarrierClaimRegistryPath} {
		requireManagementReleaseFixture(t, os.Remove(path))
	}
	preview = fixture.run(t, "--dry-run", nil, 0)
	if preview.AuthorityKind != "journal_cleanup" || preview.Classification != "retained_cleanup_residue" {
		t.Fatalf("residue preview = %+v", preview)
	}
	result = fixture.run(t, "--yes", nil, 0)
	assertManagementReleaseCompleted(t, result)
	for _, path := range []string{fixture.paths.OwnershipRegistryPath, fixture.paths.CarrierClaimRegistryPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleanup accessed the missing registry as a write target: %v", err)
		}
	}
	if _, err := os.Lstat(fixture.operationDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired journal still exists: %v", err)
	}
}

func TestRunRecoverManagementReleaseRestoresOnlyItsMatchedLocalFiles(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, true)
	marker, err := fileset.FileSetAuthorityPath(fixture.paths.StateDir)
	requireManagementReleaseFixture(t, err)
	manifestAfter := readCLIRecoveryFile(t, fixture.paths.ManifestPath)
	registryBefore := readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath)
	carriersBefore := readCLIRecoveryFile(t, fixture.paths.CarrierClaimRegistryPath)

	preview := fixture.run(t, "--dry-run", nil, 0)
	assertManagementReleasePreview(t, preview)
	if preview.ContinuingFileSetFence != "" ||
		!bytes.Equal(manifestAfter, readCLIRecoveryFile(t, fixture.paths.ManifestPath)) {
		t.Fatalf("preview changed the local file or treated its own marker as unrelated: %+v", preview)
	}

	controls := preview.Actions[0].Controls
	referent := filepath.Join(fixture.paths.ManifestRoot, "selected.toml")
	manifest := clijson.RecoveryControl{Role: "manifest", Action: "restore", Path: fixture.paths.ManifestPath, Referent: referent}
	state := clijson.RecoveryControl{Role: "state", Action: "confirm", Path: fixture.paths.StatefilePath}
	if len(controls) != 2 || !slices.Contains(controls, manifest) || !slices.Contains(controls, state) {
		t.Fatalf("rollback must distinguish a symlinked manifest from retained State: %+v", controls)
	}
	stdout, stderr, exit := runCLIEdge(t, []string{"recover", "--dry-run", "--manifest", fixture.paths.ManifestPath}, RunOptions{})
	if exit != 0 || !strings.Contains(stdout, manifest.Path) || !strings.Contains(stdout, referent) || !strings.Contains(stdout, state.Path) {
		t.Fatalf("incomplete human rollback preview: exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}

	// A protection on the manifest referent must block a rollback, even
	// though it is not one of the output claims being released.
	ownershiptest.WritePendingDocumentProtection(t, fixture.paths.ManifestPath, filepath.Join(fixture.paths.ManifestRoot, "selected.toml"))
	_, err = recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: fixture.paths.ManifestPath})
	var protected *ownership.ProtectionPendingError
	if !errors.As(err, &protected) || !bytes.Equal(manifestAfter, readCLIRecoveryFile(t, fixture.paths.ManifestPath)) {
		t.Fatalf("protected rollback was not refused without writes: %v", err)
	}
	writeCLIUnmanageFile(t, fixture.paths.OwnershipRegistryPath, registryBefore)

	prepared, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: fixture.paths.ManifestPath})
	requireManagementReleaseFixture(t, err)
	defer prepared.Close()
	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, "selected.toml", "unrecognized third image\n")
	if _, err := recoverworkflow.Execute(t.Context(), prepared, recoverworkflow.ExecuteOptions{}); err == nil {
		t.Fatal("execution used a stale prepared recovery")
	}
	if got := string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)); got != "unrecognized third image\n" {
		t.Fatalf("stale recovery changed the new edit: %q", got)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("stale recovery lost the pending marker", err)
	}

	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, "selected.toml", string(manifestAfter))
	result := fixture.run(t, "--yes", nil, 0)
	assertManagementReleaseCompleted(t, result)
	if got := string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)); got != "original declaration\n" {
		t.Fatalf("rollback did not restore the qualified referent: %q", got)
	}
	if _, err := os.Readlink(fixture.paths.ManifestPath); err != nil {
		t.Fatal("rollback replaced the manifest symlink", err)
	}
	if !bytes.Equal(registryBefore, readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath)) ||
		!bytes.Equal(carriersBefore, readCLIRecoveryFile(t, fixture.paths.CarrierClaimRegistryPath)) {
		t.Fatal("before-phase recovery changed management")
	}
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("matched local evidence was not retired: %v", err)
	}
}

func TestRunRecoverManagementReleaseReportsActiveJournalBesideResidue(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, false)
	residue := filepath.Join(fixture.paths.StateDir, ".daem-tmp-"+strings.Repeat("a", 32))
	requireManagementReleaseFixture(t, os.Mkdir(residue, 0o700))

	plan, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: fixture.paths.ManifestPath})
	if err == nil {
		plan.Close()
		t.Fatal("unowned staging residue did not block release recovery")
	}
	state := recoverygate.StateOf(err)
	if !state.JournalKnown() || state.Journal() != journal.InterruptionActiveApply ||
		!state.FileSetKnown() || state.FileSet() != fileset.FileSetFenceAbandonedResidue {
		t.Errorf("lost the active journal or its blocker: %+v: %v", state, err)
	}
	if strings.Count(err.Error(), fileset.ErrAbandonedFileSetResidue.Error()) != 1 ||
		!strings.Contains(err.Error(), "active management release") || strings.Contains(err.Error(), "can process the journal") {
		t.Errorf("misleading release diagnosis: %v", err)
	}
}

func TestRunRecoverManagementReleaseRejectsForeignEvidenceBeforeRollback(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, true)
	directory, err := fileset.FileSetAuthorityPath(fixture.paths.StateDir)
	requireManagementReleaseFixture(t, err)
	foreign := filepath.Join(directory, ".DS_Store")
	input := recoverworkflow.PlanInput{ManifestPath: fixture.paths.ManifestPath}
	prepared, err := recoverworkflow.Plan(t.Context(), input)
	requireManagementReleaseFixture(t, err)
	defer prepared.Close()
	if _, ok := journal.ActiveRecoveryJournalAuthority(prepared.Disclosure()); !ok {
		t.Fatal("active release did not retain its physical journal authority")
	}

	// The extra entry arrives after the leased replan, before restoration.
	hook := &observeManagementReleaseRetirement{
		Store: storagecommit.Adapter{}, directory: fixture.operationDir,
		observe: func() error { return os.WriteFile(foreign, []byte("metadata"), 0o600) },
	}
	_, err = recoverworkflow.Execute(t.Context(), prepared, recoverworkflow.ExecuteOptions{Filesystem: hook})
	if hook.observe != nil || !errors.Is(err, fileset.ErrRecoveryIntentMismatch) {
		t.Fatalf("expected refusal at the last evidence check: %v", err)
	}
	if plan, err := recoverworkflow.Plan(t.Context(), input); err == nil {
		plan.Close()
		t.Error("preview offered rollback with foreign evidence")
	}
	ready := filepath.Join(fixture.operationDir, journalrecord.ReleasePhaseDirectory, journalrecord.ReleaseReadyName)
	if string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)) != "local after image\n" ||
		!bytes.Equal(fixture.outputsAfter, readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath)) ||
		len(readCLIRecoveryFile(t, ready)) == 0 || string(readCLIRecoveryFile(t, foreign)) != "metadata" {
		t.Fatal("refused rollback changed controls, claims or evidence")
	}
	fixture.assertCarriers(t, true)

	requireManagementReleaseFixture(t, os.Remove(foreign))
	assertManagementReleaseCompleted(t, fixture.run(t, "--yes", nil, 0))
	if got := string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)); got != "original declaration\n" {
		t.Fatalf("retry did not restore the manifest: %q", got)
	}
}

func TestRunRecoverManagementReleaseDoesNotChangeApprovedDirection(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, true)
	referent := filepath.Join(fixture.paths.ManifestRoot, "selected.toml")
	local := filepath.Join(fixture.operationDir, journalrecord.ReleasePhaseDirectory)
	committed := filepath.Join(local, journalrecord.ReleaseCommittedName)
	requireManagementReleaseFixture(t, os.Rename(filepath.Join(local, journalrecord.ReleaseReadyName), committed))
	// Rollback was interrupted between restoring the manifest and moving the witness.
	requireManagementReleaseFixture(t, os.WriteFile(referent, []byte("original declaration\n"), 0o600))
	marker, err := fileset.FileSetAuthorityPath(fixture.paths.StateDir)
	requireManagementReleaseFixture(t, err)
	before := readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath)

	prepared, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: fixture.paths.ManifestPath})
	requireManagementReleaseFixture(t, err)
	defer prepared.Close()

	hook := &observeManagementReleaseRetirement{
		Store: storagecommit.Adapter{}, directory: fixture.operationDir,
		observe: func() error {
			// An editor restores the after-image just after the leased replan.
			return os.WriteFile(referent, []byte("local after image\n"), 0o600)
		},
	}
	if result, err := recoverworkflow.Execute(t.Context(), prepared, recoverworkflow.ExecuteOptions{Filesystem: hook}); err == nil {
		t.Fatalf("approved rollback unexpectedly returned %q after the direction changed", result.Phase())
	}
	if hook.observe != nil {
		t.Fatal("manifest edit did not reach the intended boundary")
	}
	fixture.assertCarriers(t, true)
	if !bytes.Equal(before, readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath)) ||
		string(readCLIRecoveryFile(t, referent)) != "local after image\n" {
		t.Fatal("refused recovery changed registry facts or the later edit")
	}
	for _, path := range []string{marker, committed} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal("refused recovery lost its evidence", err)
		}
	}

	// A separate invocation can authorize the currently eligible finalization.
	assertManagementReleaseCompleted(t, fixture.run(t, "--yes", nil, 0))
	fixture.assertCarriers(t, false)
}

func TestRunRecoverManagementReleaseFailureDisclosesOnlyOwnedRetry(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, true)
	hook := &observeManagementReleaseRetirement{
		Store: storagecommit.Adapter{}, directory: fixture.operationDir,
		observe: func() error { return errors.New("injected retirement tree read failure") },
	}
	result := fixture.run(t, "--yes", hook, 1)
	if hook.observe != nil || result.Phase != "active_authority_retained" ||
		len(result.Actions) != 1 || result.Actions[0].Kind != "settle_management_release" ||
		result.ContinuingFileSetFence != "" {
		t.Fatalf("failed release did not disclose only its own retry: %+v", result)
	}
	fixture.assertCarriers(t, true)
}

func TestRunRecoverManagementReleaseResumesAfterItsMarkerWasRemoved(t *testing.T) {
	fixture := writeManagementReleaseCLIFixture(t, true)
	directory, err := fileset.FileSetAuthorityPath(fixture.paths.StateDir)
	requireManagementReleaseFixture(t, err)
	local := filepath.Join(fixture.operationDir, journalrecord.ReleasePhaseDirectory)
	ready, committed := filepath.Join(local, journalrecord.ReleaseReadyName), filepath.Join(local, journalrecord.ReleaseCommittedName)
	requireManagementReleaseFixture(t, os.Rename(ready, committed))

	finalize := fixture.run(t, "--dry-run", nil, 0)
	assertManagementReleasePreview(t, finalize)
	if controls := finalize.Actions[0].Controls; len(controls) != 2 || controls[0].Action != "confirm" || controls[1].Action != "confirm" {
		t.Fatalf("finalization should only confirm local files: %+v", controls)
	}

	// Reopen an After seal after the exact evidence files have been removed
	// but before removal of their empty directory and seal.
	marker, backup := filepath.Join(directory, "transaction.json"), filepath.Join(directory, "target-001.before")
	seal := filepath.Join(fixture.paths.StateDir, "metadata-transaction-cleanup.json")
	content := fmt.Appendf(nil, `{"version":1,"witness":%q,"phase":"after","marker":%q,"backups":["",%q,""]}`,
		journalrecord.Fingerprint(readCLIRecoveryFile(t, committed)),
		journalrecord.Fingerprint(readCLIRecoveryFile(t, marker)),
		journalrecord.Fingerprint(readCLIRecoveryFile(t, backup)))
	requireManagementReleaseFixture(t, os.WriteFile(seal, content, 0o600))
	requireManagementReleaseFixture(t, os.Remove(backup))
	requireManagementReleaseFixture(t, os.Remove(marker))

	manifestEdit, lockEdit := "later declaration = [\n", "later lock\n"
	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, "selected.toml", manifestEdit)
	writeApplyConfirmationFile(t, fixture.paths.ManifestRoot, filepath.Base(fixture.paths.LockfilePath), lockEdit)
	if err := fileset.RecoverFileSet(t.Context(), fixture.paths.StateDir, nil); !errors.Is(err, fileset.ErrInterruptedFileSetTransaction) {
		t.Fatalf("ordinary recovery did not fence on the release's seal: %v", err)
	}
	preview := fixture.run(t, "--dry-run", nil, 0)
	assertManagementReleasePreview(t, preview)
	if len(preview.Actions[0].Controls) != 0 {
		t.Fatal("sealed cleanup offered to recover later edits")
	}
	if preview.ContinuingFileSetFence != "" || !bytes.Equal(readCLIRecoveryFile(t, seal), content) {
		t.Fatalf("preview changed the seal or treated it as a separate fence: %+v", preview)
	}
	fixture.assertCarriers(t, true)

	assertManagementReleaseCompleted(t, fixture.run(t, "--yes", nil, 0))
	fixture.assertCarriers(t, false)
	registry, _, err := ownershipstore.DecodePersisted(readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath))
	requireManagementReleaseFixture(t, err)
	if len(registry.Claims()) != 0 ||
		string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)) != manifestEdit ||
		string(readCLIRecoveryFile(t, fixture.paths.LockfilePath)) != lockEdit ||
		string(readCLIRecoveryFile(t, filepath.Join(fixture.paths.ManifestRoot, "installed.txt"))) != "installed content\n" {
		t.Fatal("cleanup did not converge selected management while keeping later edits and installed content")
	}
	for _, path := range []string{seal, directory, fixture.operationDir} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("settled release still retains evidence at %s: %v", path, err)
		}
	}
}

type observeManagementReleaseRetirement struct {
	mutationfs.Store
	directory string
	observe   func() error
}

func (adapter *observeManagementReleaseRetirement) SnapshotRootedDirectory(ctx context.Context, capability rootedpath.CommitCapability, limits mutationfs.TreeTraversalLimits, sink mutationfs.RootedTreeSnapshotSink) (mutationfs.EntryIdentity, error) {
	locator, err := capability.Destination().LexicalPath()
	if err != nil {
		return nil, err
	}
	if locator == adapter.directory && adapter.observe != nil {
		observe := adapter.observe
		adapter.observe = nil
		if err := observe(); err != nil {
			return nil, err
		}
	}
	return adapter.Store.SnapshotRootedDirectory(ctx, capability, limits, sink)
}

type managementReleaseCLIFixture struct {
	paths        daempaths.Paths
	operationDir string
	own          carrier.ManagedCarrierClaim
	foreign      carrier.ManagedCarrierClaim
	outputsAfter []byte
}

func managementReleaseCLIInputs(t *testing.T, outputsPending bool) (managementReleaseCLIFixture, journalrecord.ManagementReleaseInput) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireManagementReleaseFixture(t, err)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	requireManagementReleaseFixture(t, err)
	phaseDir := filepath.Join(paths.RecoveryDir, "common-release", journalrecord.ReleasePhaseDirectory)
	requireManagementReleaseFixture(t, os.MkdirAll(phaseDir, 0o700))
	referent := filepath.Join(root, "selected.toml")
	requireManagementReleaseFixture(t, os.Symlink(referent, paths.ManifestPath))
	writeApplyConfirmationFile(t, root, "selected.toml", "local after image\n")
	writeApplyConfirmationFile(t, root, "installed.txt", "installed content\n")

	exact := func(path string) pathauthority.Exact {
		t.Helper()
		observation, err := mutation.ObservePersistedDirectoryEntryAuthority(path)
		requireManagementReleaseFixture(t, err)
		return observation.Exact()
	}
	owner, err := stateauthority.New(exact(paths.StatefilePath), paths.ManifestPath)
	requireManagementReleaseFixture(t, err)
	foreignOwner, err := stateauthority.New(exact(filepath.Join(root, "other-state.json")), filepath.Join(root, "other.toml"))
	requireManagementReleaseFixture(t, err)
	record := carrierfixture.CodexRecord(t, "shared")
	identity, admitted, err := carrier.ManagedCarrierIdentityFromLockedRecord(record)
	if err != nil || !admitted {
		t.Fatalf("carrier fixture is not admitted: %v", err)
	}
	request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
	requireManagementReleaseFixture(t, err)
	own, err := carrier.NewManagedCarrierClaim(owner, identity, request, carrier.ClaimProvenanceInstalledObserved)
	requireManagementReleaseFixture(t, err)
	foreign, err := own.WithOwner(foreignOwner)
	requireManagementReleaseFixture(t, err)
	carriers, err := carrier.NewGlobalCarrierClaims([]carrier.ManagedCarrierClaim{own, foreign})
	requireManagementReleaseFixture(t, err)
	carrierBytes, err := carrierclaim.Marshal(carriers)
	requireManagementReleaseFixture(t, err)
	writeApplyConfirmationFile(t, filepath.Dir(paths.CarrierClaimRegistryPath), filepath.Base(paths.CarrierClaimRegistryPath), string(carrierBytes))

	address, err := ownership.NewManagedAddress(exact(filepath.Join(root, "installed.txt")), output.WholePathFootprint())
	requireManagementReleaseFixture(t, err)
	claim, err := ownership.NewActiveClaim(address, owner)
	requireManagementReleaseFixture(t, err)
	selected, err := ownership.NewOwnOutputRelease(owner, []ownership.Claim{claim}, nil)
	requireManagementReleaseFixture(t, err)
	var currentOutput []ownership.Claim
	if outputsPending {
		currentOutput = []ownership.Claim{claim}
	}
	registry, err := ownership.NewRegistry(currentOutput)
	requireManagementReleaseFixture(t, err)
	outputBytes, err := ownershipstore.Marshal(registry)
	requireManagementReleaseFixture(t, err)
	writeApplyConfirmationFile(t, filepath.Dir(paths.OwnershipRegistryPath), filepath.Base(paths.OwnershipRegistryPath), string(outputBytes))

	carrierRelease, err := carrier.NewOwnRelease(owner, []carrier.ManagedCarrierClaim{own})
	requireManagementReleaseFixture(t, err)
	fixture := managementReleaseCLIFixture{paths: paths, operationDir: filepath.Dir(phaseDir), own: own, foreign: foreign, outputsAfter: outputBytes}
	return fixture, journalrecord.ManagementReleaseInput{
		OperationID: "common-release", Owner: owner,
		Outputs:  &journalrecord.ReleaseOutputs{Registry: exact(paths.OwnershipRegistryPath), Selected: selected},
		Carriers: &journalrecord.ReleaseCarriers{Registry: exact(paths.CarrierClaimRegistryPath), Selected: carrierRelease},
	}
}

func writeManagementReleaseCLIFixture(t *testing.T, pending bool) managementReleaseCLIFixture {
	t.Helper()
	fixture, input := managementReleaseCLIInputs(t, pending)
	paths, operationDir := fixture.paths, fixture.operationDir
	phaseDir := filepath.Join(operationDir, journalrecord.ReleasePhaseDirectory)
	referent := filepath.Join(paths.ManifestRoot, "selected.toml")
	selected, err := mutation.ObservePersistedDirectoryEntryAuthority(referent)
	requireManagementReleaseFixture(t, err)
	before, after := []byte("original declaration\n"), []byte("local after image\n")
	input.Controls = []journalrecord.ReleaseControl{
		{Role: journalrecord.ReleaseManifest, Namespace: selected.Exact(), BeforeSHA256: journalrecord.Fingerprint(before), BeforeMode: 0o600, AfterSHA256: journalrecord.Fingerprint(after)},
		{Role: journalrecord.ReleaseState, Namespace: input.Owner.StatefileAuthority()},
	}
	release, err := journalrecord.NewManagementRelease(input)
	requireManagementReleaseFixture(t, err)
	writeApplyConfirmationFile(t, operationDir, journalrecord.FileName, string(release.Encode()))
	if pending {
		writeApplyConfirmationFile(t, phaseDir, journalrecord.ReleaseReadyName, string(release.Witness()))
		metadatatx.WritePrefix(t, paths.StateDir, []metadatatx.Write{
			{Path: paths.StatefilePath, Retain: true},
			{Path: referent, Before: &metadatatx.Image{Content: before, Mode: 0o600}, After: after},
			{Path: filepath.Join(phaseDir, journalrecord.ReleaseCommittedName), After: release.Witness(), CommitPoint: true},
		}, 2)
	} else {
		writeApplyConfirmationFile(t, phaseDir, journalrecord.ReleaseCommittedName, string(release.Witness()))
	}
	return fixture
}

func (fixture managementReleaseCLIFixture) run(t *testing.T, mode string, filesystem mutationfs.Store, wantExit int) clijson.Recover {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := RunWithOptions(
		[]string{"recover", mode, "--json", "--manifest", fixture.paths.ManifestPath},
		RunOptions{Stdout: &stdout, Stderr: &stderr, RecoverExecuteOptions: recoverworkflow.ExecuteOptions{Filesystem: filesystem}},
	)
	if exit != wantExit || stderr.Len() != 0 {
		t.Fatalf("%s: exit=%d want=%d stdout=%s stderr=%s", mode, exit, wantExit, &stdout, &stderr)
	}
	return clijson.DecodeRecover(t, stdout.Bytes())
}

func (fixture managementReleaseCLIFixture) assertCarriers(t *testing.T, before bool) {
	t.Helper()
	want := []carrier.ManagedCarrierClaim{fixture.foreign}
	if before {
		want = append(want, fixture.own)
	}
	expected, err := carrier.NewGlobalCarrierClaims(want)
	requireManagementReleaseFixture(t, err)
	actual, _, err := carrierclaim.DecodePersisted(readCLIRecoveryFile(t, fixture.paths.CarrierClaimRegistryPath))
	if err != nil || !actual.Equal(expected) {
		t.Fatalf("recovery selected the wrong carrier claims: %v", err)
	}
}

func (fixture managementReleaseCLIFixture) assertLaterEdits(t *testing.T) {
	t.Helper()
	if string(readCLIRecoveryFile(t, fixture.paths.ManifestPath)) != "newer editor contents = [\n" ||
		string(readCLIRecoveryFile(t, fixture.paths.LockfilePath)) != "newer lock\n" ||
		string(readCLIRecoveryFile(t, filepath.Join(fixture.paths.ManifestRoot, "installed.txt"))) != "installed content\n" ||
		!bytes.Equal(readCLIRecoveryFile(t, fixture.paths.OwnershipRegistryPath), fixture.outputsAfter) {
		t.Fatal("recovery changed a later edit, installed content, or the already-settled registry")
	}
}

func assertManagementReleasePreview(t *testing.T, report clijson.Recover) {
	t.Helper()
	if report.SchemaVersion != contractversion.RecoveryJSON || report.Phase != "planned" ||
		report.AuthorityKind != "active_journal" || report.Classification != "release_only" || report.HasErrors ||
		report.ActionCount != 1 || len(report.Actions) != 1 || report.Actions[0].Kind != "settle_management_release" {
		t.Fatalf("management release preview = %+v", report)
	}
}

func assertManagementReleaseCompleted(t *testing.T, report clijson.Recover) {
	t.Helper()
	if report.Phase != "completed" || report.OperationID != "common-release" || report.HasErrors ||
		report.AuthorityKind != "" || report.Classification != "" || len(report.Actions) != 0 {
		t.Fatalf("management release terminal result = %+v", report)
	}
}

func requireManagementReleaseFixture(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type stopManagementReleaseRetirement struct {
	mutationfs.Store
	directory string
	calls     int
}

func (filesystem *stopManagementReleaseRetirement) RenameRootedEntry(ctx context.Context, capability rootedpath.CommitCapability, name string, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	path, err := capability.Destination().LexicalPath()
	if err != nil {
		return mutationfs.CommitOutcome{}, errors.Join(err, capability.Close())
	}
	if path == filesystem.directory {
		filesystem.calls++
		outcome, err := mutationfs.NewCommitOutcome(mutationfs.CommitOutcomeUncommitted, nil)
		return outcome, errors.Join(err, errors.New("injected active retirement rename failure"), capability.Close())
	}
	return filesystem.Store.RenameRootedEntry(ctx, capability, name, expected)
}
