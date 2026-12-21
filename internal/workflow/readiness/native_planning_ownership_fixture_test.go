package readiness

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/testkit/stateimage"
)

var narrowingLimits = configdocument.Limits{MaximumBytes: 1 << 20, MaximumDepth: 64}

type nativePlanningRegistryReader struct {
	ownershipmutation.RegistryReader
	reads  int
	actual ownership.Registry
}

func (reader *nativePlanningRegistryReader) observed(registry ownership.Registry, err error) (ownership.Registry, error) {
	reader.reads++
	reader.actual = registry
	return registry, err
}

func (reader *nativePlanningRegistryReader) Load(ctx context.Context) (ownership.Registry, error) {
	return reader.observed(reader.RegistryReader.Load(ctx))
}

func (reader *nativePlanningRegistryReader) LoadForClaimRemovals(ctx context.Context, claims []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	return reader.observed(reader.RegistryReader.LoadForClaimRemovals(ctx, claims, depth, budget))
}

func (reader *nativePlanningRegistryReader) LoadForDocuments(ctx context.Context, owner stateauthority.Authority, missing []pathauthority.Provisional, removals []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	return reader.observed(reader.RegistryReader.(ownershipmutation.DocumentRegistryReader).LoadForDocuments(ctx, owner, missing, removals, depth, budget))
}

func newNativePlanningFixture(t *testing.T, scope target.Scope, path string) nativePreparationFixture {
	t.Helper()
	fixture := newNativePreparationFixtureAt(t, scope, `{"a":1}`, path)
	narrowing, err := Assess(t.Context(), fixture.assessmentInput())
	if err != nil {
		t.Fatal(err)
	}
	state, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{Before: fixture.observation.Before, Narrowings: narrowing.Reconciliation.NativeNarrowings(), StateCodec: fixture.codec})
	if err != nil || len(state.AfterState().ManagedAggregates()) != 1 {
		t.Fatal("key baseline was not produced by actual narrowing preparation", err)
	}
	fixture.persistBefore(t, state.AfterState(), nil)
	requireNativePreparationFile(t, fixture.sourcePath, fixture.original)
	fixture.config, err = agentconfig.New(agentconfig.Spec{Name: "settings", Source: fixture.config.Source(), Target: fixture.config.Target(), Scope: scope, Path: path, Ownership: agentconfig.OwnershipDocument})
	if err != nil {
		t.Fatal(err)
	}
	fixture.input.Environment = nativePreparationEnvironment(t, fixture.config)
	fixture.refreshEpoch(t)
	return fixture
}

func (fixture *nativePreparationFixture) persistBefore(t *testing.T, before durable.Snapshot, extra []ownership.Claim) {
	t.Helper()
	observed, err := mutation.ObserveDirectoryEntryAuthority(fixture.hostPath)
	if err != nil {
		t.Fatal(err)
	}
	exact, known := observed.Exact()
	if !known {
		t.Fatal("fixture persistence requires an existing exact document")
	}
	claims := append([]ownership.Claim(nil), extra...)
	index, err := journaldocument.IndexSnapshotForClaims(t.Context(), before, journaldocument.NativeClaims)
	if err != nil {
		t.Fatal(err)
	}
	footprints, err := index.Footprints(t.Context(), fixture.observation.Aliases)
	if err != nil {
		t.Fatal(err)
	}
	for footprint := range footprints {
		address, err := ownership.NewManagedAddress(exact, footprint)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := ownership.NewActiveClaim(address, fixture.observation.Owner)
		if err != nil {
			t.Fatal(err)
		}
		claims = append(claims, claim)
	}
	var bindings []ownership.DocumentBinding
	seen := make(map[output.Destination]struct{})
	for _, row := range before.ManagedAggregates() {
		if _, native := aggregate.AgentConfigSyntaxForCodec(row.Contribution().CodecContractID()); !native {
			continue
		}
		destination := row.Contribution().AggregateRoot()
		if _, duplicate := seen[destination]; duplicate {
			continue
		}
		seen[destination] = struct{}{}
		binding, err := ownership.NewDocumentBinding(fixture.observation.Owner, destination, exact)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, binding)
	}
	registry, err := ownership.NewRegistry(claims, bindings...)
	if err != nil {
		t.Fatal(err)
	}
	content, err := fixture.codec.Encode(before)
	if err != nil {
		t.Fatal(err)
	}
	requireNativePreparationFile(t, fixture.paths.StatefilePath, content)
	fixture.observation.Before, err = statefile.LoadOptionalWithOptions(t.Context(), fixture.paths.StatefilePath, statefile.ReadOptions{Codec: stateimage.Physical(t, fixture.codec), PhysicalPathBudget: fixture.observation.Budget})
	if err != nil {
		t.Fatal(err)
	}
	content, err = ownershipstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	requireNativePreparationFile(t, fixture.registryPath, content)
	fixture.observe(t)
}

func (fixture *nativePreparationFixture) observe(t *testing.T) {
	t.Helper()
	var err error
	fixture.input.Documents, err = journalpublication.ObserveNativeDocuments(t.Context(), fixture.observation)
	if err != nil {
		t.Fatal(err)
	}
}

func (fixture nativePreparationFixture) adoption(t *testing.T, consent bool) (Assessment, reconcile.ManagedPathDecision) {
	t.Helper()
	input := fixture.assessmentInput()
	input.ManageUnmanagedMatches = consent
	before := fixture.observation.Before
	reads, remaining := fixture.reader.reads, fixture.observation.Budget.RemainingBytes()
	plan, err := Assess(t.Context(), input)
	if err != nil || len(plan.NativeSources) != 1 || len(plan.WholeSources) != 1 || len(plan.Reconciliation.ManagedPaths()) != 1 {
		t.Fatal("expected one source-bound whole-file decision", err)
	}
	file := plan.Reconciliation.ManagedPaths()[0]
	requested, ok := plan.NativeSources[0].WholeProjection()
	if !ok || requested.SubjectID() != file.Subject() {
		t.Fatal("file decision does not match the requested source")
	}
	if file.Kind() != reconcile.ManagedPathRecord && !file.IsBlocked() {
		t.Fatal("adoption can only record existing content or refuse it")
	}
	for _, row := range before.ManagedAggregates() {
		if plan.Settings.Incorporated(row.Subject()) != (file.Kind() == reconcile.ManagedPathRecord) {
			t.Fatal("key retirement disagrees with the final file decision")
		}
	}
	if !plan.CurrentState.Equal(before) || !input.Native.Documents.Evidence().BeforeState().Equal(before) || fixture.reader.reads != reads || fixture.observation.Budget.RemainingBytes() != remaining || fixture.observation.Budget.RequireCapturePending() != nil {
		t.Fatal("assessment changed the baseline, reread ownership or advanced capture")
	}
	return plan, file
}

func foreignOwner(t *testing.T) stateauthority.Authority {
	t.Helper()
	root := t.TempDir()
	statePath := filepath.Join(root, "state.json")
	if err := os.WriteFile(statePath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := mutation.ObservePersistedDirectoryEntryAuthority(statePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(state.Exact(), filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func (fixture nativePreparationFixture) foreignClaim(t *testing.T, reserved bool) ownership.Claim {
	t.Helper()
	owner := foreignOwner(t)
	current, err := fixture.input.Documents.Evidence().Ownership(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	whole, err := current.Document(t.Context(), fixture.observation.Aliases[0])
	if err != nil {
		t.Fatal(err)
	}
	address, err := ownership.NewManagedAddress(whole.ComparisonNamespace(), nativePlanningKey(t, "z"))
	if err != nil {
		t.Fatal(err)
	}
	if reserved {
		claim, err := ownership.NewReservedClaim(address, owner, "interrupted")
		if err != nil {
			t.Fatal(err)
		}
		return claim
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	return claim
}
