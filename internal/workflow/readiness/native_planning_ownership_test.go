package readiness

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func nativePlanningKey(t *testing.T, names ...string) output.Footprint {
	t.Helper()
	key, err := output.NewKeyPath(names...)
	if err != nil {
		t.Fatal(err)
	}
	footprint, err := output.NewKeyFootprint(key)
	if err != nil {
		t.Fatal(err)
	}
	return footprint
}

func TestNativeWholeAdoptionRejectsSourceCheckedAgainstAnotherLock(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
	locked := fixture.input.Lockfile
	requireNativePreparationFile(t, fixture.sourcePath, []byte(`{"a":2}`))
	fixture.refreshEpoch(t)
	input := fixture.assessmentInput()
	input.Lockfile = locked
	input.ManageUnmanagedMatches = true
	if plan, err := Assess(t.Context(), input); err == nil || len(plan.Reconciliation.ManagedPaths()) != 0 || len(plan.NativeSources) != 0 {
		t.Fatal("a different source epoch authorized the original locked content")
	}
}

func TestNativeWholeProducerUsesActualBeforeWithoutHostMutation(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, oldKeyDrift := range []bool{false, true} {
			t.Run(string(scope)+map[bool]string{false: "/unchanged", true: "/old-key-drift"}[oldKeyDrift], func(t *testing.T) {
				fixture := newNativePlanningFixture(t, scope, "extension-settings/test.json")
				if oldKeyDrift {
					fixture.original = []byte(`{"a":99,"released":9}`)
					requireNativePreparationFile(t, fixture.hostPath, fixture.original)
					requireNativePreparationFile(t, fixture.sourcePath, fixture.original)
					fixture.refreshEpoch(t)
					fixture.observe(t)
				}
				registryBefore, err := os.ReadFile(fixture.registryPath)
				if err != nil {
					t.Fatal(err)
				}
				plan, file := fixture.adoption(t, true)
				if file.Kind() != reconcile.ManagedPathRecord || len(plan.Reconciliation.Aggregates()) != 0 {
					t.Fatal("actual qualified source did not produce exact Record adoption")
				}
				state, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
					Before: fixture.observation.Before, ManagedPaths: plan.Reconciliation.ManagedPaths(),
					WholeSources: plan.WholeSources, StateCodec: fixture.codec,
				})
				if err != nil || len(state.AfterState().ManagedAggregates()) != 0 || len(state.AfterState().ManagedPaths()) != 1 || len(state.AggregateEffects()) != 0 || len(state.WholeAdoptions()) != 1 || len(state.WholeAdoptions()[0].RetiredKeys()) != 1 {
					t.Fatal("actual Record did not retire only its real keys", err)
				}
				if len(state.ManagedPathEffects()) != 1 || state.ManagedPathEffects()[0].Kind() != reconcile.ManagedPathRecord {
					t.Fatal("adoption became a content replacement or removal")
				}
				hostAfter, hostErr := os.ReadFile(fixture.hostPath)
				registryAfter, registryErr := os.ReadFile(fixture.registryPath)
				if hostErr != nil || registryErr != nil || !bytes.Equal(hostAfter, fixture.original) || !bytes.Equal(registryBefore, registryAfter) {
					t.Fatal("read-only adoption changed the file or registry")
				}
			})
		}
	}
}

func TestNativeWholeProducerRefusesForcedAdoptionAndLaterBlockers(t *testing.T) {
	for _, fault := range []string{"no consent", "different bytes", "missing file", "foreign later", "reserved later"} {
		t.Run(fault, func(t *testing.T) {
			fixture := newNativePlanningFixture(t, target.ScopeGlobal, "extension-settings/test.json")
			switch fault {
			case "different bytes":
				requireNativePreparationFile(t, fixture.hostPath, []byte("{ \"released\":9, \"a\":1 }"))
				fixture.observe(t)
			case "missing file":
				if err := os.Remove(fixture.hostPath); err != nil {
					t.Fatal(err)
				}
				fixture.observe(t)
			case "foreign later", "reserved later":
				claim := fixture.foreignClaim(t, fault == "reserved later")
				fixture.persistBefore(t, fixture.observation.Before, []ownership.Claim{claim})
				projection, err := fixture.input.Documents.Evidence().Ownership(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				whole, err := projection.Document(t.Context(), fixture.observation.Aliases[0])
				if err != nil || len(whole.CurrentClaims()) != 2 || !whole.CurrentClaims()[0].OwnedBy(fixture.observation.Owner) || whole.CurrentClaims()[1].OwnedBy(fixture.observation.Owner) {
					t.Fatal("fixture did not put the allowed own claim before the blocker", err)
				}
			}
			plan, file := fixture.adoption(t, fault != "no consent")
			keys := plan.Reconciliation.Aggregates()
			if !file.IsBlocked() || len(keys) != 1 || !keys[0].IsBlocked() {
				t.Fatal("refused adoption must block both the file and its previous key")
			}
			if prior := keys[0].PreviousStates(); len(prior) != 1 || !prior[0].Equal(fixture.observation.Before.ManagedAggregates()[0]) {
				t.Fatal("refused adoption lost the recorded key")
			}
			if state, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{Before: fixture.observation.Before, ManagedPaths: plan.Reconciliation.ManagedPaths(), WholeSources: plan.WholeSources, StateCodec: fixture.codec}); err == nil || state.Validate() == nil {
				t.Fatal("blocked adoption exposed usable successor state")
			}
		})
	}
}

func TestMissingProjectDocumentDoesNotHideCompetingKeyOnWidening(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
	foreign := fixture.foreignClaim(t, false)
	fixture.persistBefore(t, fixture.observation.Before, []ownership.Claim{foreign})
	if err := os.Remove(fixture.hostPath); err != nil {
		t.Fatal(err)
	}
	fixture.observe(t)

	plan, file := fixture.adoption(t, true)
	if got := file.Reason(); got != reconcile.ReasonOwnershipConflict {
		t.Fatalf("widening must retain the prior keys and report an ownership conflict, got %s", got)
	}
	if !strings.Contains(file.Detail(), foreign.Owner().ManifestPath()) {
		t.Fatalf("widening did not identify the competing owner: %s", file.Detail())
	}
	row := fixture.observation.Before.ManagedAggregates()[0]
	address := row.Contribution().Address()
	got := plan.Settings.Plan(row.Subject(), address.Document(), address.Footprint(), true)
	if got.Reason != reconcile.ReasonOwnershipStateConflict || strings.Contains(got.Detail, foreign.Owner().ManifestPath()) {
		t.Fatalf("the recorded key depends on the conversion but does not overlap the competitor: %+v", got)
	}
}

func TestSettingReadersAgreeOnNewRequests(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			fixture := newNativePlanningFixture(t, scope, "extension-settings/test.json")
			foreign := fixture.foreignClaim(t, false)
			unit := nativePlanningKey(t, "reserved")
			address, err := ownership.NewManagedAddress(foreign.Address().PathAuthority(), unit)
			if err != nil {
				t.Fatal(err)
			}
			reserved, err := ownership.NewReservedClaim(address, fixture.observation.Owner, "interrupted")
			if err != nil {
				t.Fatal(err)
			}
			fixture.persistBefore(t, fixture.observation.Before, []ownership.Claim{foreign, reserved})
			native, err := fixture.input.Documents.Evidence().InspectOwnership(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			registry, err := fixture.observation.Registry.Load(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			doc := fixture.observation.Aliases[0]
			codec := fixture.observation.Before.ManagedAggregates()[0].Contribution().CodecContractID()
			for _, tc := range []struct {
				unit output.Footprint
				want reconcile.ActionReason
			}{
				{unit, reconcile.ReasonOwnershipReserved},
				{foreign.Address().Footprint(), reconcile.ReasonOwnershipConflict},
				{nativePlanningKey(t, "free"), ""},
			} {
				contract, err := aggregate.NewAgentConfigProjectionContract(doc.Target(), scope, doc.AggregateRoot(), tc.unit, codec)
				if err != nil {
					t.Fatal(err)
				}
				ordinary, err := ownershipobserve.Build(ownershipobserve.Input{
					Paths: fixture.paths, Registry: registry, Selection: fixture.input.Selection,
					Resolver:   func(output.Destination) (string, error) { return fixture.hostPath, nil },
					Aggregates: []aggregate.ProjectionAddress{contract.Address()},
				})
				if err != nil {
					t.Fatal(err)
				}
				retained := ownershipobserve.Result{Owner: fixture.observation.Owner}
				if err := collectNativeOwnership(t.Context(), native, doc, tc.unit, &retained); err != nil {
					t.Fatal(err)
				}
				for index, reader := range []ownershipobserve.Result{ordinary, retained} {
					control := setting.NewControl(reader.Owner, reader.ControlFacts)
					if got := control.Inspect(topology.SubjectID{}, doc, tc.unit); got.Reason != tc.want {
						t.Fatalf("control of %v: got %+v, want %s", tc.unit, got, tc.want)
					}
					want := tc.want
					if index == 1 && want == "" {
						// Only the retained document has a publication baseline. The extra
						// reservation prevents a write, but does not claim the free key.
						want = reconcile.ReasonOwnershipStateConflict
					}
					if got := control.Plan(topology.SubjectID{}, doc, tc.unit, true); got.Reason != want {
						t.Fatalf("mutation of %v: got %+v, want %s", tc.unit, got, want)
					}
				}
			}
		})
	}
}

func TestNativeOwnershipProjectionRetainsHistoricalMissingScopes(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeGlobal, "extension-settings/Café.json")
	if err := os.Remove(fixture.hostPath); err != nil {
		t.Fatal(err)
	}
	fixture.observe(t)
	projection, err := fixture.input.Documents.Evidence().Ownership(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	alias := fixture.observation.Aliases[0]
	var facts ownershipobserve.Result
	err = collectNativeOwnership(t.Context(), projection, alias, nativePlanningKey(t, "a"), &facts)
	if err != nil || len(facts.Observations) != 1 || !facts.Observations[0].CorrelatesClaimAddress() {
		t.Fatal("missing historical ownership failed actual projection", err)
	}
	old := facts.Observations[0]
	if _, provisional := old.ProvisionalPath(); !provisional {
		t.Skip("host observes exact namespace for this missing path")
	}
	if _, exact := old.ExactAddress(); exact {
		t.Fatal("native planning turned retained history into current exact authority")
	}
	if err := collectNativeOwnership(t.Context(), projection, alias, nativePlanningKey(t, "new"), &facts); err != nil {
		t.Fatal(err)
	}
	newKey := facts.Observations[1]
	if _, claimed := newKey.Claim().Get(); err != nil || claimed || newKey.CorrelatesClaimAddress() {
		t.Fatal("disjoint new key borrowed the old key's claim", err)
	}
	if _, err := fixture.observation.Registry.Load(t.Context()); err == nil {
		t.Fatal("ordinary strict Registry reading was widened for native history")
	}
}

func TestNativeOwnershipProjectionRefusesUnknownOrInactiveQueries(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeGlobal, "extension-settings/test.json")
	projection, err := fixture.input.Documents.Evidence().Ownership(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projection.Document(t.Context(), aggregate.DocumentAddress{}); err == nil {
		t.Fatal("unknown alias obtained whole ownership facts")
	}
	if _, err := projection.Setting(t.Context(), aggregate.DocumentAddress{}, nativePlanningKey(t, "a")); err == nil {
		t.Fatal("unknown alias became NoClaim")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := projection.Document(ctx, fixture.observation.Aliases[0]); err == nil {
		t.Fatal("canceled projection yielded usable whole claims")
	}
	if err := fixture.observation.Budget.AdmitRemovalDemands(recovery.RemovalDemandSet{}); err != nil {
		t.Fatal(err)
	}
	if _, err := projection.Setting(t.Context(), fixture.observation.Aliases[0], nativePlanningKey(t, "a")); err == nil {
		t.Fatal("admitted allocation yielded new planning observations")
	}
	input := fixture.assessmentInput()
	input.ManageUnmanagedMatches = true
	if result, err := Assess(t.Context(), input); err == nil || len(result.NativeSources) != 0 {
		t.Fatal("inactive capture phase yielded a whole adoption")
	}
	var empty journalobservation.OwnershipProjection
	if _, err := empty.Document(t.Context(), fixture.observation.Aliases[0]); err == nil {
		t.Fatal("zero ownership projection was usable")
	}
}
