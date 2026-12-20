package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"

	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"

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
	codec, ok := codecs.Lookup(decisionSelection.CodecContractID())
	if !ok {
		return aggregateDecision{}, fmt.Errorf(
			"aggregate codec %q is not admitted",
			decisionSelection.CodecContractID(),
		)
	}
	currentByAddress := make(map[aggregate.ProjectionAddress]aggregate.ProjectionState, len(groups))
	for _, state := range evidence.Snapshot().States() {
		currentByAddress[state.Contract().Address()] = state
	}

	var retiringKeys map[output.KeyPath]struct{}
	if nativeOperation != nil {
		retiringKeys = make(map[output.KeyPath]struct{})
		for _, group := range groups {
			if len(group.Desired) == 0 && len(group.Previous) != 0 && len(group.Blocked) == 0 {
				retiringKeys[group.Contract.Address().KeyPath()] = struct{}{}
			}
		}
	}

	projections := make([]setting.Projection, 0, len(groups))
	intents := make([]aggregate.ProjectionIntent, 0, len(groups))
	preBlocked := false

	for _, group := range groups {
		current := currentByAddress[group.Contract.Address()]
		projection, intent, err := prepareAggregateProjection(codec, group, current, retiringKeys, replacement, evidence.Document(), codecs)
		if err != nil {
			return aggregateDecision{}, err
		}
		projections = append(projections, projection)
		if projection.Kind == reconcile.AggregateBlocked {
			preBlocked = true
			continue
		}

		intents = append(intents, intent)
	}
	blockedDocument := func() aggregateDecision {
		return finalizeBlockedAggregateDocument(documentAddress, decisionSelection.CodecContractID(), projections, evidence)
	}
	before := evidence.Snapshot()
	if preBlocked {
		if _, _, lockBlocked := setting.LockFailure(projections); lockBlocked || len(intents) == 0 {
			return blockedDocument(), nil
		}
		// Classify the other intents against the same live document. This
		// candidate supplies diagnoses; it cannot become a write program.
		before, err = aggregateIntentSnapshot(before.DocumentExisted(), intents)
		if err != nil {
			return blockedDocument(), nil
		}
	}
	codecPlan, err := aggregate.NewPlan(before, intents)
	if err != nil {
		return aggregateDecision{}, err
	}
	rendered, failure := codec.Render(evidence.Document(), codecPlan)
	if failure != nil && failure.Reason() == aggregate.CodecFailureNameCollision {
		var remaining []aggregate.ProjectionIntent
		for i, projection := range projections {
			if failure.ConflictsAt(projection.Contract.Address().KeyPath()) {
				projections[i] = setting.Block(projection, reconcile.ReasonUnmanagedOutputExists,
					"another Pi server in this file would use the same tool namespace; remove it or choose a different name")
			}
		}
		for _, intent := range intents {
			if !failure.ConflictsAt(intent.Before().Contract().Address().KeyPath()) {
				remaining = append(remaining, intent)
			}
		}
		if len(remaining) == 0 {
			return blockedDocument(), nil
		}
		// Diagnose the other projections without authorizing a partial write.
		preBlocked = true
		before, err = aggregateIntentSnapshot(before.DocumentExisted(), remaining)
		if err != nil {
			return aggregateDecision{}, err
		}
		codecPlan, err = aggregate.NewPlan(before, remaining)
		if err != nil {
			return aggregateDecision{}, err
		}
		rendered, failure = codec.Render(evidence.Document(), codecPlan)
	}
	if failure != nil {
		if preBlocked {
			return blockedDocument(), nil
		}
		for index := range projections {
			projections[index] = setting.Block(
				projections[index],
				reconcile.ReasonInvalidDesiredState,
				failure.Error(),
			)
		}
		return blockedDocument(), nil
	}

	expectedByAddress := make(map[aggregate.ProjectionAddress]aggregate.ProjectionState, len(projections))
	for _, state := range rendered.Expected().States() {
		expectedByAddress[state.Contract().Address()] = state
	}
	for index := range projections {
		projection := projections[index]
		if projection.Kind == reconcile.AggregateBlocked {
			continue
		}
		projection.Expected = expectedByAddress[projection.Contract.Address()]
		var occupancy aggregate.ContributionOccupancySet
		if candidates := projection.Entering(replacement != nil); candidates != nil {
			occupancy, err = codec.ClassifyContributionOccupancy(projection.Before, *candidates)
			if err != nil {
				return aggregateDecision{}, fmt.Errorf("observe aggregate subject occupancy: %w", err)
			}
		}
		projection = projection.Assess(manageUnmanagedMatches, replacement != nil, occupancy)
		conflict := projection.Kind == reconcile.AggregateBlocked
		if conflict || !preBlocked {
			projections[index] = projection
		}
	}
	if preBlocked {
		return blockedDocument(), nil
	}
	decision := aggregateDecision{
		documentAddress: documentAddress,
		codecContractID: decisionSelection.CodecContractID(),
		projections:     projections,
		document:        evidence.Document(),
		snapshot:        evidence.Snapshot(),
		codecPlan:       codecPlan,
		rendered:        rendered,
		evidence:        evidence,
		preconditions:   operationPreconditions,
		nativeOperation: nativeOperation,
	}
	return decision, nil
}

func aggregateIntentSnapshot(exists bool, intents []aggregate.ProjectionIntent) (aggregate.Snapshot, error) {
	states := make([]aggregate.ProjectionState, 0, len(intents))
	contracts := make([]aggregate.ProjectionContract, 0, len(intents))
	for _, intent := range intents {
		state := intent.Before()
		states = append(states, state)
		contracts = append(contracts, state.Contract())
	}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		return aggregate.Snapshot{}, err
	}
	return aggregate.NewSnapshot(exists, selection, states)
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

func prepareAggregateProjection(
	codec aggregate.Codec,
	group setting.Group,
	current aggregate.ProjectionState,
	retiringKeys map[output.KeyPath]struct{},
	replacement *topologyprojection.AgentConfigKeySelection,
	document aggregate.Document,
	codecs aggregate.CodecCatalog,
) (setting.Projection, aggregate.ProjectionIntent, error) {
	desired, err := setting.Contributions(group.Desired)
	if err != nil {
		return setting.Projection{}, aggregate.ProjectionIntent{}, err
	}
	projection := group.InitialProjection(desired, current)
	if projection.Kind == reconcile.AggregateBlocked {
		return projection, aggregate.ProjectionIntent{}, nil
	}

	if ancestor, obstructed := current.BlockedBy(); obstructed {
		if _, retiring := retiringKeys[ancestor]; !retiring {
			reason := reconcile.ReasonUnmanagedOutputExists
			if len(group.Previous) != 0 {
				reason = reconcile.ReasonDriftedOutput
			}
			detail := fmt.Sprintf("native key is obstructed by occupied ancestor %q", ancestor)
			return setting.Block(projection, reason, detail), aggregate.ProjectionIntent{}, nil
		}
	}
	if hasPiMCPUpgrade(projection) {
		reason, detail, err := checkPiMCPUpgrade(projection, document, codecs)
		if err != nil {
			return setting.Projection{}, aggregate.ProjectionIntent{}, err
		}
		if reason != "" {
			return setting.Block(projection, reason, detail), aggregate.ProjectionIntent{}, nil
		}
		intent, err := aggregate.NewPiMCPRetention(current)
		return projection, intent, err
	}
	if len(group.Previous) != 0 {
		previous, err := setting.PreviousContributions(group.Previous)
		if err != nil {
			return setting.Projection{}, aggregate.ProjectionIntent{}, err
		}
		previousProjection, err := codec.CanonicalProjection(*previous)
		if err != nil {
			return setting.Projection{}, aggregate.ProjectionIntent{}, err
		}
		projection.ManagedBaseline = previousProjection
		projection.HasManagedBaseline = true
		_, native := aggregate.AgentConfigSyntaxForCodec(group.Contract.CodecContractID())
		absentRetirement := len(group.Relocating) == 0 && desired == nil && (current.Absent() || current.EmptyHookContainer())
		if replacement == nil && !current.Present() && (!native || desired != nil) && !absentRetirement {
			return setting.Block(
				projection,
				reconcile.ReasonMissingOutput,
				"managed aggregate projection is missing",
			), aggregate.ProjectionIntent{}, nil
		}
		if replacement == nil && current.DeclaredProjection() != previousProjection {
			projection.AbsentSubjects, err = qualifiedAggregateAbsences(codec, current, *previous, desired, group.Relocating)
			if err != nil {
				return setting.Projection{}, aggregate.ProjectionIntent{}, err
			}
		}
		if replacement == nil && absentRetirement && !native {
			intent, err := aggregate.NewAbsentProjectionRetirement(current)
			return projection, intent, err
		}
		if _, hook := aggregate.HookPlacementForCodec(group.Contract.CodecContractID()); hook && len(projection.AbsentSubjects) == 0 {
			merger, ok := codec.(interface {
				MergeHandlers(aggregate.ProjectionIntent, aggregate.ContributionSet) (aggregate.ProjectionIntent, *aggregate.ContributionSet, error)
			})
			if !ok {
				return setting.Projection{}, aggregate.ProjectionIntent{}, fmt.Errorf("hook codec cannot reconcile handlers")
			}
			intent, err := aggregate.NewProjectionIntent(current, desired)
			if err != nil {
				return setting.Projection{}, aggregate.ProjectionIntent{}, err
			}
			intent, projection.Unowned, err = merger.MergeHandlers(intent, *previous)
			if err != nil {
				return setting.Block(projection, reconcile.ReasonDriftedOutput, "managed hook cannot be independently identified"), aggregate.ProjectionIntent{}, nil
			}
			projection.HandlersQualified = true
			return projection, intent, nil
		}
	}
	intent, err := aggregate.NewProjectionIntent(current, desired)
	if err != nil {
		return setting.Projection{}, aggregate.ProjectionIntent{}, err
	}
	return projection, intent, nil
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
