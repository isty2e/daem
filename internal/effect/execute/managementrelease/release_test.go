package managementrelease

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	outputstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/lock"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

func TestManagementReleaseResumesOnlyUnsettledOriginalRegistryFacts(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, err)
	stateDir := filepath.Join(root, ".daem")
	paths := Paths{
		State: filepath.Join(stateDir, "state.json"), RecoveryDir: filepath.Join(stateDir, "recovery"),
		Manifest: filepath.Join(root, "daem.toml"), DefaultLock: filepath.Join(root, "daem.lock"),
		OutputRegistry: filepath.Join(root, "outputs.json"), CarrierRegistry: filepath.Join(root, "carriers.json"),
	}
	requireNoError(t, os.MkdirAll(paths.RecoveryDir, 0o700))
	host := filepath.Join(root, "settings.json")
	beforeManifest, afterManifest := []byte("# managed\n"), []byte("# handed off\n")
	hostContent := []byte("{\"keep\":true,\"release\":false}\n")
	requireNoError(t, os.WriteFile(paths.Manifest, beforeManifest, 0o600))
	requireNoError(t, os.WriteFile(host, hostContent, 0o600))
	owner, err := stateauthority.New(testNamespace(t, paths.State), paths.Manifest)
	requireNoError(t, err)
	foreign, err := stateauthority.New(testNamespace(t, filepath.Join(root, "second-state.json")), filepath.Join(root, "second.toml"))
	requireNoError(t, err)

	selected := testOutputClaim(t, host, owner, "release")
	surviving := testOutputClaim(t, host, owner, "keep")
	destination, err := output.Parse(".pi/settings.json")
	requireNoError(t, err)
	scope, err := ownership.NewDocumentScope([]pathauthority.Exact{testNamespace(t, host)}, nil)
	requireNoError(t, err)
	binding, err := ownership.NewDocumentBinding(owner, destination, testNamespace(t, host))
	requireNoError(t, err)
	bindingValue, err := ownership.PresentDocumentBinding(binding)
	requireNoError(t, err)
	beforeClaims := []ownership.Claim{selected, surviving}
	document, err := ownership.NewOwnDocumentRelease(ownership.OwnDocumentReleaseInput{
		Owner: owner, Scope: scope, BindingDestination: destination, BindingBefore: bindingValue, RetainBinding: true,
		BeforeClaims: beforeClaims, RemovalAddresses: []ownership.ManagedAddress{selected.Address()},
	})
	requireNoError(t, err)
	outputs, err := ownership.NewOwnOutputRelease(owner, nil, []ownership.OwnDocumentRelease{document})
	requireNoError(t, err)
	beforeOutputs, err := ownership.NewRegistry(beforeClaims, binding)
	requireNoError(t, err)
	outputBytes, err := outputstore.Marshal(beforeOutputs)
	requireNoError(t, err)
	requireNoError(t, os.WriteFile(paths.OutputRegistry, outputBytes, 0o600))

	carrierClaim := testCarrierClaim(t, owner)
	foreignClaim := testCarrierClaim(t, foreign)
	carriers, err := carrier.NewOwnRelease(owner, []carrier.ManagedCarrierClaim{carrierClaim})
	requireNoError(t, err)
	writeCarrierClaims(t, paths.CarrierRegistry, carrierClaim)
	record, err := journalrecord.NewManagementRelease(journalrecord.ManagementReleaseInput{
		OperationID: "common-release", Owner: owner,
		Controls: []journalrecord.ReleaseControl{
			{Role: journalrecord.ReleaseManifest, Namespace: testNamespace(t, paths.Manifest), BeforeSHA256: journalrecord.Fingerprint(beforeManifest), BeforeMode: 0o600, AfterSHA256: journalrecord.Fingerprint(afterManifest)},
			{Role: journalrecord.ReleaseState, Namespace: owner.StatefileAuthority()},
		},
		Outputs:  &journalrecord.ReleaseOutputs{Registry: testNamespace(t, paths.OutputRegistry), Selected: outputs},
		Carriers: &journalrecord.ReleaseCarriers{Registry: testNamespace(t, paths.CarrierRegistry), Selected: carriers},
	})
	requireNoError(t, err)
	work := physicalwork.NewCaptureBudget(nil)
	filesystem := storagecommit.Adapter{}
	capture, err := rootedpath.CaptureRootNoFollow(root)
	requireNoError(t, err)
	t.Cleanup(func() { _ = capture.Close() })
	operationDir := filepath.Join(paths.RecoveryDir, record.OperationID())
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(capture, root, operationDir, physicalwork.MaximumPhysicalPathDepth, work)
	requireNoError(t, err)
	t.Cleanup(func() { _ = entry.Close() })
	source, err := captureManagementRelease(ctx, paths.RecoveryDir, record, nil, entry, filesystem, work)
	requireNoError(t, err)
	if err := journalinventory.RequireClear(ctx, paths.RecoveryDir, journalinventory.Options{Filesystem: filesystem}); err == nil {
		t.Fatal("the older journal selection admitted work while a new purpose was active")
	}

	options := Options{Filesystem: filesystem, Work: work}
	readyPath := filepath.Join(operationDir, journalrecord.ReleasePhaseDirectory, journalrecord.ReleaseReadyName)
	wrongWitness := []byte(journalrecord.Fingerprint([]byte("other operation")) + "\n")
	requireNoError(t, os.WriteFile(readyPath, wrongWitness, journalrecord.Mode))
	if err := recoverObservedRelease(ctx, source, paths, options); err == nil {
		t.Fatal("a different witness fingerprint selected a phase")
	}
	requireNoError(t, os.WriteFile(readyPath, record.Witness(), journalrecord.Mode))

	ready, err := openOperation(ctx, source, paths, options)
	requireNoError(t, err)
	phase, err := ready.settle(ctx, recoveryoperation.ManagementReleaseInspection{Phase: fileset.CommitPointBefore})
	err = errors.Join(err, ready.close())
	if err != nil || phase != fileset.CommitPointBefore {
		t.Fatalf("ready release did not preserve management: (%v, %v)", phase, err)
	}
	requireFileBytes(t, paths.OutputRegistry, outputBytes)
	originalCarrier, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)

	guardCalls := 0
	options.RequireControlsWritable = func(_ context.Context, controls []pathauthority.Exact) error {
		guardCalls++
		for _, control := range controls {
			if err := beforeOutputs.RequireWritable(control); err != nil {
				return err
			}
		}
		return nil
	}
	write, err := fileset.NewFileWrite(paths.Manifest, afterManifest)
	requireNoError(t, err)
	retain, err := fileset.NewFileRetain(paths.State)
	requireNoError(t, err)
	forward, err := openOperation(ctx, source, paths, options)
	requireNoError(t, err)
	commitErr := forward.commitLocal(ctx, []fileset.FileTarget{write, retain})
	requireNoError(t, errors.Join(commitErr, forward.close()))
	if guardCalls != 1 {
		t.Fatalf("local commit did not qualify the control protection; calls = %d", guardCalls)
	}
	requireFileBytes(t, paths.Manifest, afterManifest)
	requireFileBytes(t, paths.OutputRegistry, outputBytes)
	requireFileBytes(t, paths.CarrierRegistry, originalCarrier)

	other := paths
	other.CarrierRegistry = filepath.Join(root, "different-carriers.json")
	writeCarrierClaims(t, other.CarrierRegistry)
	otherOptions := options
	otherOptions.Work = physicalwork.NewCaptureBudget(nil)
	if err := recoverObservedRelease(ctx, source, other, otherOptions); err == nil {
		t.Fatal("a different carrier registry was used to declare settlement")
	}
	requireFileBytes(t, paths.OutputRegistry, outputBytes)

	// Stop after the first store's real guarded publication.
	operation, err := openOperation(ctx, source, paths, options)
	requireNoError(t, err)
	stores, err := operation.bindRegistries()
	requireNoError(t, err)
	_, releaseErr := stores.outputStore.ConvergeOwnOutputReleaseAfterCommit(ctx, stores.outputs.Registry, stores.outputs.Selected)
	requireNoError(t, errors.Join(releaseErr, stores.close(), operation.close()))
	midpoint, err := os.ReadFile(paths.OutputRegistry)
	requireNoError(t, err)
	wantOutputs, err := ownership.NewRegistry([]ownership.Claim{surviving}, binding)
	requireNoError(t, err)
	midpointOutputs, _, err := outputstore.DecodePersisted(midpoint)
	if err != nil || !midpointOutputs.Equal(wantOutputs) {
		t.Fatalf("the first settlement changed surviving document management: %v", err)
	}
	requireFileBytes(t, paths.CarrierRegistry, originalCarrier)

	writeCarrierClaims(t, paths.CarrierRegistry, carrierClaim, foreignClaim)
	newManifest, newLock := []byte("# managed again\n"), []byte("later lock\n")
	requireNoError(t, os.WriteFile(paths.Manifest, newManifest, 0o600))
	requireNoError(t, os.WriteFile(paths.DefaultLock, newLock, 0o600))
	resumed := paths
	resumed.Manifest, resumed.DefaultLock = "", ""
	options.RequireControlsWritable = nil
	assertChangedStateRefused := func() {
		t.Helper()
		original, err := os.ReadFile(paths.CarrierRegistry)
		requireNoError(t, err)
		unexpected := []byte("{}\n")
		requireNoError(t, os.WriteFile(paths.State, unexpected, 0o600))
		attempt := Options{Filesystem: filesystem, Work: physicalwork.NewCaptureBudget(nil)}
		if err := recoverObservedRelease(ctx, source, resumed, attempt); err == nil {
			t.Fatal("a changed recorded State did not stop recovery")
		}
		requireFileBytes(t, paths.CarrierRegistry, original)
		requireFileBytes(t, paths.State, unexpected)
		_, err = os.Stat(operationDir)
		requireNoError(t, err)
		requireNoError(t, os.Remove(paths.State))
	}
	assertChangedStateRefused()
	options.Work = physicalwork.NewCaptureBudget(nil)
	interrupted := errors.New("interruption before journal retirement rename")
	options.Filesystem = interruptedRetirement{directory: operationDir, cause: interrupted}
	if err := recoverObservedRelease(ctx, source, resumed, options); !errors.Is(err, interrupted) {
		t.Fatalf("did not reach retirement after resuming the original stores: %v", err)
	}
	inventory, err := journalinventory.LoadRoot(ctx, resumed.RecoveryDir, journalinventory.ManagementReleaseOptions(filesystem, options.Work))
	requireNoError(t, err)
	if inventory.Decision().State() != retirement.StatePrepared {
		t.Fatalf("interrupted retirement did not preserve the prepared journal: %s", inventory.Decision().State())
	}
	actual, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)
	survivors, _, err := carrierclaim.DecodePersisted(actual)
	if err != nil || len(survivors.Claims()) != 1 || !survivors.Claims()[0].ExactEqual(foreignClaim) {
		t.Fatalf("retry touched unrelated claims or missed selected claim: %v", err)
	}

	assertChangedStateRefused()

	// A prepared retirement can finish cleanup but cannot repeat a release.
	writeCarrierClaims(t, paths.CarrierRegistry, carrierClaim, foreignClaim)
	contradiction, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)
	options = Options{Filesystem: filesystem, Work: physicalwork.NewCaptureBudget(nil)}
	if err := recoverObservedRelease(ctx, source, resumed, options); err == nil {
		t.Fatal("prepared retirement settled registry effects again")
	}
	requireFileBytes(t, paths.CarrierRegistry, contradiction)
	requireNoError(t, os.WriteFile(paths.CarrierRegistry, actual, 0o600))
	options.Work = physicalwork.NewCaptureBudget(nil)
	requireNoError(t, recoverObservedRelease(ctx, source, resumed, options))
	requireNoError(t, journalinventory.RequireClear(ctx, resumed.RecoveryDir, journalinventory.ManagementReleaseOptions(filesystem, options.Work)))
	requireFileBytes(t, paths.CarrierRegistry, actual)
	requireFileBytes(t, paths.OutputRegistry, midpoint)
	requireFileBytes(t, paths.Manifest, newManifest)
	requireFileBytes(t, paths.DefaultLock, newLock)
	requireFileBytes(t, host, hostContent)
	if _, err := os.Lstat(paths.State); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("metadata-only release changed the absent State: %v", err)
	}
}

func TestManagementReleaseQualifiesBeforePublishing(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, err)
	paths := Paths{
		State: filepath.Join(root, ".daem", "state.json"), RecoveryDir: filepath.Join(root, ".daem", "recovery"),
		Manifest: filepath.Join(root, "daem.toml"), CarrierRegistry: filepath.Join(root, "carrier.json"),
	}
	requireNoError(t, os.MkdirAll(paths.RecoveryDir, 0o700))
	before, after := []byte("# managed\n"), []byte("# retained\n")
	requireNoError(t, os.WriteFile(paths.Manifest, before, 0o600))
	owner, err := stateauthority.New(testNamespace(t, paths.State), paths.Manifest)
	requireNoError(t, err)
	claim := testCarrierClaim(t, owner)
	writeCarrierClaims(t, paths.CarrierRegistry, claim)
	oldCarrierBytes, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)
	selected, err := carrier.NewOwnRelease(owner, []carrier.ManagedCarrierClaim{claim})
	requireNoError(t, err)
	record, err := journalrecord.NewManagementRelease(journalrecord.ManagementReleaseInput{
		OperationID: "preflight-release", Owner: owner,
		Controls: []journalrecord.ReleaseControl{
			{Role: journalrecord.ReleaseManifest, Namespace: testNamespace(t, paths.Manifest), BeforeSHA256: journalrecord.Fingerprint(before), BeforeMode: 0o600, AfterSHA256: journalrecord.Fingerprint(after)},
		},
		Carriers: &journalrecord.ReleaseCarriers{Registry: testNamespace(t, paths.CarrierRegistry), Selected: selected},
	})
	requireNoError(t, err)

	capture, err := rootedpath.CaptureRootNoFollow(root)
	requireNoError(t, err)
	defer capture.Close()
	directory := filepath.Join(paths.RecoveryDir, record.OperationID())
	filesystem := storagecommit.Adapter{}
	execute := func(content []byte, blocked bool) error {
		t.Helper()
		work := physicalwork.NewCaptureBudget(nil)
		entry, err := rootedpath.BindSelectedEntryAuthorityBounded(capture, root, directory, physicalwork.MaximumPhysicalPathDepth, work)
		requireNoError(t, err)
		defer entry.Close()
		file, err := fileset.NewFileWrite(paths.Manifest, content)
		requireNoError(t, err)
		guard := func(context.Context, []pathauthority.Exact) error {
			if blocked {
				return errors.New("selected control has pending protection")
			}
			return nil
		}
		request := FreshRelease{Record: record, Paths: paths, JournalEntry: entry, Controls: []fileset.FileTarget{file}}
		return ExecuteFresh(ctx, request, Options{Filesystem: filesystem, Work: work, RequireControlsWritable: guard})
	}
	requireRefusedWithoutJournal := func(err error, manifest []byte) {
		t.Helper()
		if err == nil {
			t.Fatal("fresh management release was not refused")
		}
		if _, err := os.Stat(directory); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("failed qualification published an active journal: %v", err)
		}
		requireFileBytes(t, paths.Manifest, manifest)
	}

	requireRefusedWithoutJournal(execute(after, true), before)
	requireRefusedWithoutJournal(execute([]byte("# different proposed contents\n"), false), before)
	stale := []byte("# local edit\n")
	requireNoError(t, os.WriteFile(paths.Manifest, stale, 0o600))
	requireRefusedWithoutJournal(execute(after, false), stale)
	requireNoError(t, os.WriteFile(paths.Manifest, before, 0o600))
	requireFileBytes(t, paths.CarrierRegistry, oldCarrierBytes)

	requireNoError(t, os.Remove(paths.CarrierRegistry))
	requireRefusedWithoutJournal(execute(after, false), before)
	if _, err := os.Stat(paths.CarrierRegistry); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed qualification recreated an absent registry: %v", err)
	}
	requireNoError(t, os.WriteFile(paths.CarrierRegistry, oldCarrierBytes, 0o600))
	requireNoError(t, execute(after, false))
	requireFileBytes(t, paths.Manifest, after)
	data, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)
	facts, _, err := carrierclaim.DecodePersisted(data)
	if err != nil || len(facts.Claims()) != 0 {
		t.Fatalf("qualified fresh release failed to settle the selected claim: %v", err)
	}
	requireNoError(t, journalinventory.RequireClear(ctx, paths.RecoveryDir, journalinventory.ManagementReleaseOptions(filesystem, physicalwork.NewCaptureBudget(nil))))
}

func TestManagementReleaseResidueIsCleanupOnly(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, err)
	paths := Paths{State: filepath.Join(root, "state.json"), RecoveryDir: filepath.Join(root, "recovery"), CarrierRegistry: filepath.Join(root, "carriers.json")}
	requireNoError(t, os.Mkdir(paths.RecoveryDir, 0o700))
	owner, err := stateauthority.New(testNamespace(t, paths.State), filepath.Join(root, "daem.toml"))
	requireNoError(t, err)
	claim := testCarrierClaim(t, owner)
	writeCarrierClaims(t, paths.CarrierRegistry, claim)
	selected, err := carrier.NewOwnRelease(owner, []carrier.ManagedCarrierClaim{claim})
	requireNoError(t, err)
	release, err := journalrecord.NewManagementRelease(journalrecord.ManagementReleaseInput{
		OperationID: "carrier-release", Owner: owner,
		Carriers: &journalrecord.ReleaseCarriers{Registry: testNamespace(t, paths.CarrierRegistry), Selected: selected},
	})
	requireNoError(t, err)

	work := physicalwork.NewCaptureBudget(nil)
	capture, err := rootedpath.CaptureRootNoFollow(root)
	requireNoError(t, err)
	defer capture.Close()
	directory := filepath.Join(paths.RecoveryDir, release.OperationID())
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(capture, root, directory, physicalwork.MaximumPhysicalPathDepth, work)
	requireNoError(t, err)
	defer entry.Close()
	filesystem := storagecommit.Adapter{}

	interrupted := errors.New("interruption after active journal became residue")
	fault := interruptedRetirement{directory: directory, cause: interrupted, afterRename: true}
	request := FreshRelease{Record: release, Paths: paths, JournalEntry: entry}
	if err := ExecuteFresh(ctx, request, Options{Filesystem: fault, Work: work}); !errors.Is(err, interrupted) {
		t.Fatalf("fresh carrier-only release did not reach retirement: %v", err)
	}
	data, err := os.ReadFile(paths.CarrierRegistry)
	requireNoError(t, err)
	facts, _, err := carrierclaim.DecodePersisted(data)
	if err != nil || len(facts.Claims()) != 0 {
		t.Fatalf("journal retired before the selected carrier claim was released: %v", err)
	}
	work = physicalwork.NewCaptureBudget(nil)
	options := journalinventory.ManagementReleaseOptions(filesystem, work)
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, options)
	requireNoError(t, err)
	cleanup, ok := inventory.Decision().CleanupPlan()
	if !ok || inventory.Active() != nil {
		t.Fatalf("retired release still grants an active plan: %s", inventory.Decision().State())
	}

	// Cleanup does not even need the original registry to be available.
	requireNoError(t, os.Remove(paths.CarrierRegistry))
	requireNoError(t, work.AdmitRecoveryRemovalDemands(recovery.RemovalDemandSet{}))
	prepared, err := recoveryoperation.PrepareJournalCleanup(ctx, cleanup, paths.RecoveryDir, physicalwork.MaximumPhysicalPathDepth, work, filesystem)
	requireNoError(t, err)
	err = prepared.ExecuteCleanupWithGate(ctx, cleanup, nil)
	requireNoError(t, errors.Join(err, prepared.Close()))
	requireNoError(t, journalinventory.RequireClear(ctx, paths.RecoveryDir, options))
	if _, err := os.Lstat(paths.CarrierRegistry); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cleanup recreated the original registry: %v", err)
	}
}

type interruptedRetirement struct {
	storagecommit.Adapter
	directory   string
	cause       error
	afterRename bool
}

func (filesystem interruptedRetirement) RenameRootedEntry(ctx context.Context, capability rootedpath.CommitCapability, name string, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	path, err := capability.Destination().LexicalPath()
	if err != nil {
		return mutationfs.CommitOutcome{}, errors.Join(err, capability.Close())
	}
	if path == filesystem.directory && !filesystem.afterRename {
		return mutationfs.CommitOutcome{}, errors.Join(filesystem.cause, capability.Close())
	}
	outcome, err := filesystem.Adapter.RenameRootedEntry(ctx, capability, name, expected)
	if err == nil && path == filesystem.directory {
		return outcome, filesystem.cause
	}
	return outcome, err
}

func testNamespace(t *testing.T, path string) pathauthority.Exact {
	t.Helper()
	observed, err := mutation.ObservePersistedDirectoryEntryAuthority(path)
	requireNoError(t, err)
	return observed.Exact()
}

func testOutputClaim(t *testing.T, path string, owner stateauthority.Authority, key string) ownership.Claim {
	t.Helper()
	pointer, err := output.NewKeyPath(key)
	requireNoError(t, err)
	footprint, err := output.NewKeyFootprint(pointer)
	requireNoError(t, err)
	address, err := ownership.NewManagedAddress(testNamespace(t, path), footprint)
	requireNoError(t, err)
	claim, err := ownership.NewActiveClaim(address, owner)
	requireNoError(t, err)
	return claim
}

func testCarrierClaim(t *testing.T, owner stateauthority.Authority) carrier.ManagedCarrierClaim {
	t.Helper()
	source, err := extension.NewSourceRef(extension.SourceKindMarketplace, "sample@official")
	requireNoError(t, err)
	desired, err := extension.New(extension.Spec{Name: "sample", Carrier: extension.CarrierClaudeCodePlugin, Target: target.TargetClaudeCode, Scope: target.ScopeGlobal, Source: source})
	requireNoError(t, err)
	subject, err := extensiontopology.Relation(desired)
	requireNoError(t, err)
	key, err := hostrelation.NewSubjectKey("sample@official")
	requireNoError(t, err)
	contract, err := lock.NewDelegatedRelationCarrierContract(desired.ID(), desired.CarrierKey(), subject, key)
	requireNoError(t, err)
	identity, present, err := carrier.ManagedCarrierIdentityFromLockedRecord(contract)
	requireNoError(t, err)
	if !present {
		t.Fatal("fixture carrier lacks a global managed identity")
	}
	request, err := lock.DelegatedOperationRequest(contract, lock.OperationInstall)
	requireNoError(t, err)
	claim, err := carrier.NewManagedCarrierClaim(owner, identity, request, carrier.ClaimProvenanceInstalledObserved)
	requireNoError(t, err)
	return claim
}

func writeCarrierClaims(t *testing.T, path string, claims ...carrier.ManagedCarrierClaim) {
	t.Helper()
	facts, err := carrier.NewGlobalCarrierClaims(claims)
	requireNoError(t, err)
	content, err := carrierclaim.Marshal(facts)
	requireNoError(t, err)
	requireNoError(t, os.WriteFile(path, content, 0o600))
}

func requireFileBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	requireNoError(t, err)
	if !bytes.Equal(got, want) {
		t.Fatalf("unexpected file contents at %s", path)
	}
}

func recoverObservedRelease(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options) error {
	approved, err := InspectPublished(ctx, source, paths, options.inspection())
	if err != nil {
		return err
	}
	return completeRelease(ctx, source, approved, paths, options, nil)
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
