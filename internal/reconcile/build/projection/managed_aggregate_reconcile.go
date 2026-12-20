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
	groups := batch.Groups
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
		reason := reconcile.ReasonInvalidDesiredState
		document, readable := failure.Document()
		if failure.ReadUnavailable() {
			reason = reconcile.ReasonMissingLiveObservation
		} else if manageUnmanagedMatches && readable && document.Exists() && !aggregateGroupsHavePreviousState(groups) {
			reason = reconcile.ReasonUnmanagedOutputExists
		}
		decision := blockedAggregateDocument(
			groups,
			documentAddress,
			decisionSelection.CodecContractID(),
			reason,
			failure.Error(),
			&failure,
		)
		return decision, nil
	}
	evidence, observed := evidenceByDocument[documentKey]
	if !observed {
		return blockedAggregateDocument(
			groups,
			documentAddress,
			decisionSelection.CodecContractID(),
			reconcile.ReasonMissingLiveObservation,
			"fresh aggregate evidence is required",
			nil,
		), nil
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
			return blockedAggregateDocument(
				groups,
				documentAddress,
				decisionSelection.CodecContractID(),
				blockReason,
				blockDetail,
				nil,
			), nil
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

func aggregateGroupsHaveLockReadinessBlocker(groups []setting.Group) bool {
	for _, group := range groups {
		for _, fact := range group.Blocked {
			if fact.Reason.IsLockReadinessError() {
				return true
			}
		}
	}
	return false
}

func aggregateGroupsHavePreviousState(groups []setting.Group) bool {
	for _, group := range groups {
		if len(group.Previous) != 0 {
			return true
		}
	}
	return false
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
	if len(evidence) != len(expected) {
		return nil, reconcile.ReasonMissingLiveObservation,
			fmt.Sprintf(
				"aggregate operation precondition evidence count = %d, want %d",
				len(evidence),
				len(expected),
			), nil
	}
	byPrecondition := make(map[aggregate.OperationPrecondition]observe.AggregatePreconditionEvidence, len(evidence))
	for _, item := range evidence {
		precondition := item.Precondition()
		if _, duplicate := byPrecondition[precondition]; duplicate {
			return nil, "", "", fmt.Errorf("duplicate aggregate operation precondition evidence")
		}
		byPrecondition[precondition] = item
	}
	for _, precondition := range expected {
		item, present := byPrecondition[precondition]
		if !present {
			return nil, reconcile.ReasonMissingLiveObservation,
				"fresh aggregate operation precondition evidence is required", nil
		}
		if !item.Satisfied() {
			return nil, reconcile.ReasonInvalidDesiredState,
				precondition.UnsatisfiedDetail(), nil
		}
	}
	return expected, "", "", nil
}
