package reconcile

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// HookAssetUse is a managed hook's reference to a recorded asset path.
type HookAssetUse struct {
	Hook        topology.SubjectID
	Target      target.Target
	Destination output.Destination
	HookRelationship
	UnmatchedPaths []string
}

// HookAssetUses indexes references by recorded asset subject. An empty
// entry still identifies a recorded HookAsset, as distinct from other paths.
type HookAssetUses map[topology.SubjectID][]HookAssetUse

// ReleaseScript decides handback and the loss of deletion rights separately.
// A handler release leaves the command in place, even if its reference is uncertain.
func (uses HookAssetUses) ReleaseScript(state durable.ManagedPathState, released map[topology.SubjectID]bool, explicit bool) (next durable.ManagedPathState, drop bool, err error) {
	if explicit {
		return state, true, nil
	}
	var leaving, staying, uncertainLeave, uncertainStay, possibleReference bool
	var departed, surviving []target.Target
	var witness topology.SubjectID
	for _, u := range uses.At(state.Subject(), state.Destination()) {
		if u.Use() == HookNo {
			continue
		}
		if released[u.Hook] {
			witness = u.Hook
			if u.Use() == HookYes {
				leaving = true
				departed = append(departed, u.Target)
			} else {
				uncertainLeave = true
				possibleReference = possibleReference || u.Reference == HookUnknown
			}
		} else {
			if u.Use() == HookYes {
				staying = true
			} else {
				uncertainStay = true
			}
			surviving = append(surviving, u.Target)
		}
	}
	if !leaving && !uncertainLeave {
		return state, false, nil
	}
	if !staying {
		if leaving && !uncertainStay {
			return state, true, nil
		}
		return state, false, fmt.Errorf("cannot release %q: unresolved use of %q determines whether to return the script", witness, state.Destination())
	}
	if !leaving && !possibleReference && !state.RetainsInstallation() {
		return state, false, fmt.Errorf("cannot release %q: unknown input to %q determines whether the script may later be deleted", witness, state.Destination())
	}
	next, err = state.RetainInstallation()
	if err != nil {
		return state, false, err
	}
	work, _ := state.HookAssetWork()
	legacy := slices.DeleteFunc(work.Legacy(), func(t target.Target) bool { return slices.Contains(departed, t) && !slices.Contains(surviving, t) })
	if len(legacy) != len(work.Legacy()) {
		next, err = next.WithHookAssetWork(nil, legacy)
	}
	return next, false, err
}

func (uses HookAssetUses) At(subject topology.SubjectID, dest output.Destination) []HookAssetUse {
	var found []HookAssetUse
	for _, u := range uses[subject] {
		if u.Destination == dest {
			found = append(found, u)
		}
	}
	return found
}

// ObservationTargets includes installed hooks missing from older path records.
// It does not change the durable baseline used to authorize an effect.
func (uses HookAssetUses) ObservationTargets(path durable.ManagedPathState) []target.Target {
	if _, ok := uses[path.Subject()]; !ok {
		return path.ConsumerTargets()
	}
	snapshot := uses.Snapshot(path)
	consumers := append(snapshot.Targets(), snapshot.CandidateTargets...)
	slices.Sort(consumers)
	return slices.Compact(consumers)
}

// After returns uses of the recorded paths after the admitted hook decisions.
// A blocked document or an untouched hook leaves its installed use in place.
func (uses HookAssetUses) After(desired HookAssetUses, decisions []AggregateDecision) HookAssetUses {
	return uses.afterSelection(desired, decisions, SelectedProjections{})
}

func (uses HookAssetUses) afterSelection(desired HookAssetUses, decisions []AggregateDecision, selection SelectedProjections) HookAssetUses {
	if len(uses) == 0 {
		return nil
	}
	changed := make(map[topology.SubjectID]struct{})
	for _, document := range decisions {
		if document.IsBlocked() {
			continue
		}
		for _, subject := range document.MutatingSubjects() {
			if selection.Includes(subject) {
				changed[subject] = struct{}{}
			}
		}
	}

	remaining := make(HookAssetUses, len(uses))
	for asset, installed := range uses {
		remaining[asset] = nil
		for _, reference := range installed {
			if _, replaced := changed[reference.Hook]; !replaced {
				remaining[asset] = append(remaining[asset], reference)
			}
		}
		for _, reference := range desired[asset] {
			if _, adopted := changed[reference.Hook]; adopted {
				remaining[asset] = append(remaining[asset], reference)
			}
		}
	}
	return remaining
}
