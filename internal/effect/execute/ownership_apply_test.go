package execute

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit/aggregatefixture"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/claimoperation"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"

	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"

	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"

	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"

	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func bindNilOwnershipRegistryStore(
	*rootedpath.CapturedRoot,
	rootedpath.Destination,
	int,
	rootedpath.PhysicalTraversalBudget,
) (ownershipmutation.RegistryStore, error) {
	return nil, nil
}

func TestOrdinaryAcquisitionRequiresTheCheckedDocumentUnit(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	effect := input.AggregateEffects[0]
	unit := observe.DocumentUnit(effect.DocumentAddress(), effect.ProjectionEffects()[0].Contract().Address().Footprint())
	check, present := input.ClaimChecks.CheckFor(unit)
	if !present {
		t.Fatal("fixture lacks its initial check")
	}
	if _, err := PrepareApplyEffectPlan(input); err != nil {
		t.Fatal(err)
	}

	// A check at the same destination for a different footprint cannot
	// establish that the selected registration is free.
	address, ok := check.Placement.ExactAddress()
	if !ok {
		t.Fatal("expected an exact document entry")
	}
	var unrelated observe.ControlFacts
	whole, err := ownership.NewManagedAddress(address.PathAuthority(), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := unrelated.AddCheck(observe.PathUnit(unit.Destination()), observe.ClaimCheck{Placement: whole.Placement()}); err != nil {
		t.Fatal(err)
	}
	input.ClaimChecks = unrelated.ClaimChecks
	if _, err := PrepareApplyEffectPlan(input); err == nil {
		t.Fatal("a different unit supplied missing acquisition evidence")
	}
	if _, err := ApplyWithOptions(t.Context(), input, ApplyOptions{}); err == nil {
		t.Fatal("dispatch admitted an unchecked acquisition")
	}
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
}

func TestGlobalOwnershipApplyRequiresRegistryBinderBeforeDurableEffects(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	input.OwnershipRegistryBinder = nil

	_, err := ApplyWithOptions(context.Background(), input, ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "apply ownership registry binder is required") {
		t.Fatalf("ApplyWithOptions error = %v, want missing binder refusal", err)
	}
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
	if _, statErr := os.Stat(input.Paths.OwnershipRegistryPath); !os.IsNotExist(statErr) {
		t.Fatalf("ownership registry stat error = %v, want absent", statErr)
	}
	if _, statErr := os.Stat(input.Paths.StatefilePath); !os.IsNotExist(statErr) {
		t.Fatalf("statefile stat error = %v, want absent", statErr)
	}
}

func TestGlobalOwnershipApplyRejectsNilStoreFromRegistryBinder(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	input.OwnershipRegistryBinder = bindNilOwnershipRegistryStore

	_, err := ApplyWithOptions(context.Background(), input, ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "binder returned a nil store") {
		t.Fatalf("ApplyWithOptions error = %v, want nil-store refusal", err)
	}
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
	if _, statErr := os.Stat(input.Paths.OwnershipRegistryPath); !os.IsNotExist(statErr) {
		t.Fatalf("ownership registry stat error = %v, want absent", statErr)
	}
}

func TestGlobalOwnershipRecoveryRequiresReaderAndBinderBeforeEffects(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.StatefileWritten {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}

	_, err = journal.LoadActivePlanWithOptions(
		context.Background(),
		input.Paths.JournalPaths(),
		journal.PlanLoadOptions{
			Filesystem:  testFilesystem(),
			Resolver:    journalDestinationResolver(input.Paths),
			Codecs:      testAggregateCodecs(),
			StateCodec:  testStateCodec(),
			StateReader: testStateReader(input.Paths.StatefilePath),
		},
	)
	if err == nil || !strings.Contains(err.Error(), "ownership registry reader is required") {
		t.Fatalf("LoadActivePlanWithOptions error = %v, want missing reader refusal", err)
	}
	recoveryPlan, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlanWithOptions with reader returned error: %v", err)
	}
	err = executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		recoveryPlan,
		input.Paths,
		RecoveryOptions{
			Resolver:    destinationResolver(input.Paths),
			Codecs:      testAggregateCodecs(),
			StateCodec:  testStateCodec(),
			StateReader: testStateReader(input.Paths.StatefilePath),
			Filesystem:  testFilesystem(),
		},
	)
	if err == nil || !strings.Contains(err.Error(), "recovery ownership registry binder is required") {
		t.Fatalf("ExecuteRecoveryPlanWithOptions error = %v, want missing binder refusal", err)
	}
	if claim := requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath); claim.State() != ownership.ClaimReserved {
		t.Fatalf("claim state = %q, want reserved", claim.State())
	}
	if _, statErr := os.Stat(fixture.hostConfigPath); statErr != nil {
		t.Fatalf("host config stat returned error after binder refusal: %v", statErr)
	}
	if err := journal.RequireNoInterruptedApply(t.Context(), input.Paths.RecoveryDir); err == nil {
		t.Fatal("missing recovery binder removed active recovery evidence")
	}
}

func TestManagedPathOwnershipRelocationTreatsOldAndNewLocalityIndependently(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	owner, err := stateauthority.New(mustObservedPathAuthority(t, filepath.Join(root, "state.json")), filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	projectState := testManagedPathEffectState(t, "oracle", outputtest.Parse(t, ".agents/skills/oracle"))
	globalState, err := durable.NewManagedPathState(
		projectState.Subject(),
		projectState.ConsumerTargets(),
		target.ScopeGlobal,
		outputtest.Parse(t, "~/global-old"),
		projectState.ContentHash(),
		projectState.ContentKind(),
		projectState.PermissionPolicy(),
		projectState.FileMode(),
	)
	if err != nil {
		t.Fatal(err)
	}
	oldGlobal, err := ownership.NewManagedAddress(mustObservedPathAuthority(t, filepath.Join(root, "global-old")), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(oldGlobal, owner)
	if err != nil {
		t.Fatal(err)
	}
	newGlobal, err := ownership.NewManagedAddress(mustObservedPathAuthority(t, filepath.Join(root, "global-new")), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	var facts observe.ControlFacts
	if err := facts.AddCheck(observe.PathUnit(globalState.Destination()), observe.ClaimCheck{
		Placement: oldGlobal.Placement(), Claims: ownership.Intersections{Confirmed: []ownership.Claim{claim}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := facts.AddCheck(observe.PathUnit(outputtest.Parse(t, "~/global-new")), observe.ClaimCheck{Placement: newGlobal.Placement()}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		previous    durable.ManagedPathState
		scope       target.Scope
		destination output.Destination
		wantKinds   []ownershipmutation.TransitionKind
	}{
		{
			name: "project to global acquires only", previous: projectState,
			scope: target.ScopeGlobal, destination: outputtest.Parse(t, "~/global-new"),
			wantKinds: []ownershipmutation.TransitionKind{ownershipmutation.TransitionAcquire},
		},
		{
			name: "global to project releases only", previous: globalState,
			scope: target.ScopeProject, destination: outputtest.Parse(t, ".agents/skills/oracle"),
			wantKinds: []ownershipmutation.TransitionKind{ownershipmutation.TransitionRelease},
		},
		{
			name: "global to global releases then acquires", previous: globalState,
			scope: target.ScopeGlobal, destination: outputtest.Parse(t, "~/global-new"),
			wantKinds: []ownershipmutation.TransitionKind{ownershipmutation.TransitionRelease, ownershipmutation.TransitionAcquire},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			previous := test.previous
			effect := managedPathEffectForTest(t, reconcile.ManagedPathDecisionInput{
				Kind: reconcile.ManagedPathReplace, Subject: previous.Subject(), ConsumerTargets: previous.ConsumerTargets(),
				Scope: test.scope, Destination: test.destination, DesiredHash: testArtifactHash("new"),
				ContentKind: previous.ContentKind(), PermissionPolicy: previous.PermissionPolicy(), Previous: &previous,
			})
			plan, err := claimoperation.ForEffects(
				[]effectpreparation.ManagedPathEffect{effect}, nil, owner, facts.ClaimChecks, "operation-1",
			)
			if err != nil {
				t.Fatalf("bind claims: %v", err)
			}
			transitions := plan.Transitions()
			if len(transitions) != len(test.wantKinds) {
				t.Fatalf("transitions = %#v, want kinds %#v", transitions, test.wantKinds)
			}
			for index, want := range test.wantKinds {
				if transitions[index].Kind() != want {
					t.Fatalf("transition[%d].Kind() = %q, want %q", index, transitions[index].Kind(), want)
				}
			}
		})
	}
}

func TestGlobalOwnershipCancellationAfterReservationRestoresAbsentClaim(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.RollbackStageStarted {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipPreparationFailureSettlesClaimAndJournal(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	wantErr := errors.New("injected ownership preparation validation failure")
	validationCalls := 0

	_, err := ApplyWithOptions(context.Background(), input, ApplyOptions{
		ValidateBeforeEffects: func(context.Context, mutation.PhysicalAuthoritySet) error {
			validationCalls++
			if validationCalls == 2 {
				return wantErr
			}
			return nil
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("ApplyWithOptions error = %v, want ownership preparation failure", err)
	}
	if strings.Contains(err.Error(), "failure settlement") {
		t.Fatalf("ApplyWithOptions error exposed cursor settlement failure: %v", err)
	}
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipPreparationRollbackFailureRetainsJournalAndPrimaryError(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	primary := errors.New("injected ownership preparation validation failure")
	rollback := errors.New("injected ownership rollback validation failure")
	validationCalls := 0

	_, err := ApplyWithOptions(context.Background(), input, ApplyOptions{
		ValidateBeforeEffects: func(context.Context, mutation.PhysicalAuthoritySet) error {
			validationCalls++
			if validationCalls == 2 {
				return primary
			}
			return nil
		},
		ValidateCompensationAuthority: func(context.Context) error {
			return rollback
		},
	})
	if !errors.Is(err, primary) {
		t.Fatalf("ApplyWithOptions error = %v, want primary preparation failure", err)
	}
	if !errors.Is(applyprogram.FailedRollbackCause(err), rollback) ||
		!strings.Contains(err.Error(), "recovery journal retained") {
		t.Fatalf("ApplyWithOptions error = %v, want rollback failure and recovery guidance", err)
	}
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
	assertHostMissing(t, fixture.hostConfigPath)
	assertActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipCancellationAfterHostActionRollsBackHostAndClaim(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.ActionDone {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
	assertHostMissing(t, fixture.hostConfigPath)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipCancellationAfterStateCommitRecoversByFinalizingClaim(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.StatefileWritten {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}
	claim := requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath)
	if claim.State() != ownership.ClaimReserved {
		t.Fatalf("claim state = %q, want reserved", claim.State())
	}
	if _, err := os.Stat(fixture.hostConfigPath); err != nil {
		t.Fatalf("host config stat returned error: %v", err)
	}
	if _, err := statefile.Load(t.Context(), input.Paths.StatefilePath); err != nil {
		t.Fatalf("statefile load returned error: %v", err)
	}

	recoveryPlan, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if recoveryPlan.Classification() != recovery.ClassificationNeedsFinalize {
		t.Fatalf("classification = %q, want needs_finalize", recoveryPlan.Classification())
	}
	if err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		recoveryPlan,
		input.Paths,
		RecoveryOptions{
			Resolver:                destinationResolver(input.Paths),
			Codecs:                  testAggregateCodecs(),
			OwnershipRegistryBinder: testOwnershipRegistryBinder(),
			StateCodec:              testStateCodec(),
			StateReader:             testStateReader(input.Paths.StatefilePath),
			Filesystem:              testFilesystem(),
		},
	); err != nil {
		t.Fatalf("ExecuteRecoveryPlan returned error: %v", err)
	}
	claim = requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath)
	if claim.State() != ownership.ClaimActive || claim.OperationID() != "" {
		t.Fatalf("finalized claim = %#v, want active without operation id", claim)
	}
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipRecoveryRejectsUnadmittedSuccessorAfterConvergence(t *testing.T) {
	fixture, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.StatefileWritten {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}
	recoveryPlan, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if recoveryPlan.Classification() != recovery.ClassificationNeedsFinalize {
		t.Fatalf("classification = %q, want needs_finalize", recoveryPlan.Classification())
	}

	prepared := requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath)
	unrelatedAddress, err := ownership.NewManagedAddressFromLegacy(
		mustObservedPathAuthority(t, fixture.hostConfigPath+".unrelated"),
		"",
	)
	if err != nil {
		t.Fatalf("construct unrelated ownership address: %v", err)
	}
	unrelatedClaim, err := ownership.NewActiveClaim(unrelatedAddress, prepared.Owner())
	if err != nil {
		t.Fatalf("construct unrelated ownership claim: %v", err)
	}
	unrelatedValue, _ := ownership.PresentClaim(unrelatedClaim)
	store, err := ownershipstore.New(input.Paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatalf("construct ownership store: %v", err)
	}
	acceptedEffects := 0

	err = executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		recoveryPlan,
		input.Paths,
		RecoveryOptions{
			Resolver:                destinationResolver(input.Paths),
			Codecs:                  testAggregateCodecs(),
			OwnershipRegistryBinder: testOwnershipRegistryBinder(),
			StateCodec:              testStateCodec(),
			StateReader:             testStateReader(input.Paths.StatefilePath),
			Filesystem:              testFilesystem(),
			AcceptVisibilityChanges: func(context.Context) error {
				acceptedEffects++
				if acceptedEffects != 1 {
					return nil
				}
				_, applyErr := store.Apply(
					context.Background(),
					unrelatedAddress,
					ownership.NoClaim(),
					unrelatedValue,
					mustObservedPathReference(t, unrelatedAddress.Path()),
					mustObservedPathReference(t, input.Paths.StatefilePath),
				)
				return applyErr
			},
		},
	)
	var stale mutation.StaleSnapshotError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want stale ownership successor", err)
	}
	if acceptedEffects != 1 {
		t.Fatalf("accepted recovery effects = %d, want 1", acceptedEffects)
	}
	registry, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("load mutated ownership registry: %v", err)
	}
	if claims := registry.Claims(); len(claims) != 2 {
		t.Fatalf("ownership claims = %#v, want finalized plus unrelated", claims)
	}
	assertRecoveryJournalRetained(t, recoveryPlan)
}

func TestGlobalOwnershipReleaseRemainsActiveUntilRecoveryFinalizesRemoval(t *testing.T) {
	_, input := globalOwnershipRemoveInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.StatefileWritten {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation", err)
	}
	if claim := requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath); claim.State() != ownership.ClaimActive {
		t.Fatalf("release claim state = %q, want active before finalization", claim.State())
	}

	recoveryPlan, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if recoveryPlan.Classification() != recovery.ClassificationNeedsFinalize {
		t.Fatalf("classification = %q, want needs_finalize", recoveryPlan.Classification())
	}
	if err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		recoveryPlan,
		input.Paths,
		RecoveryOptions{
			Resolver:                destinationResolver(input.Paths),
			Codecs:                  testAggregateCodecs(),
			OwnershipRegistryBinder: testOwnershipRegistryBinder(),
			StateCodec:              testStateCodec(),
			StateReader:             testStateReader(input.Paths.StatefilePath),
			Filesystem:              testFilesystem(),
		},
	); err != nil {
		t.Fatalf("ExecuteRecoveryPlan returned error: %v", err)
	}
	assertOwnershipRegistryClaimCount(t, input.Paths.OwnershipRegistryPath, 0)
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipCancellationAfterFinalizationLeavesCleanAfterJournal(t *testing.T) {
	_, input := globalOwnershipCreateInput(t)
	ctx, cancel := context.WithCancel(context.Background())
	result, err := ApplyWithOptions(ctx, input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.JournalCleanupStarted {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyWithOptions error = %v, want context cancellation during cleanup", err)
	}
	assertCommittedApplyResult(t, result, input.Paths.StatefilePath, input.Paths.StatefilePath, 1)
	if claim := requireOnlyOwnershipClaim(t, input.Paths.OwnershipRegistryPath); claim.State() != ownership.ClaimActive {
		t.Fatalf("claim state = %q, want finalized active", claim.State())
	}
	recoveryPlan, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if recoveryPlan.Classification() != recovery.ClassificationCleanAfter {
		t.Fatalf("classification = %q, want clean_after", recoveryPlan.Classification())
	}
	if err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		recoveryPlan,
		input.Paths,
		RecoveryOptions{
			Resolver:                destinationResolver(input.Paths),
			Codecs:                  testAggregateCodecs(),
			OwnershipRegistryBinder: testOwnershipRegistryBinder(),
			StateCodec:              testStateCodec(),
			StateReader:             testStateReader(input.Paths.StatefilePath),
			Filesystem:              testFilesystem(),
		},
	); err != nil {
		t.Fatalf("ExecuteRecoveryPlan returned error: %v", err)
	}
	assertNoActiveRecoveryOperation(t, input.Paths.RecoveryDir)
}

func TestGlobalOwnershipContradictoryFinalizeEvidenceBlocksAndPreservesUnrelatedClaims(t *testing.T) {
	_, input := globalOwnershipCreateInput(t)
	store, err := ownershipstore.New(input.Paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatalf("ownership store New returned error: %v", err)
	}
	var tamperErr error
	result, err := ApplyWithOptions(context.Background(), input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind != executionevent.StatefileWritten || tamperErr != nil {
			return
		}
		registry, loadErr := store.Load(context.Background())
		if loadErr != nil {
			tamperErr = loadErr
			return
		}
		claims := registry.Claims()
		if len(claims) != 1 {
			tamperErr = errors.New("expected one prepared claim")
			return
		}
		prepared, _ := ownership.PresentClaim(claims[0])
		_, tamperErr = store.Apply(context.Background(), claims[0].Address(), prepared, ownership.NoClaim())
	}})
	if tamperErr != nil {
		t.Fatalf("tamper ownership claim returned error: %v", tamperErr)
	}
	if err == nil || !strings.Contains(err.Error(), "finalize ownership claim") {
		t.Fatalf("ApplyWithOptions error = %v, want finalize failure", err)
	}
	assertCommittedApplyResult(t, result, input.Paths.StatefilePath, input.Paths.StatefilePath, 1)
	blocked, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if blocked.Classification() != recovery.ClassificationBlocked {
		t.Fatalf("classification = %q, want blocked", blocked.Classification())
	}

	transition := blocked.ClaimTransitions()[0]
	if _, err := store.Apply(context.Background(), transition.Address(), ownership.NoClaim(), transition.Prepared(),
		mustObservedPathReference(t, transition.Address().Path()), mustObservedPathReference(t, input.Paths.StatefilePath)); err != nil {
		t.Fatalf("restore prepared claim returned error: %v", err)
	}
	unrelatedAddress, err := ownership.NewManagedAddressFromLegacy(mustObservedPathAuthority(t, transition.Address().Path()+".unrelated"), "")
	if err != nil {
		t.Fatalf("NewManagedAddress returned error: %v", err)
	}
	unrelatedClaim, err := ownership.NewActiveClaim(unrelatedAddress, transition.Owner())
	if err != nil {
		t.Fatalf("NewActiveClaim returned error: %v", err)
	}
	unrelatedValue, _ := ownership.PresentClaim(unrelatedClaim)
	if _, err := store.Apply(context.Background(), unrelatedAddress, ownership.NoClaim(), unrelatedValue,
		mustObservedPathReference(t, unrelatedAddress.Path()), mustObservedPathReference(t, input.Paths.StatefilePath)); err != nil {
		t.Fatalf("write unrelated claim returned error: %v", err)
	}

	finalizable, err := loadActivePlanWithTestCodecs(context.Background(), input.Paths)
	if err != nil {
		t.Fatalf("reload active plan returned error: %v", err)
	}
	if finalizable.Classification() != recovery.ClassificationNeedsFinalize {
		t.Fatalf("classification = %q, want needs_finalize", finalizable.Classification())
	}
	if err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		finalizable,
		input.Paths,
		RecoveryOptions{
			Resolver:                destinationResolver(input.Paths),
			Codecs:                  testAggregateCodecs(),
			OwnershipRegistryBinder: testOwnershipRegistryBinder(),
			StateCodec:              testStateCodec(),
			StateReader:             testStateReader(input.Paths.StatefilePath),
			Filesystem:              testFilesystem(),
		},
	); err != nil {
		t.Fatalf("ExecuteRecoveryPlan returned error: %v", err)
	}
	registry, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("ownership store Load returned error: %v", err)
	}
	if claims := registry.Claims(); len(claims) != 2 {
		t.Fatalf("ownership claims = %#v, want finalized plus unrelated", claims)
	}
}

func globalOwnershipCreateInput(t *testing.T) (mcpProjectionApplyFixture, ApplyInput) {
	t.Helper()
	return globalAggregateOwnershipInput(t, false)
}

func globalOwnershipRemoveInput(t *testing.T) (mcpProjectionApplyFixture, ApplyInput) {
	t.Helper()
	return globalAggregateOwnershipInput(t, true)
}

func globalAggregateOwnershipInput(
	t *testing.T,
	removing bool,
) (mcpProjectionApplyFixture, ApplyInput) {
	return globalAggregateOwnershipInputAtHome(t, removing, "home")
}

func globalAggregateOwnershipInputAtHome(
	t *testing.T,
	removing bool,
	homeComponent string,
) (mcpProjectionApplyFixture, ApplyInput) {
	t.Helper()

	fixture := newClaudeGlobalMCPProjectionApplyFixtureAtHome(t, homeComponent)
	fixture.paths.DataDir = filepath.Join(fixture.root, "data")
	fixture.paths.OwnershipRegistryPath = filepath.Join(fixture.paths.DataDir, "ownership", "claims.json")

	canonical := fixture.claudeGlobalCanonicalEntry(t, "context7", "npx")
	lockedContract := snapshottest.MCPProjection(t, snapshottest.MCPProjectionInput{
		PlacementID:         aggregate.MCPPlacementClaudeGlobal,
		ServerID:            "context7",
		LauncherCommand:     "npx",
		CanonicalProjection: string(canonical),
	})
	contribution, present, err := lockedContract.ManagedAggregateContribution()
	if err != nil || !present {
		t.Fatalf("ManagedAggregateContribution = %#v, %t, %v", contribution, present, err)
	}
	locked, err := lock.NewLockedSection([]lock.LockedSubjectContract{lockedContract}, nil)
	if err != nil {
		t.Fatalf("NewLockedSection returned error: %v", err)
	}
	expected := []lock.LockedSubjectContract{lockedContract}

	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{
		contribution.Contribution().Contract(),
	})
	if err != nil {
		t.Fatalf("NewSelection returned error: %v", err)
	}
	codec, admitted := testAggregateCodecs().Lookup(selection.CodecContractID())
	if !admitted {
		t.Fatalf("codec %q is not admitted", selection.CodecContractID())
	}

	before := aggregate.AbsentDocument()
	fileMode := os.FileMode(0)
	desired := []aggregate.SubjectContribution{contribution}
	var states []durable.ManagedAggregateState
	currentState := durable.EmptySnapshot()
	if removing {
		existing, mergeErr := mergeMCPPlacementCanonicalEntry(
			t,
			aggregate.MCPPlacementClaudeGlobal,
			nil,
			"context7",
			canonical,
		)
		if mergeErr != nil {
			t.Fatalf("MergeCanonicalEntry returned error: %v", mergeErr)
		}
		fixture.writeMCPConfig(t, existing)
		before = aggregate.ExistingDocument(existing)
		fileMode = aggregate.DocumentFileMode
		desired = nil
		expected = nil
		locked, err = lock.NewLockedSection(nil, nil)
		if err != nil {
			t.Fatalf("empty NewLockedSection returned error: %v", err)
		}

		managedState, stateErr := durable.NewManagedAggregateState(
			contribution.SubjectID(),
			contribution.Contribution(),
		)
		if stateErr != nil {
			t.Fatalf("NewManagedAggregateState returned error: %v", stateErr)
		}
		states = []durable.ManagedAggregateState{managedState}
		currentState, stateErr = durable.NewSnapshot(durable.SnapshotInput{
			ManagedAggregates: states,
		})
		if stateErr != nil {
			t.Fatalf("NewSnapshot returned error: %v", stateErr)
		}
		fixture.writeStatefile(t, currentState)
	}

	snapshot, failure := codec.Read(before, selection)
	if failure != nil {
		t.Fatalf("codec Read returned failure: %v", failure)
	}
	evidence, err := observe.NewAggregateEvidence(before, snapshot, fileMode)
	if err != nil {
		t.Fatalf("NewAggregateEvidence returned error: %v", err)
	}
	statefileKey, err := mutation.CanonicalDirectoryEntryKey(fixture.paths.StatefilePath)
	if err != nil {
		t.Fatalf("canonicalize statefile authority: %v", err)
	}
	owner, err := stateauthority.New(
		mustObservedPathAuthority(t, statefileKey),
		filepath.Join(fixture.root, "daem.toml"),
	)
	if err != nil {
		t.Fatalf("stateauthority.New returned error: %v", err)
	}
	registry := ownership.EmptyRegistry()
	pathObservation, err := mutation.ObserveDirectoryEntryAuthority(fixture.hostConfigPath)
	if err != nil {
		t.Fatalf("observe aggregate destination: %v", err)
	}
	address := contribution.Contribution().Address()
	if removing {
		exact, present := pathObservation.Exact()
		if !present {
			t.Fatal("removal fixture cannot start from provisional path authority")
		}
		managedAddress, addressErr := ownership.NewManagedAddress(exact, address.Footprint())
		if addressErr != nil {
			t.Fatalf("NewManagedAddress returned error: %v", addressErr)
		}
		active, claimErr := ownership.NewActiveClaim(managedAddress, owner)
		if claimErr != nil {
			t.Fatalf("NewActiveClaim returned error: %v", claimErr)
		}
		claimValue, _ := ownership.PresentClaim(active)
		store, storeErr := ownershipstore.New(fixture.paths.OwnershipRegistryPath)
		if storeErr != nil {
			t.Fatalf("ownership store New returned error: %v", storeErr)
		}
		if _, storeErr := store.Apply(
			context.Background(),
			managedAddress,
			ownership.NoClaim(),
			claimValue,
			mustObservedPathReference(t, fixture.paths.StatefilePath),
			mustObservedPathReference(t, fixture.hostConfigPath),
		); storeErr != nil {
			t.Fatalf("seed ownership registry returned error: %v", storeErr)
		}
		registry, err = store.Load(t.Context())
		if err != nil {
			t.Fatal(err)
		}
	}
	var settings observe.ControlFacts
	_, err = ownershipobserve.ObserveSetting(&settings, observe.SettingLookup{
		Owner: owner, Registry: registry, Location: pathObservation, Document: address.Document(), Unit: address.Footprint(), RegistrationRequired: removing,
	})
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := (aggregatefixture.Plan{
		DocumentBinding: reconcileprojection.DocumentBinding{
			Locked:          locked,
			Expected:        expected,
			Desired:         desired,
			States:          states,
			SelectedTargets: testSelectedTargets(t, target.TargetClaudeCode),
			Settings:        setting.NewControl(owner, settings),
			Codecs:          testAggregateCodecs(),
		},
		Evidence: []observe.AggregateEvidence{evidence},
	}).Assess()
	if err != nil {
		t.Fatalf("assess document: %v", err)
	}
	effects, err := effectpreparation.AggregateEffects(decisions)
	if err != nil {
		t.Fatalf("AggregateEffects returned error: %v", err)
	}
	return fixture, ApplyInput{
		Paths:                   fixture.paths,
		Resolver:                destinationResolver(fixture.paths),
		AggregateEffects:        effects,
		CurrentState:            currentState,
		Owner:                   owner,
		OwnerReference:          mustObservedPathReference(t, fixture.paths.StatefilePath),
		ClaimChecks:             settings.ClaimChecks,
		Codecs:                  testAggregateCodecs(),
		OwnershipRegistryBinder: testOwnershipRegistryBinder(),
		StateCodec:              testStateCodec(), StatefileCodec: testPhysicalStateCodec(),
		Filesystem: testFilesystem(),
	}
}

func requireOnlyOwnershipClaim(t *testing.T, path string) ownership.Claim {
	t.Helper()
	store, err := ownershipstore.New(path)
	if err != nil {
		t.Fatalf("ownership store New returned error: %v", err)
	}
	registry, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("ownership store Load returned error: %v", err)
	}
	claims := registry.Claims()
	if len(claims) != 1 {
		t.Fatalf("ownership claims = %#v, want one", claims)
	}
	return claims[0]
}

func assertOwnershipRegistryClaimCount(t *testing.T, path string, want int) {
	t.Helper()
	store, err := ownershipstore.New(path)
	if err != nil {
		t.Fatalf("ownership store New returned error: %v", err)
	}
	registry, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("ownership store Load returned error: %v", err)
	}
	if claims := registry.Claims(); len(claims) != want {
		t.Fatalf("ownership claims = %#v, want count %d", claims, want)
	}
}

func assertNoActiveRecoveryOperation(t *testing.T, recoveryDir string) {
	t.Helper()
	entries, err := os.ReadDir(recoveryDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read recovery directory returned error: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("recovery entries = %#v, want none", entries)
	}
}
