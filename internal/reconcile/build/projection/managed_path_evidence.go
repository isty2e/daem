package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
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
