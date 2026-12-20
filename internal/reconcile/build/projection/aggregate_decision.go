package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

type aggregateDecision struct {
	kind            reconcile.AggregateDecisionKind
	reason          reconcile.ActionReason
	detail          string
	documentAddress aggregate.DocumentAddress
	codecContractID aggregate.CodecContractID
	projections     []setting.Projection
	document        aggregate.Document
	snapshot        aggregate.Snapshot
	codecPlan       aggregate.Plan
	rendered        aggregate.RenderedDocument
	evidence        observe.AggregateEvidence
	preconditions   []aggregate.OperationPrecondition
	nativeOperation *profile.NativeAggregateOperationContract
}

func canonicalAggregateDecisions(values []aggregateDecision) ([]reconcile.AggregateDecision, error) {
	result := make([]reconcile.AggregateDecision, 0, len(values))
	for index, value := range values {
		decision, err := value.canonical()
		if err != nil {
			return nil, fmt.Errorf("aggregate decision[%d]: %w", index, err)
		}
		result = append(result, decision)
	}
	return result, nil
}

func (decision aggregateDecision) canonical() (reconcile.AggregateDecision, error) {
	projections := make([]reconcile.AggregateProjectionDecisionInput, 0, len(decision.projections))
	for _, projection := range decision.projections {
		projections = append(projections, projection.AggregateProjectionDecisionInput)
	}
	return reconcile.NewAggregateDecision(reconcile.AggregateDecisionInput{
		Kind:            decision.kind,
		Reason:          decision.reason,
		Detail:          decision.detail,
		DocumentAddress: decision.documentAddress,
		CodecContractID: decision.codecContractID,
		Projections:     projections,
		Document:        decision.document,
		Snapshot:        decision.snapshot,
		CodecPlan:       decision.codecPlan,
		Rendered:        decision.rendered,
		Evidence:        decision.evidence,
		Preconditions:   decision.preconditions,
		NativeOperation: decision.nativeOperation,
	})
}
