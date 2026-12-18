package projection

import (
	"testing"

	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/test/ownershiptest"
)

func buildAggregateDecisionsForTest(input AggregateInput) ([]reconcile.AggregateDecision, error) {
	input.Codecs = aggregatecodec.Catalog()
	input.ProjectClaims = ownershiptest.Unclaimed(input.Evidence...)
	for _, failure := range input.ObservationFailures {
		ownershiptest.CheckUnclaimed(&input.ProjectClaims, failure.Selection())
	}
	return BuildAggregateDecisions(input)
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
