package reconcile

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/topology"
)

// HookAssetSettlements captures effects that retire an installed asset path
// or update its recorded consumers, and the releases they depend on.
type HookAssetSettlements struct {
	effects []hookAssetSettlement
}

type hookAssetSettlement struct {
	path      ManagedPathDecision
	releasing []topology.SubjectID
}

func (result Result) HookAssetSettlements(uses HookAssetUses) HookAssetSettlements {
	var settlements HookAssetSettlements
	for _, path := range result.managedPaths {
		previous, exists := path.PreviousState()
		if !exists {
			continue
		}
		references, asset := uses[previous.Subject()]
		record := path.recordsOnlyConsumers()
		retire := path.RetiresLivePath() || path.Kind() == ManagedPathRetireAbsent
		if !asset || !record && !retire {
			continue
		}

		settlement := hookAssetSettlement{path: path}
		consumers := path.ConsumerTargets()
		for _, reference := range references {
			if retire || !slices.Contains(consumers, reference.Target) {
				settlement.releasing = append(settlement.releasing, reference.Hook)
			}
		}
		settlements.effects = append(settlements.effects, settlement)
	}
	return settlements
}

// Pending keeps approved effects whose baseline is still installed and whose
// projections have not already been deferred.
func (settlements HookAssetSettlements) Pending(selection SelectedProjections, states []durable.ManagedPathState) HookAssetSettlements {
	if settlements.Empty() {
		return settlements
	}
	bySubject := make(map[topology.SubjectID]durable.ManagedPathState, len(states))
	for _, state := range states {
		bySubject[state.Subject()] = state
	}
	var pending HookAssetSettlements
	for _, settlement := range settlements.effects {
		previous, _ := settlement.path.PreviousState()
		if current, exists := bySubject[previous.Subject()]; exists && previous.Equal(current) &&
			selection.Includes(settlement.path.Subject()) {
			pending.effects = append(pending.effects, settlement)
		}
	}
	return pending
}

func (settlements HookAssetSettlements) Empty() bool { return len(settlements.effects) == 0 }

// noLongerRecordable distinguishes live path conflicts from an absent planning
// row. A retained asset need not have a current action when its record cannot
// change; deferring a previously approved record still needs fresh evidence.
func (settlement hookAssetSettlement) noLongerRecordable(observations []observe.ManagedPathEvidence) (ManagedPathDecision, bool) {
	path := settlement.path
	if !path.recordsOnlyConsumers() {
		return ManagedPathDecision{}, false
	}
	for _, observation := range observations {
		if observation.Subject() != path.Subject() || observation.Destination() != path.Destination() {
			continue
		}
		facts := path.facts()
		facts.liveHash = observation.ContentHash()
		facts.liveFileMode = observation.FileMode()
		facts.previousLiveHash = ""
		switch {
		case observation.WrongKind() != "":
			return newManagedPathBlocked(facts, ReasonWrongOutputKind, "unexpected "+observation.WrongKind()+" at the retained asset path"), true
		case !observation.Exists():
			return newManagedPathBlocked(facts, ReasonMissingOutput, "the retained asset file is missing"), true
		case !observation.MatchesBaseline(path.DesiredHash()):
			return newManagedPathBlocked(facts, ReasonDriftedOutput, "the retained asset differs from its installed baseline"), true
		}
	}
	return ManagedPathDecision{}, false
}
