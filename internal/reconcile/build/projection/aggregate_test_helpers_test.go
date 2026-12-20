package projection

import (
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/test/ownershiptest"
)

type documentFixture struct {
	Locked                 lock.LockedSection
	Expected               []lock.LockedSubjectContract
	Desired                []aggregate.SubjectContribution
	Constraints            []setting.Constraint
	Hooks                  setting.HookProposals
	States                 []durable.ManagedAggregateState
	Evidence               []observe.AggregateEvidence
	ObservationFailures    []observe.AggregateObservationFailure
	PreconditionEvidence   []observe.AggregatePreconditionEvidence
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	ManageUnmanagedMatches bool
	Settings               setting.Control
	Codecs                 aggregate.CodecCatalog
}

func (input documentFixture) binding() DocumentBinding {
	return DocumentBinding{
		Locked: input.Locked, Expected: input.Expected, Desired: input.Desired,
		Constraints: input.Constraints, States: input.States,
		SelectedTargets: input.SelectedTargets, SelectedProjections: input.SelectedProjections,
		Settings: input.Settings, Codecs: input.Codecs,
	}
}

func assessFixture(input documentFixture) ([]reconcile.AggregateDecision, error) {
	layout, err := input.binding().Bind()
	if err != nil {
		return nil, err
	}
	facts := DocumentEvidence{Evidence: input.Evidence, Failures: input.ObservationFailures, Preconditions: input.PreconditionEvidence, Settings: input.Settings, Codecs: input.Codecs}
	return facts.Assess(layout, input.ManageUnmanagedMatches, input.Hooks)
}

func buildAggregateDecisionsForTest(input documentFixture) ([]reconcile.AggregateDecision, error) {
	input.Codecs = aggregatecodec.Catalog()
	input.Settings = ownershiptest.ProjectSettings(input.Evidence, input.ObservationFailures)
	return assessFixture(input)
}

func mustReconciliationResult(
	t *testing.T,
	managedPaths []reconcile.ManagedPathDecision,
	aggregates []reconcile.AggregateDecision,
) reconcile.Result {
	t.Helper()
	result, err := reconcile.NewResult(reconcile.ResultInput{
		Context: reconcile.ContextInspect, ManagedPaths: managedPaths, Aggregates: aggregates,
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
