//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/recoverygate"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestRunRecoverManagementReleaseReportsActiveJournalBesideResidue(t *testing.T) {
	fixture := writeStateReleaseFixture(t, journalrecord.ReleaseCommittedName, "", "")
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
