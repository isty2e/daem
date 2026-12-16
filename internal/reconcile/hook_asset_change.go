package reconcile

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// HookEvidence answers one question at one address. No relationship and
// inadequate evidence are distinct even when neither requests file work.
type HookEvidence uint8

const (
	HookNo HookEvidence = iota
	HookYes
	HookUnknown
)

type HookRelationship struct {
	Substitution HookEvidence
	Reference    HookEvidence
}

func (r HookRelationship) Use() HookEvidence {
	if r.Substitution == HookYes || r.Reference == HookYes {
		return HookYes
	}
	if r.Substitution == HookUnknown || r.Reference == HookUnknown {
		return HookUnknown
	}
	return HookNo
}

// ScriptSnapshot projects roles for one managed installation, not a selection.
type ScriptSnapshot struct {
	RetainInstallation                                        bool
	PreparedTargets, LegacyTargets                            []target.Target
	SubstitutionTargets, ReferencingTargets, CandidateTargets []target.Target
}

func (s ScriptSnapshot) Targets() []target.Target {
	var result []target.Target
	for _, group := range [][]target.Target{s.PreparedTargets, s.LegacyTargets, s.SubstitutionTargets, s.ReferencingTargets} {
		result = append(result, group...)
	}
	slices.Sort(result)
	return slices.Compact(result)
}

type HookChange struct {
	Hook           topology.SubjectID
	Target         target.Target
	Before, After  *HookRelationship
	AcceptsRequest bool
}

type ScriptWorkKind string

const (
	ScriptCreate ScriptWorkKind = "create"
	ScriptAdopt  ScriptWorkKind = "adopt"
	ScriptRepair ScriptWorkKind = "repair"
)

type ScriptFileWork struct {
	Kind           ScriptWorkKind
	Coupled        bool
	RequestTargets []target.Target
	KeepIfDeferred bool
}

// HookAssetChange is the proposed transition for one installation in a phase.
// A nil side means unmanaged; a handler can gain or lose an input on its own.
type HookAssetChange struct {
	Release         bool
	Asset           topology.SubjectID
	Scope           target.Scope
	Destination     output.Destination
	Before, After   *ScriptSnapshot
	FileWork        *ScriptFileWork
	WithdrawTargets []target.Target
	Hooks           []HookChange
}

func (change HookAssetChange) Clone() HookAssetChange {
	clone := change
	clone.WithdrawTargets = slices.Clone(change.WithdrawTargets)
	if w := change.FileWork; w != nil {
		work := *w
		work.RequestTargets = slices.Clone(w.RequestTargets)
		clone.FileWork = &work
	}
	clone.Before = change.Before.clone()
	clone.After = change.After.clone()
	clone.Hooks = slices.Clone(change.Hooks)
	for i, h := range change.Hooks {
		if h.Before != nil {
			v := *h.Before
			clone.Hooks[i].Before = &v
		}
		if h.After != nil {
			v := *h.After
			clone.Hooks[i].After = &v
		}
	}
	return clone
}

func (s *ScriptSnapshot) clone() *ScriptSnapshot {
	if s == nil {
		return nil
	}
	return &ScriptSnapshot{RetainInstallation: s.RetainInstallation, PreparedTargets: slices.Clone(s.PreparedTargets), LegacyTargets: slices.Clone(s.LegacyTargets), SubstitutionTargets: slices.Clone(s.SubstitutionTargets), ReferencingTargets: slices.Clone(s.ReferencingTargets), CandidateTargets: slices.Clone(s.CandidateTargets)}
}

// Snapshot keeps unresolved evidence discoverable without assigning a user.
func (uses HookAssetUses) Snapshot(state durable.ManagedPathState) ScriptSnapshot {
	work, _ := state.HookAssetWork()
	snapshot := ScriptSnapshot{RetainInstallation: state.RetainsInstallation(), PreparedTargets: work.Prepared(), LegacyTargets: work.Legacy()}
	uses.addRoles(&snapshot, state.Subject(), state.Destination())
	return snapshot
}

func (uses HookAssetUses) addRoles(snapshot *ScriptSnapshot, subject topology.SubjectID, destination output.Destination) {
	for _, use := range uses[subject] {
		if use.Destination != destination {
			continue
		}
		if use.Substitution == HookYes {
			snapshot.SubstitutionTargets = append(snapshot.SubstitutionTargets, use.Target)
		}
		if use.Reference == HookYes {
			snapshot.ReferencingTargets = append(snapshot.ReferencingTargets, use.Target)
		}
		if len(use.UnmatchedPaths) > 0 || use.Reference == HookUnknown || use.Substitution == HookUnknown {
			snapshot.CandidateTargets = append(snapshot.CandidateTargets, use.Target)
		}
	}
	for _, ts := range []*[]target.Target{&snapshot.SubstitutionTargets, &snapshot.ReferencingTargets, &snapshot.CandidateTargets} {
		slices.Sort(*ts)
		*ts = slices.Compact(*ts)
	}
}
