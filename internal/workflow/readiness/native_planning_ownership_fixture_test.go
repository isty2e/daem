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
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/test/testkit/stateimage"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/effect/mutation"

	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"

	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

var narrowingLimits = configdocument.Limits{MaximumBytes: 1 << 20, MaximumDepth: 64}

type nativePlanningRegistryReader struct {
	ownershipmutation.RegistryReader
	reads int
}

func (reader *nativePlanningRegistryReader) Load(ctx context.Context) (ownership.Registry, error) {
	reader.reads++
	return reader.RegistryReader.Load(ctx)
}

func (reader *nativePlanningRegistryReader) LoadForClaimRemovals(ctx context.Context, claims []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	reader.reads++
	return reader.RegistryReader.LoadForClaimRemovals(ctx, claims, depth, budget)
}

func (reader *nativePlanningRegistryReader) LoadForDocuments(ctx context.Context, owner stateauthority.Authority, missing []pathauthority.Provisional, removals []ownership.Claim, depth int, budget rootedpath.PhysicalTraversalBudget) (ownership.Registry, error) {
	reader.reads++
	return reader.RegistryReader.(ownershipmutation.DocumentRegistryReader).LoadForDocuments(ctx, owner, missing, removals, depth, budget)
}

type modeResult struct {
	sources       []lockobserve.NativeSourceObservation
	narrowings    []reconcile.NativeNarrowingAction
	control       setting.Control
	file          reconcile.ManagedPathDecision
	remainingKeys []durable.ManagedAggregateState
}

func (fixture nativePreparationFixture) assessModes(ctx context.Context, consent bool) (modeResult, error) {
	input := fixture.input
	batch := input.Documents.Evidence()
	claims, err := batch.InspectOwnership(ctx)
	if err != nil {
		return modeResult{}, err
	}
	sources, err := input.SourceEpoch.NativeSources(ctx, input.Environment.ManagedAgentConfigs(), input.Selection)
	if err != nil {
		return modeResult{}, err
	}
	configs, err := nativeConfigurations(sources, nativeSourceInspection{})
	if err != nil {
		return modeResult{}, err
	}
	facts := nativeAssessmentSources{input: &NativeAssessmentInput{Documents: &input.Documents}, ownership: claims, configurations: configs}

	live := make(map[pathRequestKey]observe.ManagedPathEvidence)
	for _, config := range configs {
		if whole, ok := config.source.WholeProjection(); ok {
			current, err := nativeWholePathEvidence(ctx, whole.SubjectID(), config.request.Document, batch)
			if err != nil {
				return modeResult{}, err
			}
			live[pathRequestKey{whole.SubjectID(), config.request.Document.AggregateRoot()}] = current
		}
	}
	facts.requests, err = modeRequests(input.Environment.ManagedAgentConfigs(), configs)
	if err != nil {
		return modeResult{}, err
	}
	targets, err := reconciliationTargets(input.Selection)
	if err != nil {
		return modeResult{}, err
	}
	modes, err := facts.observeModes(ctx, batch.BeforeState(), targets, reconcile.SelectedProjections{}, live, input.Codecs)
	if err != nil {
		return modeResult{}, err
	}
	var registry ownershipobserve.Result
	for _, change := range modes.plan.Conversions {
		if err := collectNativeOwnership(ctx, claims, change.Document, output.WholePathFootprint(), &registry); err != nil {
			return modeResult{}, err
		}
		for _, member := range change.Keys {
			_, key, _ := topologyprojection.AgentConfigKeyIdentity(member.Subject)
			unit, _ := output.NewKeyFootprint(key)
			if err := collectNativeOwnership(ctx, claims, member.Document, unit, &registry); err != nil {
				return modeResult{}, err
			}
		}
	}
	control, err := setting.NewControl(fixture.observation.Owner, registry.ControlFacts).ResolveModes(modes.plan, consent)
	if err != nil {
		return modeResult{}, err
	}
	actions, err := modes.renderNarrowings(ctx, control)
	if err != nil {
		return modeResult{}, err
	}
	aggregates := managedAggregatePlanningInputs{states: batch.BeforeState().ManagedAggregates()}
	aggregates.projectModes(control)
	result := modeResult{sources: sources, narrowings: actions, control: control, remainingKeys: aggregates.states}
	for _, change := range modes.plan.Conversions {
		if !change.Widening || change.Desired.Subject.IsZero() {
			continue
		}
		rows, err := control.Files([]setting.File{{Origin: setting.DeclaredFile, Installation: installation.Copy{Facts: change.Desired, Current: change.Current, ManageExisting: consent}}})
		if err != nil {
			return modeResult{}, err
		}
		if len(rows) == 1 {
			result.file, err = reconcile.NewManagedPathDecision(rows[0])
			if err != nil {
				return modeResult{}, err
			}
		}
	}
	return result, nil
}

type nativePlanningFixture struct {
	nativePreparationFixture
	reader *nativePlanningRegistryReader
}

func newNativePlanningFixture(t *testing.T, scope target.Scope, path string) nativePlanningFixture {
	t.Helper()
	base := newNativePreparationFixtureAt(t, scope, `{"a":1}`, path)
	narrowing, err := base.assessModes(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	state, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{Before: base.observation.Before, Narrowings: narrowing.narrowings, StateCodec: base.codec})
	if err != nil || len(state.AfterState().ManagedAggregates()) != 1 {
		t.Fatal("key baseline was not produced by actual narrowing preparation", err)
	}
	fixture := nativePlanningFixture{nativePreparationFixture: base}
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

func (fixture *nativePlanningFixture) persistBefore(t *testing.T, before durable.Snapshot, extra []ownership.Claim) {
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
	if fixture.reader == nil {
		fixture.reader = &nativePlanningRegistryReader{RegistryReader: fixture.observation.Registry}
		fixture.observation.Registry = fixture.reader
	}
	fixture.observe(t)
}

func (fixture *nativePlanningFixture) observe(t *testing.T) {
	t.Helper()
	var err error
	fixture.input.Documents, err = journalpublication.ObserveNativeDocuments(t.Context(), fixture.observation)
	if err != nil {
		t.Fatal(err)
	}
}

func (fixture nativePlanningFixture) adoption(t *testing.T, consent bool) modeResult {
	t.Helper()
	result, err := fixture.assessModes(t.Context(), consent)
	if err != nil || len(result.sources) != 1 {
		t.Fatal("expected an assessed whole-file adoption", err)
	}
	file, ok := result.sources[0].WholeProjection()
	if !ok {
		t.Fatal("fixture does not request whole-file ownership")
	}
	if result.file.Subject() != file.SubjectID() {
		t.Fatal("no ownership decision for requested file")
	}
	return result
}

func (fixture nativePlanningFixture) foreignClaim(t *testing.T, reserved bool) ownership.Claim {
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
