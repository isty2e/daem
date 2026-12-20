package projection

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/reconcile/build/setting"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/reconcile/build/control"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	nativecodec "github.com/isty2e/daem/internal/realization/aggregate/codec/native"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func TestAbsentAggregateRetirementDoesNotAdmitDesiredRecreationOrRelocation(t *testing.T) {
	_, sets := nativeOwnershipDocumentFixture(t, `{"a":2,"z":2}`, "@pi-agent/extension-settings/test.json")
	set := sets[0]
	item := set.Contributions()[0]
	row, err := durable.NewManagedAggregateState(item.SubjectID(), item.Contribution())
	if err != nil {
		t.Fatal(err)
	}
	limits := configdocument.Limits{MaximumBytes: 1 << 20, MaximumDepth: 64}
	codec, err := nativecodec.New(t.Context(), set.Contract().CodecContractID(), limits, limits)
	if err != nil {
		t.Fatal(err)
	}
	current, err := aggregate.NewProjectionState(set.Contract(), false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	group := setting.Group{Contract: set.Contract(), Desired: set.Contributions(), Previous: []durable.ManagedAggregateState{row}}
	blocked, _, err := prepareAggregateProjection(codec, group, current, nil, nil, aggregate.AbsentDocument(), aggregatecodec.Catalog())
	if err != nil || blocked.Kind != reconcile.AggregateBlocked || blocked.Reason != reconcile.ReasonMissingOutput {
		t.Fatal("ordinary native planning recreated a missing desired owned key", err)
	}
	group.Desired = nil
	retiring, intent, err := prepareAggregateProjection(codec, group, current, nil, nil, aggregate.AbsentDocument(), aggregatecodec.Catalog())
	if err != nil || retiring.Kind == reconcile.AggregateBlocked || intent.Before().Present() {
		t.Fatal("native absent retirement manufactured present before evidence", err)
	}
	retiring.Expected, err = aggregate.NewProjectionState(set.Contract(), true, false, "")
	if err != nil {
		t.Fatal(err)
	}
	retiring = retiring.Assess(false, false, aggregate.ContributionOccupancySet{})
	if retiring.Kind != reconcile.AggregateRecord || len(retiring.Subjects) != 1 || retiring.Subjects[0].Kind != reconcile.AggregateRemove {
		t.Fatal("a new parent document changed the absent key retirement", err, retiring.Kind, retiring.Reason)
	}

	ordinary, ordinaryRow := aggregateOwnershipProjection(t)
	canonical, err := mcpcodec.CanonicalClaudeGlobalMCPServerEntry(mcpcodec.ClaudeGlobalMCPServerProjection{
		ServerID: "context7", Command: "npx", Args: []string{}, Env: map[string]string{},
		AdapterContract: aggregate.ClaudeGlobalMCPStdioEnvAdapterV1,
	})
	if err != nil {
		t.Fatal(err)
	}
	contribution, err := aggregate.NewManagedContribution(ordinary.Contract, string(canonical))
	if err != nil {
		t.Fatal(err)
	}
	ordinaryRow, err = durable.NewManagedAggregateState(ordinaryRow.Subject(), contribution)
	if err != nil {
		t.Fatal(err)
	}
	ordinaryCurrent, err := aggregate.NewProjectionState(ordinary.Contract, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	ordinaryCodec, present := aggregatecodec.Catalog().Lookup(ordinary.Contract.CodecContractID())
	if !present {
		t.Fatal("ordinary fixture codec is missing")
	}
	prior := setting.Group{
		Contract: ordinary.Contract, Previous: []durable.ManagedAggregateState{ordinaryRow},
		Relocating: map[topology.SubjectID]struct{}{ordinaryRow.Subject(): {}},
	}
	refused, _, err := prepareAggregateProjection(ordinaryCodec, prior, ordinaryCurrent, nil, nil, aggregate.AbsentDocument(), aggregatecodec.Catalog())
	if err != nil || refused.Kind != reconcile.AggregateBlocked || refused.Reason != reconcile.ReasonMissingOutput {
		t.Fatal("absent retirement accepted an ordinary relocation with no prior live baseline", err)
	}
	if _, err := aggregate.NewProjectionIntent(ordinaryCurrent, nil); err == nil {
		t.Fatal("a plain removal intent still requires a live ordinary projection")
	}
}

func TestNativeManagedPathClaimCorrelationDoesNotWidenOrdinaryEnforcement(t *testing.T) {
	root := t.TempDir()
	owner := aggregateOwnershipAuthority(t, root, "owner")
	physical := filepath.Join(root, "Café.json")
	exact := pathtest.DarwinCaseSensitive(physical)
	missing, err := pathauthority.NewProvisional(physical, exact.Witness(), root, pathtest.DarwinCaseSensitive(root).Witness())
	if err != nil {
		t.Fatal(err)
	}
	address, err := ownership.NewManagedAddress(exact, output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	destination, err := output.Parse("@pi-agent/extension-settings/test.json")
	if err != nil {
		t.Fatal(err)
	}
	document, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeGlobal, destination)
	if err != nil {
		t.Fatal(err)
	}
	id, err := entity.New(entity.KindAgentConfig, "settings")
	if err != nil {
		t.Fatal(err)
	}
	native, err := aggregate.AgentConfigDocumentSubject(id, target.TargetPi, target.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := ownership.NewReservedClaim(address, owner, "pending")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		claim            ownership.Claim
		native, ordinary reconcile.ActionReason
	}{
		{claim, "", reconcile.ReasonOwnershipObservationMissing},
		{reserved, reconcile.ReasonOwnershipReserved, reconcile.ReasonOwnershipReserved},
	} {
		registry, err := ownership.NewRegistry([]ownership.Claim{tc.claim})
		if err != nil {
			t.Fatal(err)
		}
		location := projectLocation{missing: missing}
		settings := control.Checks{Owner: owner}
		_, err = ownershipobserve.ObserveSetting(&settings.Facts, observe.SettingLookup{
			Owner: owner, Registry: registry, Document: document, Unit: address.Footprint(),
			Location: location, RegistrationRequired: true, Declaration: native,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := settings.Setting(document, address.Footprint(), native, false); got.Reason != tc.native {
			t.Fatalf("native comparison: %+v, want %s", got, tc.native)
		}
		paths := control.Checks{Owner: owner}
		if _, err := ownershipobserve.Compare(&paths.Facts, observe.PathUnit(destination), location, registry); err != nil {
			t.Fatal(err)
		}
		if got, _ := paths.Path(target.ScopeGlobal, destination, true); got.Reason != tc.ordinary {
			t.Fatalf("ordinary comparison: %+v, want %s", got, tc.ordinary)
		}
	}
}
