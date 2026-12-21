package readiness

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	managedhostpath "github.com/isty2e/daem/internal/output/hostpath/managed"
	"github.com/isty2e/daem/internal/output/ownership"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func TestNativeAssessmentProjectsMissingClaimReasonWithoutLosingItsCause(t *testing.T) {
	cause := fmt.Errorf("native baseline: %w", ownership.ErrClaimMissing)
	classified := NativeAssessmentError(cause)
	if !errors.Is(classified, ownership.ErrClaimMissing) || !strings.HasPrefix(classified.Error(), string(reconcile.ReasonOwnershipClaimMissing)+":") {
		t.Fatal("native claim refusal lost its reason or typed cause", classified)
	}
	other := errors.New("changed namespace")
	if NativeAssessmentError(other) != other {
		t.Fatal("unrelated observation failure was classified as missing ownership")
	}
}

func (fixture nativePreparationFixture) assessmentInput() Input {
	epoch := NewPersistenceEpochWithBudget(fixture.observation.Before, durablecarrier.EmptyGlobalCarrierClaims(), fixture.observation.Budget)
	return Input{
		Context: reconcile.ContextApply, Paths: fixture.paths,
		Resolver:    liveobserve.DestinationResolver(managedhostpath.Resolver(fixture.paths, nil).Resolve),
		Environment: fixture.input.Environment, Lockfile: fixture.input.Lockfile, Selection: fixture.input.Selection,
		SourceEpoch: &fixture.input.SourceEpoch, PersistenceEpoch: &epoch, Codecs: fixture.input.Codecs,
		HookContributionEncoder: hookcodec.CanonicalHookContribution, MCPContributionEncoder: mcpcodec.CanonicalMCPBindingContribution,
		Native: &NativeAssessmentInput{Documents: &fixture.input.Documents, Owner: fixture.observation.Owner, Registry: fixture.reader.actual, Budget: fixture.observation.Budget},
	}
}

func TestNativeAssessmentRequiresRetainedStateDocumentsBeforeRetirementPlanning(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
	environment, err := declarationmanifest.Decode([]byte("version=1\ntargets=['pi']\n"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{Environment: environment, Selection: fixture.input.Selection}
	facts, err := prepareNativeAssessmentSources(t.Context(), input, fixture.observation.Before, lockobserve.SourceEpoch{}, nativeSourceInspection{})
	if err == nil || facts.input != nil || len(facts.sources) != 0 {
		t.Fatal("native state retirement planning did not require retained document evidence", err)
	}
}

func TestNativeAssessmentBorrowsLiveBatchAndOriginalAllocation(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
	var err error
	fixture.config, err = agentconfig.New(agentconfig.Spec{
		Name: fixture.config.ID().Name(), Source: fixture.config.Source(), Target: fixture.config.Target(),
		Scope: fixture.config.Scope(), Path: fixture.config.Path(), Ownership: agentconfig.OwnershipKeys,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.input.Environment = nativePreparationEnvironment(t, fixture.config)
	requireNativePreparationFile(t, fixture.sourcePath, []byte(`{"a":1}`))
	fixture.refreshEpoch(t)
	reads := fixture.reader.reads
	fixture.observe(t)
	input := fixture.assessmentInput()
	input.Context = reconcile.ContextInspect
	remaining := fixture.observation.Budget.RemainingBytes()
	assessment, err := Assess(t.Context(), input)
	if err != nil || len(assessment.NativeSources) != 1 || !assessment.CurrentState.Equal(fixture.observation.Before) {
		t.Fatalf("live native assessment lost source or complete before: %v", err)
	}
	for name, change := range map[string]func(*NativeAssessmentInput){
		"unqualified owner": func(native *NativeAssessmentInput) { native.Owner = stateauthority.Authority{} },
		"other registry":    func(native *NativeAssessmentInput) { native.Registry = ownership.EmptyRegistry() },
	} {
		t.Run(name, func(t *testing.T) {
			misbound := input
			facts := *input.Native
			change(&facts)
			misbound.Native = &facts
			result, err := Assess(t.Context(), misbound)
			if err == nil || len(result.NativeSources) != 0 || len(result.Reconciliation.Aggregates()) != 0 {
				t.Fatal("native assessment accepted facts from outside its observed batch", err)
			}
		})
	}
	if err := input.Native.Documents.Evidence().ValidateBefore(t.Context()); err != nil || fixture.reader.reads-reads != 1 || fixture.observation.Budget.RemainingBytes() != remaining || fixture.observation.Budget.RequireCapturePending() != nil {
		t.Fatalf("assessment closed/reread/reset the borrowed observation: %v loads=%d", err, fixture.reader.reads-reads)
	}
	root := namespacetest.LegacyRoot(t, fixture.observation.Roots, output.RootProject)
	if err := root.Root.ValidateSelectionBounded(root.SelectedPath, physicalwork.MaximumPhysicalPathDepth, fixture.observation.Budget); err != nil {
		t.Fatalf("assessment closed the externally owned root: %v", err)
	}
	input.Native = nil
	if result, err := Assess(t.Context(), input); err == nil || len(result.NativeSources) != 0 || len(result.Reconciliation.Aggregates()) != 0 {
		t.Fatalf("default assessment admitted native input or returned a prefix: %v", err)
	}
}

func TestBlockedNativeWholeAdoptionRetainsPriorKeysAsBlockedNotRemoval(t *testing.T) {
	fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
	input := fixture.assessmentInput()
	input.Context = reconcile.ContextInspect
	row := fixture.observation.Before.ManagedAggregates()[0]
	reads, budget := fixture.reader.reads, fixture.observation.Budget.RemainingBytes()
	assessment, err := Assess(t.Context(), input)
	if err != nil || len(assessment.NativeSources) != 1 {
		t.Fatal("inspect whole adoption without consent", err)
	}
	result := assessment.Reconciliation
	files, keys := result.ManagedPaths(), result.Aggregates()
	if !result.HasErrors() || len(files) != 1 || !files[0].IsBlocked() || len(keys) != 1 || !keys[0].IsBlocked() || len(result.MutatingManagedPaths()) != 0 || len(result.MutatingAggregates()) != 0 {
		t.Fatal("blocked adoption must deny both the file and its prior keys without mutation")
	}
	key := keys[0]
	if key.MutatesHost() || key.MutatesState() || key.Reason() != files[0].Reason() || len(key.DesiredContributions()) != 0 || len(key.PreviousStates()) != 1 || !key.PreviousStates()[0].Equal(row) {
		t.Fatal("prior-only blocker invented desired state or lost the real baseline/cause")
	}
	state, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
		Before: fixture.observation.Before, ManagedPaths: files, Aggregates: keys,
		WholeSources: []lock.LockedSubjectContract{assessment.NativeSources[0].SourceContract()}, StateCodec: fixture.codec,
	})
	if err == nil || state.Validate() == nil {
		t.Fatal("blocked native result exposed usable successor state")
	}
	current, err := os.ReadFile(fixture.hostPath)
	if err != nil || !bytes.Equal(current, fixture.original) || fixture.reader.reads != reads || fixture.observation.Budget.RemainingBytes() != budget || fixture.observation.Budget.RequireCapturePending() != nil {
		t.Fatal("prior-only denial reread Registry, changed allocation or modified the host", err)
	}
}
