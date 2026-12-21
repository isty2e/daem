//go:build darwin || linux

package removaloperation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"

	"github.com/isty2e/daem/internal/effect/journal/removalnamespace"

	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func TestObserveRemovalSlotPreservesCancellation(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	parent := filepath.Dir(destination.HostPath())
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	selected := filepath.Join(parent, ".daem-cleanup-0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(selected, nil, 0o600); err != nil {
		t.Fatalf("create removal slot: %v", err)
	}
	budget, err := physicalwork.NewBudget(1)
	if err != nil {
		t.Fatalf("construct removal budget: %v", err)
	}
	capability, err := authority.destinations.AcquireRemovalSlot(destination, selected, budget)
	if err != nil {
		t.Fatalf("bind removal slot: %v", err)
	}
	if err := capability.Close(); err != nil {
		t.Fatalf("close removal slot probe: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = authority.observeRemovalSlot(
		ctx,
		destination,
		selected,
		"cleanup stage",
		budget,
		budget.RemainingTreeWork(),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled cleanup observation error = %v, want context.Canceled", err)
	}
}

func TestAcquireRemovalSlotRejectsExhaustedPathBudget(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	parent := filepath.Dir(destination.HostPath())
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	selected := filepath.Join(parent, ".daem-cleanup-0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(selected, nil, 0o600); err != nil {
		t.Fatalf("create removal slot: %v", err)
	}
	budget, err := physicalwork.NewBudget(1)
	if err != nil {
		t.Fatalf("construct removal budget: %v", err)
	}
	for budget.AdmitPathComponents(physicalwork.MaximumPhysicalPathDepth) == nil {
	}

	_, err = authority.destinations.AcquireRemovalSlot(destination, selected, budget)
	if err == nil || !strings.Contains(err.Error(), "path-component work exceeds operation limit") {
		t.Fatalf("acquire removal slot error = %v, want pre-I/O budget rejection", err)
	}
	if _, err := os.Stat(selected); err != nil {
		t.Fatalf("slot changed after budget rejection: %v", err)
	}
}

func emptyRemovalDemandsForTest() recovery.RemovalDemandSet {
	return recovery.RemovalDemandSet{}
}

func bindTestFileRemovalIntent(
	t *testing.T,
	authority *Operation,
	destination mutationnamespace.Destination,
	content []byte,
) {
	t.Helper()
	state, err := recovery.NewBeforeRemovalState(recovery.BeforePathState{
		Existed:       true,
		PathExisted:   true,
		ParentExisted: true,
		PathMode:      recovery.NewPermissionMode(0o600),
		Kind:          recovery.PathKindFile,
		ContentHash:   string(artifact.HashFileContent(content)),
	})
	if err != nil {
		t.Fatalf("construct test file removal state: %v", err)
	}
	bindTestRemovalIntent(t, authority, destination, state)
}

func bindTestDirectoryRemovalIntent(
	t *testing.T,
	authority *Operation,
	destination mutationnamespace.Destination,
) {
	t.Helper()
	state, err := recovery.NewBeforeRemovalState(recovery.BeforePathState{
		Existed:       true,
		PathExisted:   true,
		ParentExisted: true,
		Kind:          recovery.PathKindDirectory,
		ContentHash:   "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	})
	if err != nil {
		t.Fatalf("construct test directory removal state: %v", err)
	}
	bindTestRemovalIntent(t, authority, destination, state)
}

func bindTestRemovalIntent(
	t *testing.T,
	authority *Operation,
	destination mutationnamespace.Destination,
	state recovery.RemovalState,
) {
	t.Helper()
	parentRoot, err := rootedpath.CaptureRoot(filepath.Dir(destination.HostPath()))
	if err != nil {
		t.Fatalf("capture test removal parent: %v", err)
	}
	defer parentRoot.Close()
	parentAuthority, err := parentRoot.Authority()
	if err != nil {
		t.Fatalf("read test removal parent authority: %v", err)
	}
	provenance, err := parentAuthority.Provenance()
	if err != nil {
		t.Fatalf("read test removal parent provenance: %v", err)
	}
	parent, err := recovery.NewRootProvenance(
		provenance.PhysicalRoot(),
		provenance.ObjectFingerprint(),
		provenance.MountFingerprint(),
	)
	if err != nil {
		t.Fatalf("construct test removal parent provenance: %v", err)
	}
	names, err := mutationfs.NewLogicalRemovalNames(
		".daem-tombstone-0123456789abcdef0123456789abcdef",
		".daem-cleanup-0123456789abcdef0123456789abcdef",
	)
	if err != nil {
		t.Fatalf("construct test removal residue: %v", err)
	}
	namespace, err := recovery.NewExistingParentAuthority(parent, names)
	if err != nil {
		t.Fatalf("construct test removal namespace: %v", err)
	}
	demand, err := recovery.NewRemovalDemand(
		destination.Scope(),
		destination.Logical(),
		[]recovery.RemovalState{state},
	)
	if err != nil {
		t.Fatalf("construct test removal demand: %v", err)
	}
	intent, err := recovery.NewRemovalIntent(demand, namespace)
	if err != nil {
		t.Fatalf("construct test removal intent: %v", err)
	}
	allDemands := authority.removalDemands.Demands()
	replaced := false
	for index, existing := range allDemands {
		if existing.Scope() == demand.Scope() && existing.Destination() == demand.Destination() {
			allDemands[index] = demand
			replaced = true
			break
		}
	}
	if !replaced {
		allDemands = append(allDemands, demand)
	}
	demands, err := recovery.NewRemovalDemandSet(allDemands)
	if err != nil {
		t.Fatalf("construct test removal demand set: %v", err)
	}
	budget, err := physicalwork.NewBudget(demands.Len())
	if err != nil {
		t.Fatalf("construct test removal budget: %v", err)
	}
	if authority.removalBindingsPrepared {
		authority.removalBindingsPrepared = false
		authority.removalDestinations = nil
		authority.physicalWorkBudget = nil
	}
	if err := authority.PrepareDemands(demands, budget); err != nil {
		t.Fatalf("prepare test removal demands: %v", err)
	}
	key := Relation{Scope: destination.Scope(), Destination: destination.Logical()}
	if authority.removalIntents == nil {
		authority.removalIntents = make(map[Relation]recovery.RemovalIntent)
	}
	authority.removalIntents[key] = intent
	authority.removalAuthorityBound = true
}

func TestForwardPathCapacityIsPreparedBeforeJournalIntentBinding(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	content := []byte("inside")
	if err := os.WriteFile(filepath.Join(parent, "config"), content, 0o600); err != nil {
		t.Fatalf("write removal candidate: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, content)

	// Resource capacity belongs to the transition demand and physical binding.
	// Durable journal intent authority is established later and remains required
	// by RemoveRootedEntry itself.
	authority.removalIntents = nil
	authority.removalAuthorityBound = false
	if err := authority.PrepareForward(t.Context(), nil); err != nil {
		t.Fatalf("prepare forward removal before journal intent binding: %v", err)
	}
	if authority.forwardRemovalExecution == nil {
		t.Fatal("forward removal path capacity was not transferred before journal publication")
	}
	executionBudget := authority.forwardRemovalExecution
	if err := authority.PrepareForward(t.Context(), nil); err != nil {
		t.Fatalf("repeat forward removal preparation: %v", err)
	}
	if authority.forwardRemovalExecution != executionBudget {
		t.Fatal("repeat forward preparation replaced or duplicated execution capacity")
	}
	if authority.removalAuthorityBound {
		t.Fatal("resource reservation fabricated durable journal intent authority")
	}
}

func TestForwardCleanupCapacityFailureDoesNotPublishPartialPreparation(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	content := []byte("inside")
	path := filepath.Join(parent, "config")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write removal candidate: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, content)
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove current candidate before certified forward state: %v", err)
	}

	demand := authority.removalDemands.Demands()[0]
	relation := Relation{Scope: demand.Scope(), Destination: demand.Destination()}
	state := demand.States()[0]
	certificate := ForwardCandidate{
		Relation: relation,
		State:    state,
		Measure: func(context.Context, workmeasure.ArtifactWork) (workmeasure.ArtifactWork, error) {
			for authority.physicalWorkBudget.AdmitPathComponents(physicalwork.MaximumPhysicalPathDepth) == nil {
			}
			for authority.physicalWorkBudget.AdmitPathComponents(1) == nil {
			}
			return workmeasure.NewArtifactWork(0, int64(len(content)))
		},
	}

	err := authority.PrepareForward(t.Context(), []ForwardCandidate{certificate})
	if err == nil || !strings.Contains(err.Error(), "reserve forward removal capacity") {
		t.Fatalf("forward preparation error = %v, want cleanup-capacity reservation failure", err)
	}
	if authority.forwardRemovalPrepared {
		t.Fatal("failed forward path reservation published prepared state")
	}
	if authority.forwardRemovalReservations != nil {
		t.Fatal("failed forward path reservation published candidate reservations")
	}
	if authority.forwardRemovalExecution != nil {
		t.Fatal("failed forward path reservation published an execution budget")
	}
}

func TestForwardRemovalReacquiresCapabilityAgainstExecutionBudget(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	content := []byte("inside")
	path := filepath.Join(parent, "config")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write removal candidate: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, content)
	if err := authority.PrepareForward(t.Context(), nil); err != nil {
		t.Fatalf("prepare forward removal: %v", err)
	}
	for authority.forwardRemovalExecution.AdmitPathComponents(1) == nil {
	}

	capability, err := authority.destinations.Acquire(destination)
	if err != nil {
		t.Fatalf("acquire pre-removal capability: %v", err)
	}
	expected, err := authority.filesystem.CaptureRootedEntryIdentity(t.Context(), capability)
	if err != nil {
		_ = capability.Close()
		t.Fatalf("capture removal identity: %v", err)
	}
	_, err = authority.RemoveRootedEntry(
		t.Context(),
		destination,
		capability,
		expected,
		"",
	)
	cause := errors.Unwrap(err)
	if err == nil || cause == nil || !strings.Contains(cause.Error(), "path-component work exceeds operation limit") {
		t.Fatalf("forward removal error = %v, want bounded capability rejection", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("candidate changed after pre-effect budget rejection: %v", err)
	}
}

func TestForwardFileRemovalRevalidatesTheSelectedBytesAndObject(t *testing.T) {
	content := []byte("original")
	for _, change := range []string{"chmod", "in-place edit", "replacement", "different admitted bytes"} {
		t.Run(change, func(t *testing.T) {
			root := newProjectRootForMutationTest(t)
			file := filepath.Join(root, "config")
			if err := os.WriteFile(file, content, 0o600); err != nil {
				t.Fatal(err)
			}
			authority, destination := projectMutationDestinationForTest(t, root, "config")
			bindTestFileRemovalIntent(t, authority, destination, content)
			if err := authority.PrepareForward(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			capability, err := authority.destinations.Acquire(destination)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := authority.filesystem.CaptureRootedEntryIdentity(t.Context(), capability)
			if err != nil {
				_ = capability.Close()
				t.Fatal(err)
			}
			selected := artifact.InstalledFileHash(content)
			want := string(content)
			switch change {
			case "chmod":
				err = os.Chmod(file, 0o744)
			case "in-place edit":
				want = "modified"
				err = os.WriteFile(file, []byte(want), 0o600)
			case "replacement":
				if err = os.WriteFile(file+".new", content, 0o600); err == nil {
					err = os.Rename(file+".new", file)
				}
			case "different admitted bytes":
				selected = artifact.InstalledFileHash([]byte("previous"))
			}
			if err != nil {
				_ = capability.Close()
				t.Fatal(err)
			}
			_, err = authority.RemoveRootedEntry(t.Context(), destination, capability, expected, selected)
			remaining, readErr := os.ReadFile(file)
			if change == "chmod" {
				if err != nil || !errors.Is(readErr, os.ErrNotExist) {
					t.Fatalf("chmod prevented removal: remove=%v, read=%v", err, readErr)
				}
			} else if err == nil || readErr != nil || string(remaining) != want {
				t.Fatalf("removed or modified an unverified file: remove=%v, contents=%q, read=%v", err, remaining, readErr)
			}
		})
	}
}

func TestValidateRemovalNamespaceRejectsRelocatedExistingParent(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, []byte("inside"))
	intent, present := authority.removalIntents[Relation{Scope: target.ScopeProject, Destination: destination.Logical()}]
	if !present {
		t.Fatal("test removal intent is missing")
	}
	if err := os.Rename(parent, parent+"-moved"); err != nil {
		t.Fatalf("move removal parent away: %v", err)
	}
	removalDestination, err := authority.DestinationFor(destination.Scope(), destination.Logical())
	if err != nil {
		t.Fatalf("resolve removal namespace destination: %v", err)
	}
	observation, err := authority.destinations.ObserveRemoval(
		context.Background(),
		removalDestination,
		intent.Namespace(),
		authority.physicalWorkBudget,
	)
	if err != nil {
		t.Fatalf("observeRemovalNamespace after parent relocation: %v", err)
	}
	if observation.Status() != recovery.RemovalNamespaceChanged ||
		!strings.Contains(observation.Detail(), "no longer matches") {
		t.Fatalf("namespace observation = %#v, want relocation blocker", observation)
	}
	if err := os.Rename(parent+"-moved", parent); err != nil {
		t.Fatalf("restore relocated removal parent: %v", err)
	}
	observation, err = authority.destinations.ObserveRemoval(
		context.Background(),
		removalDestination,
		intent.Namespace(),
		authority.physicalWorkBudget,
	)
	if err != nil {
		t.Fatalf("observe restored removal parent: %v", err)
	}
	if observation.Status() != recovery.RemovalNamespaceMatched {
		t.Fatalf("restored namespace status = %q, want matched", observation.Status())
	}
}

func TestObserveRemovalNamespaceAdmitsRootValidationBeforeFilesystemWork(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, []byte("inside"))
	intent, present := authority.removalIntents[Relation{
		Scope: target.ScopeProject, Destination: destination.Logical(),
	}]
	if !present {
		t.Fatal("test removal intent is missing")
	}
	removalDestination, err := authority.DestinationFor(
		destination.Scope(),
		destination.Logical(),
	)
	if err != nil {
		t.Fatalf("resolve removal namespace destination: %v", err)
	}
	budget, err := physicalwork.NewBudget(1)
	if err != nil {
		t.Fatalf("construct removal budget: %v", err)
	}
	for budget.AdmitPathComponents(physicalwork.MaximumPhysicalPathDepth) == nil {
	}
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatalf("replace selected root path: %v", err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatalf("create replacement selected root: %v", err)
	}

	_, err = authority.destinations.ObserveRemoval(
		t.Context(),
		removalDestination,
		intent.Namespace(),
		budget,
	)
	if err == nil || !strings.Contains(err.Error(), "path-component work exceeds operation limit") {
		t.Fatalf("namespace observation error = %v, want pre-I/O budget rejection", err)
	}
}

func TestValidateRemovalNamespaceRejectsReplacementExistingParent(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	bindTestFileRemovalIntent(t, authority, destination, []byte("inside"))
	intent, present := authority.removalIntents[Relation{Scope: target.ScopeProject, Destination: destination.Logical()}]
	if !present {
		t.Fatal("test removal intent is missing")
	}
	if err := os.Rename(parent, parent+"-moved"); err != nil {
		t.Fatalf("move removal parent away: %v", err)
	}
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("replace removal parent: %v", err)
	}
	removalDestination, err := authority.DestinationFor(destination.Scope(), destination.Logical())
	if err != nil {
		t.Fatalf("resolve removal namespace destination: %v", err)
	}
	if err := authority.destinations.RequireRemoval(
		context.Background(),
		removalDestination,
		intent.Namespace(),
		authority.physicalWorkBudget,
	); err == nil {
		t.Fatal("validateRemovalNamespace accepted replacement parent")
	}
}

func TestValidateRemovalNamespaceHandlesInitiallyAbsentParentVariants(t *testing.T) {
	for _, test := range []struct {
		name    string
		prepare func(*testing.T, string)
		want    recovery.RemovalNamespaceObservationStatus
	}{
		{
			name: "remains absent",
			want: recovery.RemovalNamespaceMatched,
		},
		{
			name: "created on retained mount",
			prepare: func(t *testing.T, parent string) {
				if err := os.Mkdir(parent, 0o700); err != nil {
					t.Fatalf("create parent: %v", err)
				}
			},
			want: recovery.RemovalNamespaceMatched,
		},
		{
			name: "created as file",
			prepare: func(t *testing.T, parent string) {
				if err := os.WriteFile(parent, []byte("not a directory"), 0o600); err != nil {
					t.Fatalf("create parent file: %v", err)
				}
			},
			want: recovery.RemovalNamespaceChanged,
		},
		{
			name: "created as symlink",
			prepare: func(t *testing.T, parent string) {
				if err := os.Symlink(t.TempDir(), parent); err != nil {
					t.Fatalf("create parent symlink: %v", err)
				}
			},
			want: recovery.RemovalNamespaceChanged,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := newProjectRootForMutationTest(t)
			_, destination := projectMutationDestinationForTest(t, root, ".agent/config")
			namespace := testInitiallyAbsentRemovalNamespace(t, destination, ".agent")
			budget, err := physicalwork.NewBudget(1)
			if err != nil {
				t.Fatalf("construct removal budget: %v", err)
			}
			captured, bound, err := rootedpath.CaptureDestinationBounded(
				destination.HostPath(),
				physicalwork.MaximumPhysicalPathDepth,
				budget,
			)
			if err != nil {
				t.Fatalf("capture current removal destination: %v", err)
			}
			defer captured.Close()
			if test.prepare != nil {
				test.prepare(t, filepath.Join(root, ".agent"))
			}

			observation, err := removalnamespace.Observe(
				t.Context(),
				captured,
				bound,
				namespace,
				budget,
			)
			if err != nil {
				t.Fatalf("observe initially absent removal namespace: %v", err)
			}
			if observation.Status() != test.want {
				t.Fatalf("namespace status = %q, want %q; detail=%q", observation.Status(), test.want, observation.Detail())
			}
		})
	}
}

func testInitiallyAbsentRemovalNamespace(
	t *testing.T,
	destination mutationnamespace.Destination,
	missingSuffix string,
) recovery.RemovalNamespaceAuthority {
	t.Helper()
	evidence, err := destination.RootedPath().Root().Provenance()
	if err != nil {
		t.Fatalf("read retained root provenance: %v", err)
	}
	provenance, err := recovery.NewRootProvenance(
		evidence.PhysicalRoot(),
		evidence.ObjectFingerprint(),
		evidence.MountFingerprint(),
	)
	if err != nil {
		t.Fatalf("construct retained root provenance: %v", err)
	}
	names, err := mutationfs.NewLogicalRemovalNames(
		".daem-tombstone-fedcba9876543210fedcba9876543210",
		".daem-cleanup-fedcba9876543210fedcba9876543210",
	)
	if err != nil {
		t.Fatalf("construct logical removal names: %v", err)
	}
	namespace, err := recovery.NewInitiallyAbsentParentAuthority(provenance, missingSuffix, names)
	if err != nil {
		t.Fatalf("construct initially absent removal namespace: %v", err)
	}
	return namespace
}

func TestCleanupIntentsDischargesObservedAction(t *testing.T) {
	for _, test := range []struct {
		name    string
		action  recovery.RemovalCleanupActionKind
		content string
	}{
		{"absent slots", recovery.RemovalCleanupActionConfirmAbsence, ""},
		{"file residue", recovery.RemovalCleanupActionPromoteResidue, "original"},
		{"empty file residue", recovery.RemovalCleanupActionPromoteResidue, ""},
		{"partial directory", recovery.RemovalCleanupActionCleanupProgress, "remaining"},
		{"empty directory", recovery.RemovalCleanupActionCleanupProgress, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := newProjectRootForMutationTest(t)
			if err := os.Mkdir(filepath.Join(root, ".agent"), 0o700); err != nil {
				t.Fatal(err)
			}
			op, dest := projectMutationDestinationForTest(t, root, ".agent/config")
			if test.action == recovery.RemovalCleanupActionCleanupProgress {
				bindTestDirectoryRemovalIntent(t, op, dest)
			} else {
				bindTestFileRemovalIntent(t, op, dest, []byte(test.content))
			}
			intent, err := op.IntentFor(dest.Scope(), dest.Logical())
			if err != nil {
				t.Fatal(err)
			}
			residue, cleanup, err := removalnamespace.Paths(intent.Namespace())
			if err != nil {
				t.Fatal(err)
			}
			switch test.action {
			case recovery.RemovalCleanupActionPromoteResidue:
				writeMutationTestFile(t, residue, test.content)
			case recovery.RemovalCleanupActionCleanupProgress:
				if err := os.Mkdir(cleanup, 0o700); err != nil {
					t.Fatal(err)
				}
				if test.content != "" {
					writeMutationTestFile(t, filepath.Join(cleanup, "child"), test.content)
				}
			}

			ready := false
			done, err := op.CleanupIntents(t.Context(), []recovery.RemovalIntent{intent}, false, func(obligations []recovery.RemovalCleanupObligation) bool {
				ready = len(obligations) == 1 && obligations[0].Readiness() == recovery.RemovalCleanupDischarged && obligations[0].Action() == test.action
				return ready
			})
			if err != nil || !ready || len(done) != 1 || done[0].Action() != test.action {
				t.Fatalf("cleanup = %v, %v; want discharged %s", done, err, test.action)
			}
			for _, path := range []string{residue, cleanup} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("slot %q after cleanup: %v", path, err)
				}
			}
		})
	}
}

func TestEmptyCleanupStillRequiresRetirementReadiness(t *testing.T) {
	op, _ := projectMutationDestinationForTest(t, newProjectRootForMutationTest(t), ".agent/config")
	called := false
	done, err := op.CleanupIntents(t.Context(), nil, false, func(obligations []recovery.RemovalCleanupObligation) bool {
		called = len(obligations) == 0
		return false
	})
	if !called || err == nil || done != nil {
		t.Fatalf("empty cleanup ignored retirement refusal: %v, %v", done, err)
	}
}

func TestCleanupIntentsStopsAtFirstFailure(t *testing.T) {
	for _, failure := range []string{"blocked at preflight", "changed after preflight", "cleanup failed"} {
		t.Run(failure, func(t *testing.T) {
			root := newProjectRootForMutationTest(t)
			op, _ := projectMutationDestinationForTest(t, root, ".agent/one/config")
			var intents []recovery.RemovalIntent
			var residues, stages [3]string
			for i, name := range []string{"one", "two", "three"} {
				relative := ".agent/" + name + "/config"
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, relative)), 0o700); err != nil {
					t.Fatal(err)
				}
				dest, err := op.destinations.Resolve(target.ScopeProject, outputtest.Parse(t, relative))
				if err != nil {
					t.Fatal(err)
				}
				bindTestFileRemovalIntent(t, op, dest, []byte("allowed"))
				intent, err := op.IntentFor(dest.Scope(), dest.Logical())
				if err != nil {
					t.Fatal(err)
				}
				intents = append(intents, intent)
				residues[i], stages[i], err = removalnamespace.Paths(intent.Namespace())
				if err != nil {
					t.Fatal(err)
				}
				writeMutationTestFile(t, residues[i], "allowed")
			}
			if failure == "blocked at preflight" {
				writeMutationTestFile(t, residues[1], "foreign")
			}
			op.filesystem = &growRemovalStageBeforeCleanupStore{Store: op.filesystem, grow: func(path string) {
				if failure == "changed after preflight" {
					writeMutationTestFile(t, residues[1], "foreign")
				}
				if failure == "cleanup failed" {
					writeMutationTestFile(t, path, "larger than allowed")
				}
			}}

			done, err := op.CleanupIntents(t.Context(), intents, false, func([]recovery.RemovalCleanupObligation) bool {
				t.Fatal("incomplete cleanup reached retirement")
				return true
			})
			var blocked *removalCleanupError
			if done != nil || !errors.As(err, &blocked) {
				t.Fatalf("expected typed cleanup failure, got %v, %v", done, err)
			}
			assertMutationTestFile(t, residues[2], "allowed")
			if failure == "cleanup failed" {
				assertMutationTestFile(t, stages[0], "larger than allowed")
				assertMutationTestFile(t, residues[1], "allowed")
				return
			}
			if blocked.readiness != recovery.RemovalCleanupBlocked || blocked.reason != recovery.RemovalCleanupReasonResidueMismatch {
				t.Fatalf("cleanup error = %#v, want blocked residue mismatch", err)
			}
			assertMutationTestFile(t, residues[1], "foreign")
			if _, err := os.Lstat(stages[1]); !os.IsNotExist(err) {
				t.Fatalf("mismatched residue promoted: %v", err)
			}
			if failure == "blocked at preflight" {
				assertMutationTestFile(t, residues[0], "allowed")
				return
			}
			for _, path := range []string{residues[0], stages[0]} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("first cleanup did not finish: %v", err)
				}
			}
		})
	}
}

type growRemovalStageBeforeCleanupStore struct {
	mutationfs.Store
	grow  func(string)
	calls int
}

func (filesystem *growRemovalStageBeforeCleanupStore) CleanupRootedRemovalStage(
	ctx context.Context,
	capability rootedpath.CommitCapability,
	expected mutationfs.EntryIdentity,
	names mutationfs.LogicalRemovalNames,
	limits mutationfs.TreeTraversalLimits,
) (mutationfs.CommitOutcome, error) {
	path, err := capability.Destination().LexicalPath()
	if err != nil {
		return mutationfs.CommitOutcome{}, err
	}
	filesystem.calls++
	filesystem.grow(path)
	return filesystem.Store.CleanupRootedRemovalStage(
		ctx,
		capability,
		expected,
		names,
		limits,
	)
}

func TestExecuteRemovalCleanupRejectsGrowthBeyondZeroSemanticWork(t *testing.T) {
	for _, test := range []struct {
		name      string
		directory bool
		prepare   func(*testing.T, string)
		grow      func(*testing.T, string)
	}{
		{
			name: "file gains one byte",
			prepare: func(t *testing.T, path string) {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			grow: func(t *testing.T, path string) {
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:      "directory gains one child",
			directory: true,
			prepare: func(t *testing.T, path string) {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			grow: func(t *testing.T, path string) {
				if err := os.WriteFile(filepath.Join(path, "new"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := newProjectRootForMutationTest(t)
			parent := filepath.Join(root, ".agent")
			if err := os.Mkdir(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
			if test.directory {
				bindTestDirectoryRemovalIntent(t, authority, destination)
			} else {
				bindTestFileRemovalIntent(t, authority, destination, nil)
			}
			intent := authority.removalIntents[Relation{
				Scope: target.ScopeProject, Destination: destination.Logical(),
			}]
			_, cleanupPath, err := removalnamespace.Paths(intent.Namespace())
			if err != nil {
				t.Fatal(err)
			}
			test.prepare(t, cleanupPath)
			base := authority.filesystem
			filesystem := &growRemovalStageBeforeCleanupStore{
				Store: base,
				grow:  func(path string) { test.grow(t, path) },
			}
			authority.filesystem = filesystem
			if _, err := authority.CleanupIntents(t.Context(), []recovery.RemovalIntent{intent}, false, func([]recovery.RemovalCleanupObligation) bool { return true }); err == nil {
				t.Fatal("cleanup accepted growth beyond zero semantic work")
			}
			if filesystem.calls != 1 {
				t.Fatalf("cleanup calls = %d, want 1", filesystem.calls)
			}
			if _, err := os.Lstat(cleanupPath); err != nil {
				t.Fatalf("grown cleanup stage was removed: %v", err)
			}
		})
	}
}

func TestRemovalCleanupActionFailureHasStablePublicSafeReason(t *testing.T) {
	root := newProjectRootForMutationTest(t)
	parent := filepath.Join(root, ".agent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("create removal parent: %v", err)
	}
	authority, destination := projectMutationDestinationForTest(t, root, ".agent/config")
	content := []byte("authorized")
	bindTestFileRemovalIntent(t, authority, destination, content)
	intent := authority.removalIntents[Relation{
		Scope: target.ScopeProject, Destination: destination.Logical(),
	}]
	matched, err := recovery.NewRemovalNamespaceObservation(recovery.RemovalNamespaceMatched, "")
	if err != nil {
		t.Fatalf("construct matched namespace: %v", err)
	}
	residue, err := recovery.NewRemovalResidueEntryObservation(
		recovery.RemovalResidueEntryPresent,
		recovery.PathKindFile,
		string(artifact.HashFileContent(content)),
		recovery.NewPermissionMode(0o600),
		"",
		"",
	)
	if err != nil {
		t.Fatalf("construct residue observation: %v", err)
	}
	absent, err := recovery.NewRemovalResidueEntryObservation(
		recovery.RemovalResidueEntryAbsent,
		"",
		"",
		nil,
		"",
		"",
	)
	if err != nil {
		t.Fatalf("construct absent observation: %v", err)
	}
	obligation, err := intent.AssessCleanup(
		matched,
		recovery.NewRemovalResidueObservation(residue, absent),
	)
	if err != nil {
		t.Fatalf("assess cleanup: %v", err)
	}

	publicErr := newRemovalCleanupError(obligation, errors.New("private path /Users/example/secret"))
	var cleanupErr *removalCleanupError
	if !errors.As(publicErr, &cleanupErr) {
		t.Fatalf("cleanup error type = %T, want *removalCleanupError", publicErr)
	}
	if cleanupErr.reason != recovery.RemovalCleanupReasonActionFailed ||
		!strings.Contains(publicErr.Error(), `cleanup action "promote_residue" did not complete`) {
		t.Fatalf("cleanup error = %v, want stable action failure", publicErr)
	}
	if strings.Contains(publicErr.Error(), "/Users/example/secret") {
		t.Fatalf("cleanup error exposed private cause: %v", publicErr)
	}
}
