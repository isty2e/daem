package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func reconcileAggregateDocument(
	groups []aggregateGroupInput,
	evidenceByDocument map[aggregate.DocumentCodecKey]observe.AggregateEvidence,
	failuresByDocument map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure,
	preconditionsByDocument map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence,
	manageUnmanagedMatches bool,
	replacement *topologyprojection.AgentConfigKeySelection,
	owner stateauthority.Authority,
	ownershipEvidence map[ownershipObservationKey]observe.OwnershipObservation,
	ownershipConflicts map[ownershipObservationKey]struct{},
	codecs aggregate.CodecCatalog,
) (aggregateDecision, error) {
	decision, err := reconcileAggregateDocumentSemantics(
		groups,
		evidenceByDocument,
		failuresByDocument,
		preconditionsByDocument,
		manageUnmanagedMatches,
		replacement,
		codecs,
	)
	if err != nil {
		return aggregateDecision{}, err
	}
	return enforceAggregateDecisionOwnership(
		decision,
		owner,
		ownershipEvidence,
		ownershipConflicts,
	), nil
}

func reconcileAggregateDocumentSemantics(
	groups []aggregateGroupInput,
	evidenceByDocument map[aggregate.DocumentCodecKey]observe.AggregateEvidence,
	failuresByDocument map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure,
	preconditionsByDocument map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence,
	manageUnmanagedMatches bool,
	replacement *topologyprojection.AgentConfigKeySelection,
	codecs aggregate.CodecCatalog,
) (aggregateDecision, error) {
	coverage, err := newAggregateDocumentCoverage(groups)
	if err != nil {
		return aggregateDecision{}, err
	}
	decisionSelection := coverage.DecisionSelection()
	observationSelection, observationRequired := coverage.ObservationSelection()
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
			if len(group.desired) == 0 && len(group.previous) != 0 && len(group.blocked) == 0 {
				retiringKeys[group.contract.Address().KeyPath()] = struct{}{}
			}
		}
	}

	projections := make([]aggregateProjectionDecision, 0, len(groups))
	intents := make([]aggregate.ProjectionIntent, 0, len(groups))
	preBlocked := false

	for _, group := range groups {
		current := currentByAddress[group.contract.Address()]
		projection, intent, err := prepareAggregateProjection(codec, group, current, retiringKeys, replacement, evidence.Document(), codecs)
		if err != nil {
			return aggregateDecision{}, err
		}
		projections = append(projections, projection)
		if projection.kind == reconcile.AggregateBlocked {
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
		if _, _, lockBlocked := firstAggregateProjectionLockFailure(projections); lockBlocked || len(intents) == 0 {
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
			if failure.ConflictsAt(projection.contract.Address().KeyPath()) {
				projections[i] = blockAggregateProjection(projection, reconcile.ReasonUnmanagedOutputExists,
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
			projections[index] = blockAggregateProjection(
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
	blocked := false
	for index := range projections {
		projection := projections[index]
		if projection.kind == reconcile.AggregateBlocked {
			continue
		}
		projection.expected = expectedByAddress[projection.contract.Address()]
		projection, err = classifyAggregateProjection(
			codec,
			projection,
			manageUnmanagedMatches,
			replacement,
		)
		if err != nil {
			return aggregateDecision{}, err
		}
		conflict := projection.kind == reconcile.AggregateBlocked
		blocked = blocked || conflict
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
	if blocked {
		decision.kind = reconcile.AggregateBlocked
		decision.reason, decision.detail = firstAggregateProjectionFailure(projections)
		decision.disableHostMutation()
		return decision, nil
	}
	decision.kind, decision.reason = classifyAggregateDocument(
		evidence.Document(),
		rendered.Document(),
		projections,
	)
	if decision.kind == reconcile.AggregateRecord || decision.kind == reconcile.AggregateNoOp {
		rendered, err = aggregate.NewRenderedDocument(
			evidence.Document(),
			codecPlan,
			evidence.Snapshot(),
		)
		if err != nil {
			return aggregateDecision{}, fmt.Errorf(
				"retain aggregate document for state-only decision: %w",
				err,
			)
		}
		decision.rendered = rendered
		for index := range decision.projections {
			projection := &decision.projections[index]
			projection.expected = projection.before
		}
	}
	decision.enableHostMutation()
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

func aggregateGroupsHaveAnyBlockedSubjects(groups []aggregateGroupInput) bool {
	for _, group := range groups {
		if len(group.blocked) != 0 {
			return true
		}
	}
	return false
}

func aggregateGroupsHaveLockReadinessBlocker(groups []aggregateGroupInput) bool {
	for _, group := range groups {
		for _, fact := range group.blocked {
			if fact.reason.IsLockReadinessError() {
				return true
			}
		}
	}
	return false
}

func aggregateGroupsHavePreviousState(groups []aggregateGroupInput) bool {
	for _, group := range groups {
		if len(group.previous) != 0 {
			return true
		}
	}
	return false
}

func (group aggregateGroupInput) initialProjection(desired *aggregate.ContributionSet, current aggregate.ProjectionState) aggregateProjectionDecision {
	projection := aggregateProjectionDecision{
		contract: group.contract,
		desired:  cloneContributionSetPointer(desired),
		previous: append([]durable.ManagedAggregateState(nil), group.previous...),
		before:   current,
	}
	if len(group.blocked) != 0 {
		return blockAggregateProjectionFromFacts(projection, group)
	}

	// Validate the rendered declarations even when the host file cannot be read.
	if _, hook := aggregate.HookPlacementForCodec(group.contract.CodecContractID()); hook &&
		len(group.desired) > 1 && !commandhook.DistinctHandlers(group.desired) &&
		(len(group.previous) == 0 || aggregateProjectionOwnershipChanged(projection)) {
		return blockAggregateProjection(projection, reconcile.ReasonInvalidDesiredState,
			"hooks in the same file must differ in event, matcher, command or handler options")
	}
	return projection
}

func prepareAggregateProjection(
	codec aggregate.Codec,
	group aggregateGroupInput,
	current aggregate.ProjectionState,
	retiringKeys map[output.KeyPath]struct{},
	replacement *topologyprojection.AgentConfigKeySelection,
	document aggregate.Document,
	codecs aggregate.CodecCatalog,
) (aggregateProjectionDecision, aggregate.ProjectionIntent, error) {
	desired, err := aggregateContributionSet(group.desired)
	if err != nil {
		return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
	}
	projection := group.initialProjection(desired, current)
	if projection.kind == reconcile.AggregateBlocked {
		return projection, aggregate.ProjectionIntent{}, nil
	}

	if ancestor, obstructed := current.BlockedBy(); obstructed {
		if _, retiring := retiringKeys[ancestor]; !retiring {
			reason := reconcile.ReasonUnmanagedOutputExists
			if len(group.previous) != 0 {
				reason = reconcile.ReasonDriftedOutput
			}
			detail := fmt.Sprintf("native key is obstructed by occupied ancestor %q", ancestor)
			return blockAggregateProjection(projection, reason, detail), aggregate.ProjectionIntent{}, nil
		}
	}
	if hasPiMCPUpgrade(projection) {
		reason, detail, err := checkPiMCPUpgrade(projection, document, codecs)
		if err != nil {
			return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
		}
		if reason != "" {
			return blockAggregateProjection(projection, reason, detail), aggregate.ProjectionIntent{}, nil
		}
		intent, err := aggregate.NewPiMCPRetention(current)
		return projection, intent, err
	}
	if len(group.previous) != 0 {
		previous, err := aggregateStateContributionSet(group.previous)
		if err != nil {
			return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
		}
		previousProjection, err := codec.CanonicalProjection(*previous)
		if err != nil {
			return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
		}
		projection.managedBaseline = previousProjection
		projection.hasManagedBaseline = true
		_, native := aggregate.AgentConfigSyntaxForCodec(group.contract.CodecContractID())
		absentRetirement := len(group.relocating) == 0 && desired == nil && (current.Absent() || current.EmptyHookContainer())
		if replacement == nil && !current.Present() && (!native || desired != nil) && !absentRetirement {
			return blockAggregateProjection(
				projection,
				reconcile.ReasonMissingOutput,
				"managed aggregate projection is missing",
			), aggregate.ProjectionIntent{}, nil
		}
		if replacement == nil && current.DeclaredProjection() != previousProjection {
			projection.absentSubjects, err = qualifiedAggregateAbsences(codec, current, *previous, desired, group.relocating)
			if err != nil {
				return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
			}
		}
		if replacement == nil && absentRetirement && !native {
			intent, err := aggregate.NewAbsentProjectionRetirement(current)
			return projection, intent, err
		}
		if _, hook := aggregate.HookPlacementForCodec(group.contract.CodecContractID()); hook && len(projection.absentSubjects) == 0 {
			merger, ok := codec.(interface {
				MergeHandlers(aggregate.ProjectionIntent, aggregate.ContributionSet) (aggregate.ProjectionIntent, *aggregate.ContributionSet, error)
			})
			if !ok {
				return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, fmt.Errorf("hook codec cannot reconcile handlers")
			}
			intent, err := aggregate.NewProjectionIntent(current, desired)
			if err != nil {
				return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
			}
			intent, projection.unowned, err = merger.MergeHandlers(intent, *previous)
			if err != nil {
				return blockAggregateProjection(projection, reconcile.ReasonDriftedOutput, "managed hook cannot be independently identified"), aggregate.ProjectionIntent{}, nil
			}
			projection.handlersQualified = true
			return projection, intent, nil
		}
	}
	intent, err := aggregate.NewProjectionIntent(current, desired)
	if err != nil {
		return aggregateProjectionDecision{}, aggregate.ProjectionIntent{}, err
	}
	return projection, intent, nil
}

func aggregateContributionSet(
	items []aggregate.SubjectContribution,
) (*aggregate.ContributionSet, error) {
	if len(items) == 0 {
		return nil, nil
	}
	set, err := aggregate.NewContributionSet(items)
	if err != nil {
		return nil, err
	}
	return &set, nil
}

func aggregateStateContributionSet(
	states []durable.ManagedAggregateState,
) (*aggregate.ContributionSet, error) {
	if len(states) == 0 {
		return nil, nil
	}
	items := make([]aggregate.SubjectContribution, 0, len(states))
	for _, state := range states {
		item, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return aggregateContributionSet(items)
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
