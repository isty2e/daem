package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"

	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"

	"github.com/isty2e/daem/internal/reconcile/build/documenttransition"
	"github.com/isty2e/daem/internal/reconcile/build/setting"

	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// settle attaches a codec result to the decision for this set of participants.
// A record or no-op keeps the observed image, not the encoder's proposal.
func (decision *aggregateDecision) settle(checks setting.Control, hooks setting.HookProposals, selected reconcile.SelectedProjections) error {
	decision.kind, decision.reason, decision.detail = checks.Settle(decision.projections, hooks, selected, decision.document.Exists(), decision.rendered.Document().Exists())
	if decision.kind != reconcile.AggregateRecord && decision.kind != reconcile.AggregateNoOp {
		return nil
	}
	retained, err := aggregate.NewRenderedDocument(decision.document, decision.codecPlan, decision.snapshot)
	if err != nil {
		return fmt.Errorf("retain aggregate document for state-only decision: %w", err)
	}
	decision.rendered = retained
	for i := range decision.projections {
		decision.projections[i].Expected = decision.projections[i].Before
	}
	return nil
}

func prepareAggregateDocument(
	batch setting.Batch,
	evidenceByDocument map[aggregate.DocumentCodecKey]observe.AggregateEvidence,
	failuresByDocument map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure,
	preconditionsByDocument map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence,
	manageUnmanagedMatches bool,
	replacement *topologyprojection.AgentConfigKeySelection,
	codecs aggregate.CodecCatalog,
) (aggregateDecision, error) {
	decisionSelection := batch.Decision
	observationRequired := batch.Observation != nil
	var observationSelection aggregate.Selection
	if observationRequired {
		observationSelection = *batch.Observation
	}
	documentAddress := decisionSelection.DocumentAddress()
	documentKey := decisionSelection.DocumentCodecKey()
	if failure, failed := failuresByDocument[documentKey]; failed {
		if !observationRequired {
			return aggregateDecision{}, fmt.Errorf(
				"aggregate failed observation covers an evidence-independent document",
			)
		}
		if err := validateAggregateSelection(failure.Selection(), observationSelection); err != nil {
			return aggregateDecision{}, fmt.Errorf("aggregate failed observation: %w", err)
		}
		projections := batch.FailedRead(failure.ReadFailure(), failure.Error(), manageUnmanagedMatches)
		return blockedAggregateDocument(batch, projections), nil
	}
	evidence, observed := evidenceByDocument[documentKey]
	if !observed {
		return blockedAggregateDocument(batch, batch.Blocked(reconcile.ReasonMissingLiveObservation, "fresh aggregate evidence is required")), nil
	}
	if !observationRequired {
		return aggregateDecision{}, fmt.Errorf(
			"aggregate evidence covers an evidence-independent document",
		)
	}
	if err := validateAggregateEvidenceSelection(evidence, observationSelection); err != nil {
		return aggregateDecision{}, err
	}
	var err error
	var nativeOperation *profile.NativeAggregateOperationContract
	var operationPreconditions []aggregate.OperationPrecondition
	if _, native := aggregate.AgentConfigSyntaxForCodec(decisionSelection.CodecContractID()); native {
		operation, err := profile.NewNativeAggregateOperationContract(codecs, decisionSelection)
		if err != nil {
			return aggregateDecision{}, err
		}
		if len(preconditionsByDocument[documentKey]) != 0 {
			return aggregateDecision{}, fmt.Errorf("native requirements are not fixed aggregate precondition evidence")
		}
		nativeOperation = &operation
	} else {
		var blockReason reconcile.ActionReason
		var blockDetail string
		operationPreconditions, blockReason, blockDetail, err = reconcileAggregatePreconditions(
			observationSelection,
			preconditionsByDocument[documentKey],
		)
		if err != nil {
			return aggregateDecision{}, err
		}
		if blockReason != "" {
			return blockedAggregateDocument(batch, batch.Blocked(blockReason, blockDetail)), nil
		}
	}
	composition, err := documenttransition.Compose(batch, evidence, codecs, manageUnmanagedMatches, replacement != nil)
	if err != nil {
		return aggregateDecision{}, err
	}
	decision := aggregateDecision{
		documentAddress: documentAddress,
		codecContractID: decisionSelection.CodecContractID(),
		projections:     composition.Projections,
		document:        evidence.Document(),
		snapshot:        evidence.Snapshot(),
		codecPlan:       composition.Plan,
		rendered:        composition.Rendered,
		evidence:        evidence,
		preconditions:   operationPreconditions,
		nativeOperation: nativeOperation,
	}
	return decision, nil
}

func blockedAggregateDocument(batch setting.Batch, projections []setting.Projection) aggregateDecision {
	return aggregateDecision{
		documentAddress: batch.Decision.DocumentAddress(),
		codecContractID: batch.Decision.CodecContractID(),
		projections:     projections,
	}
}

func validateAggregateEvidenceSelection(
	evidence observe.AggregateEvidence,
	expected aggregate.Selection,
) error {
	actual, err := evidence.Snapshot().Selection()
	if err != nil {
		return err
	}
	return validateAggregateSelection(actual, expected)
}

func validateAggregateSelection(
	actual aggregate.Selection,
	expected aggregate.Selection,
) error {
	if actual.DocumentAddress() != expected.DocumentAddress() ||
		actual.CodecContractID() != expected.CodecContractID() {
		return fmt.Errorf("aggregate evidence does not cover the selected document and codec")
	}
	actualContracts := actual.Contracts()
	expectedContracts := expected.Contracts()
	if len(actualContracts) != len(expectedContracts) {
		return fmt.Errorf(
			"aggregate evidence projection count = %d, want %d",
			len(actualContracts),
			len(expectedContracts),
		)
	}
	for index := range actualContracts {
		if !actualContracts[index].Equal(expectedContracts[index]) {
			return fmt.Errorf(
				"aggregate evidence does not exactly cover projection %q",
				expectedContracts[index].Address().KeyPath().String(),
			)
		}
	}
	return nil
}

func reconcileAggregatePreconditions(
	selection aggregate.Selection,
	evidence []observe.AggregatePreconditionEvidence,
) ([]aggregate.OperationPrecondition, reconcile.ActionReason, string, error) {
	expected, admitted, err := aggregate.OperationPreconditionsForSelection(selection)
	if err != nil {
		return nil, "", "", err
	}
	if !admitted {
		return nil, "", "", fmt.Errorf(
			"aggregate codec %q has no operation-precondition profile",
			selection.CodecContractID(),
		)
	}
	return setting.CheckPreconditions(expected, evidence)
}
