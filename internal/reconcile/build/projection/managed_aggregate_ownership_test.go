package projection

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

func TestGlobalAggregateControl(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	owner := aggregateOwnershipAuthority(t, root, "requester")
	other := aggregateOwnershipAuthority(t, root, "other")
	projection, state := aggregateOwnershipProjection(t)
	address := projection.Contract.Address()
	doc, unit := address.Document(), address.Footprint()
	location := projectLocation{exact: pathtest.Exact(filepath.Join(root, ".claude.json"))}
	managed, err := ownership.NewManagedAddress(location.exact, unit)
	if err != nil {
		t.Fatal(err)
	}
	active, err := ownership.NewActiveClaim(managed, owner)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := ownership.NewActiveClaim(managed, other)
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := ownership.NewReservedClaim(managed, owner, "pending")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		recorded bool
		claims   []ownership.Claim
		reason   reconcile.ActionReason
	}{
		{"new", false, nil, reconcile.ReasonMissingOutput},
		{"owned", true, []ownership.Claim{active}, reconcile.ReasonMissingOutput},
		{"unchecked", false, nil, reconcile.ReasonOwnershipObservationMissing},
		{"unregistered", true, nil, reconcile.ReasonOwnershipClaimMissing},
		{"foreign", false, []ownership.Claim{foreign}, reconcile.ReasonOwnershipConflict},
		{"reserved", true, []ownership.Claim{reserved}, reconcile.ReasonOwnershipReserved},
		{"local records unchecked", false, []ownership.Claim{active}, reconcile.ReasonOwnershipObservationMissing},
		{"local record missing", false, []ownership.Claim{active}, reconcile.ReasonOwnershipStateConflict},
		{"overlap", false, nil, reconcile.ReasonOwnershipConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := projection
			var facts observe.ControlFacts
			if tc.name == "local record missing" {
				facts.Registrations = observe.RegistrationHistory{unit: nil}
			}
			registry, err := ownership.NewRegistry(tc.claims)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name != "unchecked" {
				if _, err := ownershipobserve.Compare(&facts, observe.DocumentUnit(doc, unit), location, registry); err != nil {
					t.Fatal(err)
				}
			}
			if tc.recorded {
				row.Previous = []durable.ManagedAggregateState{state}
				history := observe.SettingHistory{RegistrationRequired: true}
				if tc.name == "owned" {
					history.Registration = active.Address()
				}
				facts.Record(doc, unit, history)
			}
			if tc.name == "overlap" {
				if _, err := ownershipobserve.Compare(&facts, observe.PathUnit(doc.AggregateRoot()), location, registry); err != nil {
					t.Fatal(err)
				}
			}
			got := setting.NewControl(owner, facts).CheckProjection(row)
			if got.Reason != tc.reason || (got.Kind == reconcile.AggregateCreate) != (tc.reason == reconcile.ReasonMissingOutput) {
				t.Fatalf("global setting: %s/%s, want %s", got.Kind, got.Reason, tc.reason)
			}
		})
	}
}

func aggregateOwnershipProjection(
	t *testing.T,
) (setting.Projection, durable.ManagedAggregateState) {
	t.Helper()
	canonical := `{"args":[],"command":"npx","type":"stdio"}`
	locked := snapshottest.MCPProjection(t, snapshottest.MCPProjectionInput{
		PlacementID:         aggregate.MCPPlacementClaudeGlobal,
		ServerID:            "context7",
		LauncherCommand:     "npx",
		CanonicalProjection: canonical,
	})
	item, present, err := locked.ManagedAggregateContribution()
	if err != nil || !present {
		t.Fatalf("ManagedAggregateContribution = %#v, %t, %v", item, present, err)
	}
	state, err := durable.NewManagedAggregateState(item.SubjectID(), item.Contribution())
	if err != nil {
		t.Fatalf("NewManagedAggregateState returned error: %v", err)
	}
	return setting.Projection{AggregateProjectionDecisionInput: reconcile.AggregateProjectionDecisionInput{
		Kind: reconcile.AggregateCreate, Reason: reconcile.ReasonMissingOutput, Contract: item.Contribution().Contract(),
		Desired: aggregateContributionSetForTest(t, item),
	}}, state
}

func aggregateContributionSetForTest(
	t *testing.T,
	item aggregate.SubjectContribution,
) *aggregate.ContributionSet {
	t.Helper()
	set, err := aggregate.NewContributionSet([]aggregate.SubjectContribution{item})
	if err != nil {
		t.Fatalf("NewContributionSet returned error: %v", err)
	}
	return &set
}

func aggregateOwnershipAuthority(
	t *testing.T,
	root string,
	name string,
) stateauthority.Authority {
	t.Helper()
	authority, err := stateauthority.New(pathtest.Exact(
		filepath.Join(root, name, "state.json"),
	),

		filepath.Join(root, name+".toml"))
	if err != nil {
		t.Fatalf("stateauthority.New returned error: %v", err)
	}
	return authority
}
