package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type managedPathEvidenceKey struct {
	subject     topology.SubjectID
	destination output.Destination
}

type managedPathAddressKey struct {
	scope       target.Scope
	destination output.Destination
}

func managedPathEvidenceIndex(values []observe.ManagedPathEvidence) (map[managedPathEvidenceKey]observe.ManagedPathEvidence, error) {
	result := make(map[managedPathEvidenceKey]observe.ManagedPathEvidence, len(values))
	for index, value := range values {
		key := managedPathEvidenceKey{subject: value.Subject(), destination: value.Destination()}
		if _, duplicate := result[key]; duplicate {
			return nil, fmt.Errorf("duplicate managed path evidence[%d] for %q", index, value.Destination())
		}
		result[key] = value
	}
	return result, nil
}

func managedPathStateIndex(values []durable.ManagedPathState) (map[topology.SubjectID]durable.ManagedPathState, error) {
	result := make(map[topology.SubjectID]durable.ManagedPathState, len(values))
	for index, value := range values {
		if _, duplicate := result[value.Subject()]; duplicate {
			return nil, fmt.Errorf("duplicate managed path state[%d] for subject %q", index, value.Subject())
		}
		result[value.Subject()] = value
	}
	return result, nil
}

func managedPathRelocationStates(
	expectations []ManagedPathExpectation,
	expectationIndex map[topology.SubjectID]ManagedPathExpectation,
	states map[topology.SubjectID]durable.ManagedPathState,
	selection map[target.Target]struct{},
	purpose managedPathDecisionPurpose,
	installedHookUses reconcile.HookAssetUses,
	moves pathMoveSources,
) (
	map[topology.SubjectID]durable.ManagedPathState,
	map[topology.SubjectID]struct{},
	error,
) {
	relocations := make(map[topology.SubjectID]durable.ManagedPathState)
	consumed := make(map[topology.SubjectID]struct{})
	for _, expectation := range expectations {
		facts := expectation.decisionInput()
		if _, exact := states[facts.Subject]; exact {
			continue
		}
		selectedConsumers := selectedManagedPathConsumers(facts.ConsumerTargets, selection)
		if len(selectedConsumers) == 0 {
			continue
		}
		correlatedConsumers := selectedConsumers
		if purpose == managedPathInventoryPurpose {
			correlatedConsumers = facts.ConsumerTargets
		}
		expectedEntity, entityBacked := topologyprojection.EntityID(facts.Subject)
		if !entityBacked {
			continue
		}

		// Coalesce a selected move only when a single previous record
		// can account for the whole relocation.
		if moves != nil && realization.HasDirectPathUses(expectedEntity) && len(moves[facts.Subject]) != 1 {
			continue
		}

		var candidate durable.ManagedPathState
		candidateCount := 0
		for previousSubject, state := range states {
			if purpose.listsRecordedAssetSeparately(previousSubject, installedHookUses) {
				continue
			}
			if _, alreadyConsumed := consumed[previousSubject]; alreadyConsumed {
				continue
			}
			if _, stillDesired := expectationIndex[previousSubject]; stillDesired {
				continue
			}
			previousEntity, previousEntityBacked := topologyprojection.EntityID(previousSubject)
			if !previousEntityBacked || previousEntity != expectedEntity {
				continue
			}
			if state.IsHookAsset() || state.ContentKind() != facts.ContentKind ||
				!sameManagedPathConsumers(state.ConsumerTargets(), correlatedConsumers) {
				continue
			}
			if state.Scope() == facts.Scope && state.Destination() == facts.Destination {
				continue
			}
			candidate = state
			candidateCount++
		}
		if candidateCount > 1 {
			return nil, nil, fmt.Errorf(
				"managed path subject %q has multiple eligible relocation states",
				facts.Subject,
			)
		}
		if candidateCount == 1 {
			relocations[facts.Subject] = candidate
			consumed[candidate.Subject()] = struct{}{}
		}
	}
	return relocations, consumed, nil
}

func managedPathAddressConflicts(
	expectations []ManagedPathExpectation,
	states []durable.ManagedPathState,
) map[managedPathAddressKey]struct{} {
	owners := make(map[managedPathAddressKey]topology.SubjectID, len(expectations)+len(states))
	conflicts := make(map[managedPathAddressKey]struct{})
	add := func(key managedPathAddressKey, subject topology.SubjectID) {
		if owner, present := owners[key]; present && owner != subject {
			conflicts[key] = struct{}{}
			return
		}
		owners[key] = subject
	}
	for _, expectation := range expectations {
		input := expectation.decisionInput()
		add(managedPathAddressKey{scope: input.Scope, destination: input.Destination}, input.Subject)
	}
	for _, state := range states {
		add(managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}, state.Subject())
	}
	return conflicts
}

func (input ManagedPathInput) checkPathSupply(supply lock.LockedSubjectContract, evidence map[topology.SubjectID]observe.ExactSupplyObservation) (observe.ExactSupplyObservation, pathHold) {
	observation, present := evidence[supply.SubjectID()]
	if !present {
		_, native := supply.AgentConfigPlacement()
		if input.Context == reconcile.ContextInspect && (native || realization.HasDirectPathUses(supply.EntityID())) {
			return observation, pathHold{reason: reconcile.ReasonMissingLiveObservation, detail: "cannot verify the locked source"}
		}
		return observation, pathHold{reason: reconcile.ReasonMissingLock, detail: "fresh exact-Supply lock observation is required"}
	}
	if observation.Stale() {
		return observation, pathHold{reason: reconcile.ReasonStaleLock, detail: "exact-Supply lock observation is stale"}
	}
	return observation, pathHold{}
}

func managedPathSupplyObservationIndex(values []observe.ExactSupplyObservation) (map[topology.SubjectID]observe.ExactSupplyObservation, error) {
	result := make(map[topology.SubjectID]observe.ExactSupplyObservation)
	for index, value := range values {
		if _, duplicate := result[value.Subject()]; duplicate {
			return nil, fmt.Errorf("duplicate managed path Supply observation[%d] for subject %q", index, value.Subject())
		}
		result[value.Subject()] = value
	}
	return result, nil
}

func managedPathSelection(values reconcile.SelectedTargets) map[target.Target]struct{} {
	result := make(map[target.Target]struct{}, values.Len())
	for _, value := range values.Values() {
		result[value] = struct{}{}
	}
	return result
}

func selectedManagedPathConsumers(values []target.Target, selected map[target.Target]struct{}) []target.Target {
	result := make([]target.Target, 0, len(values))
	for _, value := range values {
		if _, ok := selected[value]; ok {
			result = append(result, value)
		}
	}
	return result
}

func unselectedManagedPathConsumers(values []target.Target, selected map[target.Target]struct{}) []target.Target {
	result := make([]target.Target, 0, len(values))
	for _, value := range values {
		if _, ok := selected[value]; !ok {
			result = append(result, value)
		}
	}
	return result
}

func mergeManagedPathConsumers(left []target.Target, right []target.Target) []target.Target {
	seen := make(map[target.Target]struct{}, len(left)+len(right))
	result := make([]target.Target, 0, len(left)+len(right))
	for _, values := range [][]target.Target{left, right} {
		for _, value := range values {
			if _, duplicate := seen[value]; duplicate {
				continue
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	slices.Sort(result)
	return result
}

func sameManagedPathConsumers(left []target.Target, right []target.Target) bool {
	left = mergeManagedPathConsumers(left, nil)
	right = mergeManagedPathConsumers(right, nil)
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func (checks ownershipChecks) enforceSettingFileOwnership(decision managedPathDecision) managedPathDecision {
	finding := checks.settingFileBlock(decision.input, decision.Kind() != reconcile.ManagedPathNoOp)
	if finding.Overrides(decision.Reason()) {
		return newManagedPathBlocked(decision.input, finding.Reason, finding.Detail)
	}
	return decision
}

func enforceManagedPathOwnership(
	decision managedPathDecision,
	hasState bool,
	checks ownershipChecks,
) managedPathDecision {
	input := decision.input
	if aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		return checks.enforceSettingFileOwnership(decision)
	}
	if decision.Reason().IsLockReadinessError() {
		return decision
	}

	preblocked := decision.IsBlocked()
	owner, observations, conflicts := checks.owner, checks.global, checks.conflicts
	relocating := input.Previous != nil &&
		(input.Previous.Scope() != input.Scope || input.Previous.Destination() != input.Destination)
	if !relocating {
		address := managedPathAddressKey{scope: input.Scope, destination: input.Destination}
		reason, detail := managedPathPlacementOwnershipBlock(address, input.Subject, hasState, owner, observations, conflicts)
		if reason == "" || reason == reconcile.ReasonOwnershipObservationMissing && preblocked {
			return decision
		}
		return newManagedPathBlocked(input, reason, detail)
	}

	previousGlobal := input.Previous.Scope() == target.ScopeGlobal
	currentGlobal := input.Scope == target.ScopeGlobal
	if !previousGlobal && !currentGlobal {
		return decision
	}
	if owner.IsZero() {
		if preblocked {
			return decision
		}
		return newManagedPathBlocked(input, reconcile.ReasonOwnershipObservationMissing, "durable ownership owner authority is required for a global output")
	}
	if previousGlobal {
		previousKey := ownershipObservationKey{destination: input.Previous.Destination(), footprint: output.WholePathFootprint()}
		previousObservation, present := observations[previousKey]
		if !present {
			if preblocked {
				return decision
			}
			return newManagedPathBlocked(input, reconcile.ReasonOwnershipObservationMissing, "durable ownership observation is required for the previous global output")
		}
		if _, conflicted := conflicts[previousKey]; conflicted {
			return newManagedPathBlocked(input, reconcile.ReasonOwnershipConflict, "previous global output overlaps another managed address")
		}
		if reason, detail, blocked := managedPathActiveClaimBlock(previousObservation, owner, input.Previous.Subject()); blocked {
			return newManagedPathBlocked(input, reason, detail)
		}
	}
	if !currentGlobal {
		return decision
	}
	key := ownershipObservationKey{destination: input.Destination, footprint: output.WholePathFootprint()}
	observation, present := observations[key]
	if !present {
		if preblocked {
			return decision
		}
		return newManagedPathBlocked(input, reconcile.ReasonOwnershipObservationMissing, "durable ownership observation is required for the new global output")
	}
	if _, conflicted := conflicts[key]; conflicted {
		return newManagedPathBlocked(input, reconcile.ReasonOwnershipConflict, "new global output overlaps another managed address")
	}
	if detail := observation.PlacementFailure(); detail != "" {
		return newManagedPathBlocked(input, reconcile.ReasonOwnershipConflict, detail)
	}
	if claim, claimed := observation.Claim().Get(); claimed {
		return newManagedPathBlocked(
			input,
			reconcile.ReasonOwnershipConflict,
			fmt.Sprintf("replacement address is claimed by manifest %q", claim.Owner().ManifestPath()),
		)
	}
	return decision
}

func managedPathPlacementOwnershipBlock(
	placement managedPathAddressKey,
	subject topology.SubjectID,
	hasState bool,
	owner stateauthority.Authority,
	observations map[ownershipObservationKey]observe.OwnershipObservation,
	conflicts map[ownershipObservationKey]struct{},
) (reconcile.ActionReason, string) {
	if placement.scope != target.ScopeGlobal {
		return "", ""
	}
	if owner.IsZero() {
		return reconcile.ReasonOwnershipObservationMissing, "durable ownership owner authority is required for a global output"
	}
	key := ownershipObservationKey{destination: placement.destination, footprint: output.WholePathFootprint()}
	observation, present := observations[key]
	if !present {
		return reconcile.ReasonOwnershipObservationMissing, "durable ownership observation is required for a global output"
	}
	if _, conflicted := conflicts[key]; conflicted {
		return reconcile.ReasonOwnershipConflict, "multiple outputs resolve to overlapping canonical managed addresses"
	}
	if detail := observation.PlacementFailure(); detail != "" {
		return reconcile.ReasonOwnershipConflict, detail
	}
	_, claimed := observation.Claim().Get()
	if !claimed {
		if hasState {
			return reconcile.ReasonOwnershipClaimMissing, "managed global state has no durable ownership claim"
		}
		return "", ""
	}
	if reason, detail, blocked := managedPathActiveClaimBlock(observation, owner, subject); blocked {
		return reason, detail
	}
	if !hasState {
		return reconcile.ReasonOwnershipStateConflict, "active durable claim has no matching local managed state"
	}
	return "", ""
}

func managedPathActiveClaimBlock(
	observation observe.OwnershipObservation,
	owner stateauthority.Authority,
	subject topology.SubjectID,
) (reconcile.ActionReason, string, bool) {
	if detail := observation.PlacementFailure(); detail != "" {
		return reconcile.ReasonOwnershipConflict, detail, true
	}
	claim, claimed := observation.Claim().Get()
	if !claimed {
		return reconcile.ReasonOwnershipClaimMissing, "managed global state has no durable ownership claim", true
	}
	address, exact := observation.ExactAddress()
	matches := exact && claim.Address().Equal(address)
	if aggregate.IsAgentConfigDocumentSubject(subject) {
		matches = observation.CorrelatesClaimAddress()
	}
	if !matches || !claim.OwnedBy(owner) {
		return reconcile.ReasonOwnershipConflict, fmt.Sprintf("managed address is claimed by manifest %q", claim.Owner().ManifestPath()), true
	}
	if claim.State() == ownership.ClaimReserved {
		return reconcile.ReasonOwnershipReserved, fmt.Sprintf("managed address is reserved by interrupted operation %q", claim.OperationID()), true
	}
	return "", "", false
}
