package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observeclaudeplugin "github.com/isty2e/daem/internal/assurance/observe/claudeplugin"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func TestFinalRouteBindingRejectsSemanticChangeWithSameOrderingIdentity(t *testing.T) {
	record, subject := applyClaudePluginCarrierContractWithDeclarationID(
		t,
		target.ScopeGlobal,
		"semantic-binding",
	)
	current := applyClaudePluginCarrierActionForSubject(
		t,
		record,
		subject,
		observeclaudeplugin.InventorySpec{
			Availability: observerelation.InventorySupported,
			Freshness:    observerelation.EvidenceFresh,
			Rows: []observeclaudeplugin.Row{
				applyClaudePluginCarrierManagedRowWithScope(
					t,
					"context7@market",
					string(subject.ExpectedRelation().ManagedInstanceKey()),
					observeclaudeplugin.HostScopeUser,
				),
			},
		},
	)
	changed := applyClaudePluginCarrierActionForSubject(
		t,
		record,
		subject,
		observeclaudeplugin.InventorySpec{
			Availability: observerelation.InventorySupported,
			Freshness:    observerelation.EvidenceFresh,
		},
	)
	if current.Compare(changed) != 0 || current.Kind() == changed.Kind() {
		t.Fatalf("test actions do not share ordering identity with distinct semantics: %#v / %#v", current, changed)
	}
	plan := func(action reconcile.RelationAction) applyContinuationPlan {
		return compileTestApplyContinuationPlan(t, applyScheduleInput{finalRoutes: []applyRouteScheduleFact{{
			ref: "apply/final/route/0", action: action,
		}}}, false)
	}
	if err := bindApplyFinalRoutePlans(plan(current), plan(changed)); err == nil {
		t.Fatal("final route binding ignored a change in action semantics")
	}
}

func TestCommitGlobalCarrierRetirementsRejectsBeforeRegistryConstruction(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	current, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{claim})
	if err != nil {
		t.Fatal(err)
	}
	registryPath := filepath.Join(t.TempDir(), "missing", "carrier-claims.json")
	refusal := errors.New("injected pre-registry refusal")
	attempted := false
	next, count, err := commitGlobalCarrierRetirements(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		current,
		[]durablecarrier.ManagedCarrierClaim{claim},
		runOptions{
			validateBeforeEffects: func(context.Context, mutation.PhysicalAuthoritySet) error {
				return refusal
			},
			validateStateDir:        func(context.Context) error { return nil },
			acceptVisibilityChanges: func(context.Context) error { return nil },
			markExecutionAttempted:  func() { attempted = true },
		},
	)
	if !errors.Is(err, refusal) {
		t.Fatalf("retirement error = %v, want pre-registry refusal", err)
	}
	if attempted {
		t.Fatal("registry construction or persistence was attempted before admission")
	}
	if count != 0 || !next.Equal(current) {
		t.Fatalf("retirement result = (%#v, %d), want unchanged current claims", next.Claims(), count)
	}
}

func TestCommitGlobalCarrierAdoptionsRejectsCancellationBeforeRegistryConstruction(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	registryPath := filepath.Join(t.TempDir(), "missing", "carrier-claims.json")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	attempted := false
	next, count, err := commitGlobalCarrierAdoptions(
		ctx,
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		durablecarrier.EmptyGlobalCarrierClaims(),
		[]durablecarrier.ManagedCarrierClaim{claim},
		runOptions{
			validateBeforeEffects:   func(context.Context, mutation.PhysicalAuthoritySet) error { return nil },
			validateStateDir:        func(context.Context) error { return nil },
			acceptVisibilityChanges: func(context.Context) error { return nil },
			markExecutionAttempted:  func() { attempted = true },
		},
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("adoption error = %v, want context cancellation", err)
	}
	if attempted {
		t.Fatal("registry construction or persistence was attempted after cancellation")
	}
	if count != 0 || len(next.Claims()) != 0 {
		t.Fatalf("adoption result = (%#v, %d), want unchanged empty claims", next.Claims(), count)
	}
}

func TestCommitGlobalCarrierRetirementsPreservesSuccessorAfterPostCommitDrift(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	registryPath := filepath.Join(t.TempDir(), "carrier-claims.json")
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.Upsert(t.Context(), claim, mustObservedPathReference(t, claim.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	drift := errors.New("injected post-registry StateDir drift")
	next, count, err := commitGlobalCarrierRetirements(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		current,
		[]durablecarrier.ManagedCarrierClaim{claim},
		runOptions{
			validateBeforeEffects:   func(context.Context, mutation.PhysicalAuthoritySet) error { return nil },
			validateStateDir:        func(context.Context) error { return drift },
			acceptVisibilityChanges: func(context.Context) error { return nil },
		},
	)
	if !errors.Is(err, drift) {
		t.Fatalf("retirement error = %v, want post-registry drift", err)
	}
	if count != 1 || len(next.Claims()) != 0 {
		t.Fatalf("retirement result = (%#v, %d), want committed empty successor", next.Claims(), count)
	}
	loaded, loadErr := store.Load(t.Context())
	if loadErr != nil || !loaded.Equal(next) {
		t.Fatalf("durable registry = (%#v, %v), want returned successor", loaded.Claims(), loadErr)
	}
}

func TestCommitGlobalCarrierAdoptionsRejectsStaleBaseline(t *testing.T) {
	adopted := newWorkflowFixture(t, target.ScopeGlobal).claim
	concurrent := newWorkflowFixture(t, target.ScopeGlobal).claim
	registryPath := filepath.Join(t.TempDir(), "carrier-claims.json")
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	durableCurrent, err := store.Upsert(t.Context(), concurrent, mustObservedPathReference(t, concurrent.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	baseline := durablecarrier.EmptyGlobalCarrierClaims()
	next, count, err := commitGlobalCarrierAdoptions(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		baseline,
		[]durablecarrier.ManagedCarrierClaim{adopted},
		runOptions{
			validateBeforeEffects:   func(context.Context, mutation.PhysicalAuthoritySet) error { return nil },
			validateStateDir:        func(context.Context) error { return nil },
			acceptVisibilityChanges: func(context.Context) error { return nil },
		},
	)
	if err == nil || !strings.Contains(err.Error(), "changed since confirmed observation") {
		t.Fatalf("adoption error = %v, want stale baseline", err)
	}
	if count != 0 || !next.Equal(baseline) {
		t.Fatalf("adoption result = (%#v, %d), want confirmed baseline", next.Claims(), count)
	}
	loaded, loadErr := store.Load(t.Context())
	if loadErr != nil || !loaded.Equal(durableCurrent) {
		t.Fatalf("durable registry = (%#v, %v), want concurrent state", loaded.Claims(), loadErr)
	}
}

func TestCommitGlobalCarrierAdoptionsPreservesSuccessorAfterPostCommitDrift(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	registryPath := filepath.Join(t.TempDir(), "carrier-claims.json")
	baseline := durablecarrier.EmptyGlobalCarrierClaims()
	drift := errors.New("injected post-registry declaration drift")
	next, count, err := commitGlobalCarrierAdoptions(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		baseline,
		[]durablecarrier.ManagedCarrierClaim{claim},
		runOptions{
			ownerReferences:         []pathauthority.Reference{mustObservedPathReference(t, claim.Owner().StatefileKey())},
			validateBeforeEffects:   func(context.Context, mutation.PhysicalAuthoritySet) error { return nil },
			validateStateDir:        func(context.Context) error { return nil },
			acceptVisibilityChanges: func(context.Context) error { return drift },
		},
	)
	if !errors.Is(err, drift) {
		t.Fatalf("adoption error = %v, want post-registry drift", err)
	}
	if count != 1 || len(next.Claims()) != 1 || !next.Claims()[0].ExactEqual(claim) {
		t.Fatalf("adoption result = (%#v, %d), want committed successor", next.Claims(), count)
	}
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, loadErr := store.Load(t.Context())
	if loadErr != nil || !loaded.Equal(next) {
		t.Fatalf("durable registry = (%#v, %v), want returned successor", loaded.Claims(), loadErr)
	}
}

func TestGlobalCarrierAdoptionValidatesBeforeAndAfterPersistence(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	registryPath := filepath.Join(t.TempDir(), "carrier-claims.json")
	var order []string
	next, count, err := commitGlobalCarrierAdoptions(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		durablecarrier.EmptyGlobalCarrierClaims(),
		[]durablecarrier.ManagedCarrierClaim{claim},
		runOptions{
			ownerReferences: []pathauthority.Reference{mustObservedPathReference(t, claim.Owner().StatefileKey())},
			validateBeforeEffects: func(context.Context, mutation.PhysicalAuthoritySet) error {
				order = append(order, "pre-registry")
				return nil
			},
			validateStateDir: func(context.Context) error {
				order = append(order, "post-registry-state-dir")
				return nil
			},
			acceptVisibilityChanges: func(context.Context) error {
				order = append(order, "post-registry-accept")
				return nil
			},
			markExecutionAttempted: func() {
				order = append(order, "registry-persistence")
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{
		"pre-registry",
		"registry-persistence",
		"post-registry-state-dir",
		"post-registry-accept",
	}
	if strings.Join(order, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("settlement order = %v, want %v", order, wantOrder)
	}
	if count != 1 || len(next.Claims()) != 1 || !next.Claims()[0].ExactEqual(claim) {
		t.Fatalf("adoption result = (%#v, %d), want one adopted claim", next.Claims(), count)
	}
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context())
	if err != nil || !loaded.Equal(next) {
		t.Fatalf("durable registry = (%#v, %v), want returned successor", loaded.Claims(), err)
	}
}

func interruptedGlobalPromotions(t *testing.T) (daempaths.Paths, stateauthority.Authority, durable.Snapshot, runOptions) {
	t.Helper()
	root := t.TempDir()
	paths := isolatedApplyTestPaths(t, root)
	statefileKey, err := mutation.CanonicalDirectoryEntryKey(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(mustObservedPathAuthority(t, statefileKey), paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	actions := []reconcile.RelationAction{
		interruptedGlobalPromotionAction(t, "alpha"),
		interruptedGlobalPromotionAction(t, "beta"),
	}
	pending := make([]durablecarrier.PendingCarrierInstall, 0, len(actions))
	for _, action := range actions {
		fact, pendingErr := durablecarrier.NewPendingCarrierInstall(
			owner,
			action.CarrierIdentity(),
			action.RouteRequest(),
		)
		if pendingErr != nil {
			t.Fatal(pendingErr)
		}
		pending = append(pending, fact)
	}
	current, err := durable.NewSnapshot(durable.SnapshotInput{PendingCarrierInstalls: pending})
	if err != nil {
		t.Fatal(err)
	}
	writeApplyStatefile(t, paths.StatefilePath, current)
	routes := make([]applyRouteScheduleFact, 0, len(actions))
	for index, action := range actions {
		routes = append(routes, applyRouteScheduleFact{
			ref:    fmt.Sprintf("apply/final/route/%d", index),
			action: action,
			work: operationplan.RouteWork{
				Global:    true,
				Promotion: true,
			},
		})
	}
	plan := compileTestApplyContinuationPlan(
		t,
		applyScheduleInput{finalRoutes: routes},
		false,
	)
	options := testRunOptions(t, paths, plan, runOptions{acceptVisibilityChanges: func(context.Context) error { return nil }})
	options.ownerReferences = append(options.ownerReferences, mustObservedPathReference(t, paths.StatefilePath))
	return paths, owner, current, options
}

func TestInterruptedGlobalPromotionRequiresMatchingPendingInstall(t *testing.T) {
	paths, owner, _, options := interruptedGlobalPromotions(t)
	current := durable.EmptySnapshot()
	writeApplyStatefile(t, paths.StatefilePath, current)
	options.markExecutionAttempted = func() { t.Fatal("attempted a write without a matching pending install") }
	state, registry, records, err := runHostRoutesAndPersistAttemptRecords(
		t.Context(), paths, current, owner, durablecarrier.EmptyGlobalCarrierClaims(), options,
	)
	if err == nil || !state.Equal(current) || len(registry.Claims()) != 0 || len(records) != 0 {
		t.Fatalf("missing pending install: state=%v claims=%v records=%v error=%v", state, registry.Claims(), records, err)
	}
}

func TestCommitInterruptedGlobalCarrierClaimsSettlesMultiplePromotions(t *testing.T) {
	paths, owner, current, options := interruptedGlobalPromotions(t)
	nextState, nextRegistry, records, err := runHostRoutesAndPersistAttemptRecords(
		t.Context(),
		paths,
		current,
		owner,
		durablecarrier.EmptyGlobalCarrierClaims(),
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("promotion host-route records = %#v, want none", records)
	}
	if len(nextState.PendingCarrierInstalls()) != 0 || len(nextRegistry.Claims()) != 2 {
		t.Fatalf(
			"settled state = pending %#v registry %#v, want no pending and two claims",
			nextState.PendingCarrierInstalls(),
			nextRegistry.Claims(),
		)
	}
	loadedState := loadApplyStatefile(t, paths.StatefilePath)
	if !loadedState.Equal(nextState) {
		t.Fatalf("durable state = %#v, want %#v", loadedState, nextState)
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	loadedRegistry, err := store.Load(t.Context())
	if err != nil || !loadedRegistry.Equal(nextRegistry) {
		t.Fatalf("durable registry = (%#v, %v), want %#v", loadedRegistry.Claims(), err, nextRegistry.Claims())
	}
}

func interruptedGlobalPromotionAction(t *testing.T, declarationID string) reconcile.RelationAction {
	t.Helper()
	record, subject := applyClaudePluginCarrierContractWithDeclarationID(
		t,
		target.ScopeGlobal,
		declarationID,
	)
	action := applyClaudePluginCarrierActionForSubject(
		t,
		record,
		subject,
		observeclaudeplugin.InventorySpec{
			Availability: observerelation.InventorySupported,
			Freshness:    observerelation.EvidenceFresh,
			Rows: []observeclaudeplugin.Row{
				applyClaudePluginCarrierManagedRowWithScope(
					t,
					"context7@market",
					string(subject.ExpectedRelation().ManagedInstanceKey()),
					observeclaudeplugin.HostScopeUser,
				),
			},
		},
	)
	if action.Kind() != reconcile.ActionNoOp {
		t.Fatalf("promotion action = %#v, want exact no-op", action)
	}
	if _, present := action.Correlation(); !present {
		t.Fatal("promotion action has no exact correlation")
	}
	return action
}

func TestInterruptedGlobalPromotionRejectsChangedRegistryBaseline(t *testing.T) {
	paths, owner, current, options := interruptedGlobalPromotions(t)
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	concurrent := newWorkflowFixture(t, target.ScopeGlobal).claim
	committed, err := store.Upsert(t.Context(), concurrent, mustObservedPathReference(t, concurrent.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	options.acceptVisibilityChanges = func(context.Context) error {
		t.Fatal("accepted visibility after failed registry publication")
		return nil
	}
	expected := durablecarrier.EmptyGlobalCarrierClaims()
	state, registry, _, err := runHostRoutesAndPersistAttemptRecords(
		t.Context(), paths, current, owner, expected, options,
	)
	if err == nil || !strings.Contains(err.Error(), "changed since confirmed observation") {
		t.Fatalf("expected stale registry rejection, got %v", err)
	}
	if !state.Equal(current) || !registry.Equal(expected) || !loadApplyStatefile(t, paths.StatefilePath).Equal(current) {
		t.Fatal("stale promotion changed pending state or the confirmed registry")
	}
	if loaded, err := store.Load(t.Context()); err != nil || !loaded.Equal(committed) {
		t.Fatalf("concurrent registry was not preserved: %v", err)
	}
}

func TestInterruptedGlobalPromotionStopsAfterRegistryCommit(t *testing.T) {
	for _, failure := range []string{"registry visibility", "statefile publication", "cancellation"} {
		t.Run(failure, func(t *testing.T) {
			paths, owner, current, options := interruptedGlobalPromotions(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			drift := errors.New("registry visibility changed")
			options.acceptVisibilityChanges = func(context.Context) error {
				switch failure {
				case "registry visibility":
					return drift
				case "statefile publication":
					if err := os.Rename(paths.StatefilePath, paths.StatefilePath+".saved"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(paths.StatefilePath, 0o700); err != nil {
						t.Fatal(err)
					}
				case "cancellation":
					cancel()
				}
				return nil
			}
			next, registry, _, err := runHostRoutesAndPersistAttemptRecords(
				ctx, paths, current, owner, durablecarrier.EmptyGlobalCarrierClaims(), options,
			)
			if err == nil || !next.Equal(current) || len(registry.Claims()) != 1 {
				t.Fatalf("want first registry commit and both installs still pending: claims=%d err=%v", len(registry.Claims()), err)
			}
			if failure == "registry visibility" && !errors.Is(err, drift) || failure == "cancellation" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost promotion failure: %v", err)
			}
			store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := store.Load(t.Context())
			if err != nil || !loaded.Equal(registry) {
				t.Fatalf("returned registry does not match disk: %v", err)
			}
			if failure == "statefile publication" {
				if info, err := os.Stat(paths.StatefilePath); err != nil || !info.IsDir() {
					t.Fatalf("replaced statefile entry was not preserved: %v", err)
				}
			} else if !loadApplyStatefile(t, paths.StatefilePath).Equal(current) {
				t.Fatal("pending installs changed after registry publication stopped")
			}
		})
	}
}

func TestGlobalCarrierClaimsAfterPersistencePreservesPossibleSuccessor(t *testing.T) {
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	successor, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{claim})
	if err != nil {
		t.Fatal(err)
	}
	current := durablecarrier.EmptyGlobalCarrierClaims()
	for _, test := range []struct {
		name string
		kind mutationfs.FailureKind
		want durablecarrier.GlobalCarrierClaims
	}{
		{name: "indeterminate", kind: mutationfs.FailureIndeterminateCommit, want: successor},
		{name: "retained-residue", kind: mutationfs.FailureRetainedResidue, want: successor},
		{name: "uncommitted", kind: mutationfs.FailureUncommitted, want: current},
	} {
		t.Run(test.name, func(t *testing.T) {
			next, gotErr := globalCarrierClaimsAfterPersistence(
				current,
				successor,
				durablecarrier.EmptyGlobalCarrierClaims(),
				globalCarrierSettlementClassifiedError{kind: test.kind},
			)
			if gotErr == nil || !next.Equal(test.want) {
				t.Fatalf(
					"persistence result = (%#v, %v), want %#v and classified error",
					next.Claims(),
					gotErr,
					test.want.Claims(),
				)
			}
		})
	}
}

type globalCarrierSettlementClassifiedError struct {
	kind mutationfs.FailureKind
}

func (failure globalCarrierSettlementClassifiedError) Error() string {
	return "injected classified persistence failure"
}

func (failure globalCarrierSettlementClassifiedError) Kind() mutationfs.FailureKind {
	return failure.kind
}

func TestGlobalCommitUncertaintyIdentifiesOnlyChangedClaims(t *testing.T) {
	changed := newWorkflowFixture(t, target.ScopeGlobal).claim
	retained := newWorkflowFixture(t, target.ScopeGlobal).claim
	populated, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{changed, retained})
	if err != nil {
		t.Fatal(err)
	}
	remaining, _, err := populated.WithoutClaim(changed)
	if err != nil {
		t.Fatal(err)
	}
	options := runOptions{
		validateBeforeEffects:   func(context.Context, mutation.PhysicalAuthoritySet) error { return nil },
		validateStateDir:        func(context.Context) error { t.Fatal("validated after uncertain publication"); return nil },
		acceptVisibilityChanges: func(context.Context) error { t.Fatal("accepted uncertain publication"); return nil },
	}
	for _, retirement := range []bool{false, true} {
		current, successor := remaining, populated
		if retirement {
			current, successor = populated, remaining
		}
		cause := globalCarrierSettlementClassifiedError{kind: mutationfs.FailureIndeterminateCommit}
		next, count, commitErr := settleGlobalCarrierBatch(t.Context(), daempaths.Paths{}, current, []durablecarrier.ManagedCarrierClaim{changed}, options, func() (durablecarrier.GlobalCarrierClaims, int, error) {
			possible, err := globalCarrierClaimsAfterPersistence(current, successor, durablecarrier.EmptyGlobalCarrierClaims(), cause)
			return possible, 0, err
		})
		joined := errors.Join(errors.New("later cleanup"), fmt.Errorf("commit context: %w", commitErr))
		if count != 0 || !next.Equal(successor) || !errors.Is(joined, cause) || !globalCarrierMembershipUnconfirmed(joined, changed) || globalCarrierMembershipUnconfirmed(joined, retained) {
			t.Fatal("global uncertainty lost its exact changed membership or underlying cause")
		}
		kind, classified := mutationfs.FailureKindOf(joined)
		if !classified || kind != mutationfs.FailureIndeterminateCommit {
			t.Fatal("uncertainty wrapper changed failure classification")
		}
		if globalCarrierMembershipUnconfirmed(errors.New("validation after confirmed commit"), changed) {
			t.Fatal("post-commit validation failure made a confirmed claim uncertain")
		}
	}
}
