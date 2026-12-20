package reconcile

import (
	"cmp"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type scriptImage struct {
	files map[realization.HookAssetAddress]*ScriptSnapshot
	hooks map[topology.SubjectID]bool
	uses  HookAssetUses
}

// ScriptInventory is the recorded population before a change. Keep the
// individual handler identities, even when several use one installation.
type ScriptInventory struct {
	Files    []durable.ManagedPathState
	Handlers []topology.SubjectID
}

func scriptState(state ScriptInventory, uses HookAssetUses) scriptImage {
	image := scriptImage{make(map[realization.HookAssetAddress]*ScriptSnapshot), make(map[topology.SubjectID]bool), uses}
	for _, row := range state.Files {
		snap := uses.Snapshot(row)
		image.files[realization.HookAssetAddress{Subject: row.Subject(), Destination: row.Destination()}] = &snap
	}
	for _, subject := range state.Handlers {
		image.hooks[subject] = true
	}
	return image
}

func ReleasedScripts(before, after ScriptInventory, installed HookAssetUses, retiring []PathRelease) []HookAssetChange {
	released := make(map[topology.SubjectID]bool)
	for _, row := range retiring {
		released[row.Subject()] = true
	}
	remaining := make(HookAssetUses)
	for asset, uses := range installed {
		for _, u := range uses {
			if !released[u.Hook] {
				remaining[asset] = append(remaining[asset], u)
			}
		}
	}
	return compareScripts(scriptState(before, installed), scriptState(after, remaining), nil, released, true)
}

func (result Result) ScriptChanges(state ScriptInventory, installed, desired HookAssetUses, allowDeferral bool) []HookAssetChange {
	return result.RemainingScriptChanges(state, installed, desired, allowDeferral, SelectedProjections{})
}

// RemainingScriptChanges projects the original approval after removing deferred
// transitions. It cannot introduce a new file action or withdrawal.
func (result Result) RemainingScriptChanges(state ScriptInventory, installed, desired HookAssetUses, allowDeferral bool, selection SelectedProjections) []HookAssetChange {
	before := scriptState(state, installed)
	after := scriptState(state, installed.afterSelection(desired, result.aggregates, selection))
	for _, d := range result.aggregates {
		if d.IsBlocked() {
			continue
		}
		for _, h := range d.MutatingSubjects() {
			if selection.Includes(h) {
				delete(after.hooks, h)
			}
		}
		for _, h := range d.DesiredContributions() {
			if selection.Includes(h.SubjectID()) {
				after.hooks[h.SubjectID()] = true
			}
		}
	}
	actions := make(map[realization.HookAssetAddress]ScriptDecision)
	for _, d := range result.managedPaths {
		script, ok := d.Script()
		if !ok || d.IsBlocked() || selection.Excludes(d.Subject()) {
			continue
		}
		addr := realization.HookAssetAddress{Subject: d.Subject(), Destination: d.Destination()}
		if old, exists := d.PreviousState(); exists && old.Destination() != d.Destination() {
			prior := realization.HookAssetAddress{Subject: old.Subject(), Destination: old.Destination()}
			delete(after.files, prior)
			actions[prior] = ScriptDecision{Withdrawn: script.Withdrawn}
			script.Withdrawn = nil
		}
		if selection.LimitsEffects() {
			script = script.remainder(selection, before.files[addr], after.uses.At(addr.Subject, addr.Destination))
		}
		if script.FileWork != nil {
			script.FileWork.KeepIfDeferred = allowDeferral && !script.FileWork.Coupled && len(script.Accepted) > 0
		}
		actions[addr] = script
		switch d.Kind() {
		case ManagedPathRemove, ManagedPathHandoff, ManagedPathRetireAbsent:
			delete(after.files, addr)
		default:
			snap := after.files[addr]
			if snap == nil {
				snap = &ScriptSnapshot{}
				after.uses.addRoles(snap, addr.Subject, addr.Destination)
				after.files[addr] = snap
			}
			snap.PreparedTargets, snap.LegacyTargets = script.Prepared, script.Legacy
		}
	}
	return compareScripts(before, after, actions, nil, false)
}

func (s ScriptDecision) remainder(selected SelectedProjections, before *ScriptSnapshot, remaining []HookAssetUse) ScriptDecision {
	s.Accepted = slices.DeleteFunc(s.Accepted, selected.Excludes)
	if before == nil {
		if len(s.Accepted) == 0 && s.FileWork != nil && !s.FileWork.Coupled {
			s.Prepared = s.FileWork.RequestTargets
		}
		return s
	}
	if len(before.LegacyTargets) != 0 {
		s.Withdrawn = slices.DeleteFunc(s.Withdrawn, func(t target.Target) bool {
			return slices.ContainsFunc(remaining, func(u HookAssetUse) bool { return u.Target == t && u.Use() != HookNo })
		})
	}
	s.Prepared = slices.DeleteFunc(slices.Clone(before.PreparedTargets), func(t target.Target) bool { return len(s.Accepted) > 0 || slices.Contains(s.Withdrawn, t) })
	s.Legacy = slices.DeleteFunc(slices.Clone(before.LegacyTargets), func(t target.Target) bool {
		return slices.Contains(s.Withdrawn, t) || slices.ContainsFunc(remaining, func(u HookAssetUse) bool { return u.Target == t && slices.Contains(s.Accepted, u.Hook) })
	})
	return s
}

func (image scriptImage) relations(a realization.HookAssetAddress) map[topology.SubjectID]HookAssetUse {
	result := make(map[topology.SubjectID]HookAssetUse)
	for _, u := range image.uses.At(a.Subject, a.Destination) {
		result[u.Hook] = u
	}
	return result
}

func (image scriptImage) relationship(h topology.SubjectID, u HookAssetUse) *HookRelationship {
	if !image.hooks[h] {
		return nil
	}
	return &u.HookRelationship
}

func compareScripts(before, after scriptImage, actions map[realization.HookAssetAddress]ScriptDecision, released map[topology.SubjectID]bool, release bool) []HookAssetChange {
	addresses := maps.Clone(before.files)
	maps.Copy(addresses, after.files)
	for _, image := range []scriptImage{before, after} {
		for subject, uses := range image.uses {
			for _, u := range uses {
				if u.Substitution == HookYes {
					addresses[realization.HookAssetAddress{Subject: subject, Destination: u.Destination}] = nil
				}
			}
		}
	}
	var changes []HookAssetChange
	for addr := range addresses {
		scope := target.ScopeProject
		if addr.Destination.ValidateScope(scope) != nil {
			scope = target.ScopeGlobal
		}
		action := actions[addr]
		row := HookAssetChange{Release: release, Asset: addr.Subject, Scope: scope, Destination: addr.Destination, Before: before.files[addr], After: after.files[addr], FileWork: action.FileWork, WithdrawTargets: action.Withdrawn}
		old, next := before.relations(addr), after.relations(addr)
		hooks := maps.Clone(old)
		maps.Copy(hooks, next)
		unmanaged := row.Before == nil && row.After == nil
		showSurvivors := (row.Before == nil) != (row.After == nil)
		for h := range old {
			if released[h] {
				showSurvivors = true
			}
		}
		for h, u := range hooks {
			a, b := old[h], next[h]
			accepting := slices.Contains(action.Accepted, h)
			if unmanaged {
				if (a.Substitution == HookYes) == (b.Substitution == HookYes) {
					continue
				}
			} else if !accepting && !showSurvivors && a.HookRelationship == b.HookRelationship && (len(a.UnmatchedPaths) > 0) == (len(b.UnmatchedPaths) > 0) {
				continue
			}
			row.Hooks = append(row.Hooks, HookChange{Hook: h, Target: u.Target, Before: before.relationship(h, a), After: after.relationship(h, b), AcceptsRequest: accepting})
		}
		if len(row.Hooks) == 0 && row.FileWork == nil && len(row.WithdrawTargets) == 0 && sameScriptSnapshot(row.Before, row.After) {
			continue
		}
		slices.SortFunc(row.Hooks, func(a, b HookChange) int {
			return cmp.Or(cmp.Compare(a.Hook.Key(), b.Hook.Key()), cmp.Compare(a.Target, b.Target))
		})
		changes = append(changes, row)
	}
	slices.SortFunc(changes, func(a, b HookAssetChange) int {
		return cmp.Or(cmp.Compare(a.Asset.Key(), b.Asset.Key()), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Destination.String(), b.Destination.String()))
	})
	return changes
}

func sameScriptSnapshot(a, b *ScriptSnapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.RetainInstallation == b.RetainInstallation && slices.Equal(a.PreparedTargets, b.PreparedTargets) && slices.Equal(a.LegacyTargets, b.LegacyTargets) && slices.Equal(a.SubstitutionTargets, b.SubstitutionTargets) && slices.Equal(a.ReferencingTargets, b.ReferencingTargets) && slices.Equal(a.CandidateTargets, b.CandidateTargets)
}
