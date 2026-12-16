package reconcile

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// HookAssetSettlements remembers which file actions were approved and which
// installed commands have to leave their old address for a retirement.
type HookAssetSettlements struct {
	effects  []hookAssetSettlement
	recorded map[topology.SubjectID]bool
}

type hookAssetSettlement struct {
	path      ManagedPathDecision
	releasing []topology.SubjectID
}

func (result Result) HookAssetSettlements(installed HookAssetUses) HookAssetSettlements {
	settlements := HookAssetSettlements{recorded: make(map[topology.SubjectID]bool)}
	for subject := range installed {
		settlements.recorded[subject] = true
	}
	for _, path := range result.managedPaths {
		previous, exists := path.PreviousState()
		if !exists || !previous.IsHookAsset() {
			continue
		}
		settlement := hookAssetSettlement{path: path}
		script, _ := path.Script()
		if path.endsScriptManagement() || path.Reason() == ReasonHookAssetInUse || script.NeedsDeparture {
			for _, u := range installed.At(previous.Subject(), previous.Destination()) {
				if u.Use() != HookNo || len(u.UnmatchedPaths) > 0 {
					settlement.releasing = append(settlement.releasing, u.Hook)
				}
			}
		}
		settlements.effects = append(settlements.effects, settlement)
	}
	return settlements
}

func (path ManagedPathDecision) endsScriptManagement() bool {
	return path.RetiresLivePath() || path.HandsOffPrevious() || path.RetiresAbsentPrevious() || path.Kind() == ManagedPathRetireAbsent
}

// A late conflict can remove an incoming literal user. Losing that protection
// does not authorize a new retirement or withdrawal.
func (approved HookAssetSettlements) permits(path ManagedPathDecision) bool {
	if !approved.recorded[path.Subject()] {
		return true
	}
	script, ok := path.Script()
	if !ok || !path.endsScriptManagement() && len(script.Withdrawn) == 0 {
		return true
	}
	for _, item := range approved.effects {
		if item.path.Subject() != path.Subject() {
			continue
		}
		prior, _ := item.path.Script()
		return (!path.endsScriptManagement() || item.path.endsScriptManagement()) && !slices.ContainsFunc(script.Withdrawn, func(t target.Target) bool { return !slices.Contains(prior.Withdrawn, t) })
	}
	return false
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
	pending := HookAssetSettlements{recorded: settlements.recorded}
	for _, settlement := range settlements.effects {
		previous, _ := settlement.path.PreviousState()
		if current, exists := bySubject[previous.Subject()]; exists && previous.Equal(current) &&
			selection.Includes(settlement.path.Subject()) {
			pending.effects = append(pending.effects, settlement)
		}
	}
	return pending
}

func (settlements HookAssetSettlements) Empty() bool {
	return len(settlements.effects) == 0 && len(settlements.recorded) == 0
}

// Lost reuse can be deferred but must not become a newly approved repair.
func (settlement hookAssetSettlement) lostReuse(observations []observe.ManagedPathEvidence) (ManagedPathDecision, bool) {
	path := settlement.path
	script, ok := path.Script()
	if !ok || script.FileWork != nil || script.WithdrawalOnly || path.Kind() != ManagedPathNoOp && path.Kind() != ManagedPathRecord {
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
