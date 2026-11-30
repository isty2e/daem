package apply

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observeclaudeplugin "github.com/isty2e/daem/internal/assurance/observe/claudeplugin"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/mutation"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

func TestExecuteRetiresAlreadyAbsentCarrierClaim(t *testing.T) {
	for _, provenance := range []durablecarrier.ClaimProvenance{
		durablecarrier.ClaimProvenanceInstalledObserved,
		durablecarrier.ClaimProvenanceExplicitlyAdoptedObserved,
	} {
		t.Run(string(provenance), func(t *testing.T) {
			for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
				t.Run(string(scope), func(t *testing.T) {
					root, manifestPath, lockfilePath, missing, previous, _ := writeApplyClaudePluginCarrierCommandFixtureForScope(t, scope)
					writeApplyLockfile(t, lockfilePath, lock.File{Version: lock.CurrentVersion})
					claim := seedApplyCarrierClaimWithProvenance(
						t,
						root,
						manifestPath,
						previous,
						scope,
						provenance,
					)

					prepared, err := PlanWrite(context.Background(), CommandInput{
						ManifestPath:         manifestPath,
						LockfilePath:         lockfilePath,
						TargetValues:         []string{"claude-code"},
						RelationObservations: &missing,
					})
					if err != nil {
						t.Fatalf("PlanWrite: %v", err)
					}
					absences := prepared.Reconciliation.CarrierAbsences()
					if len(absences) != 1 ||
						absences[0].Decision() != carrierabsence.DecisionRetireAlreadyAbsent ||
						!absences[0].Claim().ExactEqual(claim) {
						t.Fatalf("carrier absences = %#v, want exact state-only retirement", absences)
					}
					facts, err := applyCarrierScheduleFacts(absences)
					if err != nil {
						t.Fatalf("applyCarrierScheduleFacts: %v", err)
					}
					if len(facts) != 1 || facts[0].mode != applyCarrierScheduleNoOp {
						t.Fatalf("carrier schedule facts = %#v, want one state-only no-op", facts)
					}

					result, err := ExecuteWithOptions(context.Background(), prepared, ExecuteOptions{
						PlanWasDisclosed: true,
					})
					if err != nil {
						t.Fatalf("ExecuteWithOptions: %v", err)
					}
					if result.ActionCount != 1 {
						t.Fatalf("ActionCount = %d, want one claim retirement", result.ActionCount)
					}
					assertApplyCarrierClaimAbsent(t, root, manifestPath, claim)

					retry, err := PlanWrite(context.Background(), CommandInput{
						ManifestPath:         manifestPath,
						LockfilePath:         lockfilePath,
						RelationObservations: &observerelation.Batch{},
					})
					if err != nil {
						t.Fatalf("retry PlanWrite: %v", err)
					}
					if len(retry.Reconciliation.CarrierAbsences()) != 0 {
						t.Fatalf(
							"retry carrier absences = %#v, want no action after exact retirement",
							retry.Reconciliation.CarrierAbsences(),
						)
					}
					retryResult, err := ExecuteWithOptions(context.Background(), retry, ExecuteOptions{
						PlanWasDisclosed: true,
					})
					if err != nil {
						t.Fatalf("retry ExecuteWithOptions: %v", err)
					}
					if retryResult.ActionCount != 0 {
						t.Fatalf("retry ActionCount = %d, want no-op", retryResult.ActionCount)
					}
				})
			}
		})
	}
}

func TestPlanWritePlansPresentClaudeCarrierRemovalRoute(t *testing.T) {
	root, manifestPath, lockfilePath, _, previous, relation := writeApplyClaudePluginCarrierCommandFixtureForScope(t, target.ScopeProject)
	writeApplyLockfile(t, lockfilePath, lock.File{Version: lock.CurrentVersion})
	claim := seedApplyCarrierClaim(t, root, manifestPath, previous, target.ScopeProject)
	present := applyClaudeObservationBatch(t, previous, relation, applyClaudePluginCarrierInventory(
		t,
		observeclaudeplugin.InventorySpec{
			Availability: observerelation.InventorySupported,
			Freshness:    observerelation.EvidenceFresh,
			Rows: []observeclaudeplugin.Row{
				applyClaudePluginCarrierManagedRowWithScope(
					t,
					"context7@market",
					string(relation.ExpectedRelation().ManagedInstanceKey()),
					observeclaudeplugin.HostScopeProject,
				),
			},
		},
	))

	prepared, err := PlanWrite(context.Background(), CommandInput{
		ManifestPath:         manifestPath,
		LockfilePath:         lockfilePath,
		TargetValues:         []string{"claude-code"},
		RelationObservations: &present,
	})
	if err != nil {
		t.Fatalf("PlanWrite: %v", err)
	}
	absences := prepared.Reconciliation.CarrierAbsences()
	if len(absences) != 1 ||
		absences[0].Decision() != carrierabsence.DecisionRemove ||
		!absences[0].Claim().ExactEqual(claim) {
		t.Fatalf("carrier absences = %#v, want exact Claude removal route", absences)
	}
	assertApplyCarrierClaimPresent(t, root, manifestPath, claim)
}

func seedApplyCarrierClaim(
	t *testing.T,
	root string,
	manifestPath string,
	previous lock.File,
	scope target.Scope,
) durablecarrier.ManagedCarrierClaim {
	t.Helper()
	return seedApplyCarrierClaimWithProvenance(
		t,
		root,
		manifestPath,
		previous,
		scope,
		durablecarrier.ClaimProvenanceInstalledObserved,
	)
}

func seedApplyCarrierClaimWithProvenance(
	t *testing.T,
	root string,
	manifestPath string,
	previous lock.File,
	scope target.Scope,
	provenance durablecarrier.ClaimProvenance,
) durablecarrier.ManagedCarrierClaim {
	t.Helper()
	paths, err := daempaths.Resolve(manifestPath)
	if err != nil {
		t.Fatalf("resolve daem paths: %v", err)
	}
	statefileKey, err := mutation.CanonicalDirectoryEntryKey(paths.StatefilePath)
	if err != nil {
		t.Fatalf("canonicalize statefile key: %v", err)
	}
	owner, err := stateauthority.New(mustObservedPathAuthority(t, statefileKey), manifestPath)
	if err != nil {
		t.Fatalf("stateauthority.New: %v", err)
	}
	record := previous.Locked.Subjects()[0]
	identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(record)
	if err != nil || !admitted {
		t.Fatalf("ManagedCarrierIdentityFromLockedRecord = (%#v, %t, %v)", identity, admitted, err)
	}
	request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
	if err != nil {
		t.Fatalf("DelegatedOperationRequest: %v", err)
	}
	claim, err := durablecarrier.NewManagedCarrierClaim(
		owner,
		identity,
		request,
		provenance,
	)
	if err != nil {
		t.Fatalf("NewManagedCarrierClaim: %v", err)
	}
	switch scope {
	case target.ScopeProject:
		writeApplyStatefile(t, paths.StatefilePath, applyStateSnapshot(t, durable.SnapshotInput{
			ManagedCarrierClaims: []durablecarrier.ManagedCarrierClaim{claim},
		}))
	case target.ScopeGlobal:
		store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
		if err != nil {
			t.Fatalf("open carrier claim registry: %v", err)
		}
		if _, err := store.Upsert(context.Background(), claim, mustObservedPathReference(t, claim.Owner().StatefileKey())); err != nil {
			t.Fatalf("seed global carrier claim: %v", err)
		}
	default:
		t.Fatalf("unsupported test scope %q", scope)
	}
	return claim
}

func assertApplyCarrierClaimAbsent(
	t *testing.T,
	root string,
	manifestPath string,
	claim durablecarrier.ManagedCarrierClaim,
) {
	t.Helper()
	paths, err := daempaths.Resolve(manifestPath)
	if err != nil {
		t.Fatalf("resolve daem paths below %q: %v", root, err)
	}
	switch claim.Identity().Scope() {
	case target.ScopeProject:
		state, err := statefile.LoadOptional(context.Background(), paths.StatefilePath)
		if err != nil {
			t.Fatalf("load project statefile: %v", err)
		}
		if len(state.ManagedCarrierClaims()) != 0 {
			t.Fatalf("project carrier claims = %#v, want none", state.ManagedCarrierClaims())
		}
	case target.ScopeGlobal:
		store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
		if err != nil {
			t.Fatalf("open carrier claim registry: %v", err)
		}
		registry, err := store.Load(context.Background())
		if err != nil {
			t.Fatalf("load carrier claim registry: %v", err)
		}
		if len(registry.Claims()) != 0 {
			t.Fatalf("global carrier claims = %#v, want none", registry.Claims())
		}
	}
}

func assertApplyCarrierClaimPresent(
	t *testing.T,
	root string,
	manifestPath string,
	claim durablecarrier.ManagedCarrierClaim,
) {
	t.Helper()
	paths, err := daempaths.Resolve(manifestPath)
	if err != nil {
		t.Fatalf("resolve daem paths below %q: %v", root, err)
	}
	state, err := statefile.LoadOptional(context.Background(), paths.StatefilePath)
	if err != nil {
		t.Fatalf("load project statefile: %v", err)
	}
	claims := state.ManagedCarrierClaims()
	if len(claims) != 1 || !claims[0].ExactEqual(claim) {
		t.Fatalf("project carrier claims = %#v, want exact retained claim", claims)
	}
}

func TestStateOnlyCarrierClaimRetirementsRejectsInvalidAction(t *testing.T) {
	_, _, err := stateOnlyCarrierClaimRetirements([]carrierabsence.Action{{}})
	if err == nil {
		t.Fatal("stateOnlyCarrierClaimRetirements accepted a zero action")
	}
}

func TestCommitGlobalCarrierRetirementsRejectsAbsentExactClaim(t *testing.T) {
	root := t.TempDir()
	registryPath := filepath.Join(root, "carrier-claims.json")
	claims := []durablecarrier.ManagedCarrierClaim{{}}
	plan, err := newGlobalCarrierBatchSettlementPlan(
		globalCarrierSettlementRetirement,
		registryPath,
		durablecarrier.EmptyGlobalCarrierClaims(),
		claims,
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, count, err := commitGlobalCarrierRetirements(
		context.Background(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		durablecarrier.EmptyGlobalCarrierClaims(),
		claims,
		plan,
		testGlobalCarrierSettlementOptions(t, applyTestPaths(t, root)),
	)
	if err == nil || count != 0 || !registry.Equal(durablecarrier.EmptyGlobalCarrierClaims()) {
		t.Fatalf("commitGlobalCarrierRetirements = (%#v, %d, %v), want validation failure", registry, count, err)
	}
}

func TestPostApplySettlementStopsAtGlobalCarrierRetirementFailure(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	concurrentClaim := newWorkflowFixture(t, target.ScopeGlobal).claim
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := store.Upsert(t.Context(), claim, mustObservedPathReference(t, claim.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	durableCurrent, err := store.Upsert(t.Context(), concurrentClaim, mustObservedPathReference(t, concurrentClaim.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	options := testGlobalCarrierSettlementOptions(t, paths)
	options.markExecutionAttempted = func() { attempts++ }
	result, err := runAfterCarrierClaimRetirements(
		t.Context(),
		paths,
		lock.File{},
		targetselection.Selection{},
		execute.ApplyResult{},
		stateauthority.Authority{},
		confirmed,
		[]durablecarrier.ManagedCarrierClaim{claim},
		[]durablecarrier.ManagedCarrierClaim{claim},
		reconcile.Result{},
		observerelation.Batch{},
		options,
	)
	if err == nil || !strings.Contains(err.Error(), "changed since confirmed observation") {
		t.Fatalf("post-Apply settlement error = %v, want stale global-retirement basis", err)
	}
	if attempts != 1 {
		t.Fatalf("registry attempts = %d, want retirement only", attempts)
	}
	if !result.GlobalCarrierClaims.Equal(confirmed) {
		t.Fatalf(
			"failed result global claims = %#v, want confirmed baseline %#v",
			result.GlobalCarrierClaims.Claims(),
			confirmed.Claims(),
		)
	}
	current, loadErr := store.Load(t.Context())
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if !current.Equal(durableCurrent) {
		t.Fatalf(
			"global claims after failed retirement = %#v, want unchanged %#v",
			current.Claims(),
			durableCurrent.Claims(),
		)
	}
}

func TestPostApplyCarrierRemovalRejectsStaleGlobalRegistryWithoutLosingBaseline(t *testing.T) {
	fixture := newWorkflowFixture(t, target.ScopeGlobal)
	concurrentClaim := newWorkflowFixture(t, target.ScopeGlobal).claim
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data"))
	paths, err := daempaths.Resolve(filepath.Join(fixture.root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	durableCurrent, err := store.UpsertAll(
		t.Context(),
		[]durablecarrier.ManagedCarrierClaim{fixture.claim, concurrentClaim},
		mustObservedPathReference(t, fixture.claim.Owner().StatefileKey()),
		mustObservedPathReference(t, concurrentClaim.Owner().StatefileKey()),
	)
	if err != nil {
		t.Fatal(err)
	}
	reconciliation, err := reconcile.NewResult(reconcile.ResultInput{
		Context:         reconcile.ContextApply,
		CarrierAbsences: []carrierabsence.Action{fixture.action},
	})
	if err != nil {
		t.Fatal(err)
	}
	input := fixture.input(t)
	continuation := scheduledCarrierRemovalTestPlan(t, []carrierabsence.Action{fixture.action})
	result, err := runAfterCarrierClaimRetirements(
		t.Context(),
		paths,
		lock.File{},
		targetselection.Selection{},
		execute.ApplyResult{StatePath: fixture.statePath, State: fixture.current},
		stateauthority.Authority{},
		fixture.globalClaims,
		nil,
		nil,
		reconciliation,
		observerelation.Batch{},
		runOptions{
			physicalStateCodec:        input.StatefileCodec,
			HostRouteExecutor:         input.Executor,
			CarrierRemovalAdapter:     input.Adapter,
			CarrierRemovalObserver:    input.Observer,
			validateBeforeEffects:     input.ValidateBeforeEffects,
			validateStateDir:          fixture.validateStateDir,
			reserveStatefileAuthority: input.ReserveStatefileAuthority,
			projectRoot:               input.ProjectRoot,
			preparedContinuation:      continuation,
			currentContinuation:       continuation,
			requireContinuation:       true,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "changed since confirmed observation") {
		t.Fatalf("post-Apply carrier removal error = %v, want stale global registry", err)
	}
	if !result.GlobalCarrierClaims.Equal(fixture.globalClaims) {
		t.Fatalf(
			"failed result global claims = %#v, want confirmed baseline %#v",
			result.GlobalCarrierClaims.Claims(),
			fixture.globalClaims.Claims(),
		)
	}
	if len(result.HostRouteAttempts) != 1 {
		t.Fatalf("host route attempts = %#v, want one completed removal attempt", result.HostRouteAttempts)
	}
	current, loadErr := store.Load(t.Context())
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if !current.Equal(durableCurrent) {
		t.Fatalf(
			"global claims after failed removal = %#v, want unchanged %#v",
			current.Claims(),
			durableCurrent.Claims(),
		)
	}
}

func TestPostApplySettlementRetiresBeforeFinalGlobalAdoption(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	claim := newWorkflowFixture(t, target.ScopeGlobal).claim
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.Upsert(t.Context(), claim, mustObservedPathReference(t, claim.Owner().StatefileKey()))
	if err != nil {
		t.Fatal(err)
	}
	options := testGlobalCarrierSettlementOptions(t, paths)
	options.ownerReferences = append(options.ownerReferences, mustObservedPathReference(t, claim.Owner().StatefileKey()))
	result, err := runAfterCarrierClaimRetirements(
		t.Context(),
		paths,
		lock.File{},
		targetselection.Selection{},
		execute.ApplyResult{StatePath: paths.StatefilePath},
		stateauthority.Authority{},
		current,
		[]durablecarrier.ManagedCarrierClaim{claim},
		[]durablecarrier.ManagedCarrierClaim{claim},
		reconcile.Result{},
		observerelation.Batch{},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.ActionCount != 2 {
		t.Fatalf("ActionCount = %d, want one retirement and one adoption", result.ActionCount)
	}
	if claims := result.GlobalCarrierClaims.Claims(); len(claims) != 1 || !claims[0].ExactEqual(claim) {
		t.Fatalf("final global claims = %#v, want retired claim readopted last", claims)
	}
}

func TestCommitGlobalCarrierRetirementsCommitsOneExactStateOnlyBatch(t *testing.T) {
	root := t.TempDir()
	registryPath := filepath.Join(root, "carrier-claims.json")
	store, err := carrierclaimstore.New(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	first := newWorkflowFixture(t, target.ScopeGlobal).claim
	second := newWorkflowFixture(t, target.ScopeGlobal).claim
	current, err := store.UpsertAll(
		t.Context(),
		[]durablecarrier.ManagedCarrierClaim{second, first},
		mustObservedPathReference(t, first.Owner().StatefileKey()),
		mustObservedPathReference(t, second.Owner().StatefileKey()),
	)
	if err != nil {
		t.Fatal(err)
	}

	next, count, err := commitGlobalCarrierRetirements(
		t.Context(),
		daempaths.Paths{CarrierClaimRegistryPath: registryPath},
		current,
		[]durablecarrier.ManagedCarrierClaim{first, second},
		func() globalCarrierSettlementPlan {
			plan, planErr := newGlobalCarrierBatchSettlementPlan(
				globalCarrierSettlementRetirement,
				registryPath,
				current,
				[]durablecarrier.ManagedCarrierClaim{first, second},
			)
			if planErr != nil {
				t.Fatal(planErr)
			}
			return plan
		}(),
		testGlobalCarrierSettlementOptions(t, applyTestPaths(t, root)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || len(next.Claims()) != 0 {
		t.Fatalf("batch retirement = (%#v, count=%d), want empty registry and count 2", next, count)
	}
	loaded, err := store.Load(t.Context())
	if err != nil || !loaded.Equal(next) {
		t.Fatalf("loaded registry = (%#v, %v), want exact batch successor", loaded, err)
	}
}
