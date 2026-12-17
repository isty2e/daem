package reconcile

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

// ScriptPhase relates one operation's handler transitions to exact installations.
type ScriptPhase struct {
	Installed, Remaining HookAssetUses
	Targets              SelectedTargets
	Selection            SelectedProjections
	demand               map[topology.SubjectID][]scriptRequest
}

type scriptRequest struct {
	hook               topology.SubjectID
	target             target.Target
	qualifies, changes bool
}

func NewScriptPhase(model topologyhook.Model, installed, desired HookAssetUses, docs []AggregateDecision, targets SelectedTargets, selection SelectedProjections) ScriptPhase {
	phase := ScriptPhase{Installed: installed, Remaining: installed.After(desired, docs), Targets: targets, Selection: selection, demand: make(map[topology.SubjectID][]scriptRequest)}
	qualified := make(map[topology.SubjectID]bool)
	changed := make(map[topology.SubjectID]bool)
	for _, d := range docs {
		if d.IsBlocked() {
			continue
		}
		for _, s := range d.MutatingSubjects() {
			changed[s] = true
		}
		for _, item := range d.DesiredContributions() {
			qualified[item.SubjectID()] = true
		}
	}
	for _, h := range model.Projections() {
		id := h.SubjectID()
		for _, a := range model.AssetSubjectsOf(id) {
			phase.demand[a] = append(phase.demand[a], scriptRequest{id, h.Target(), qualified[id] && selection.Includes(id) && targets.Contains(h.Target()), changed[id]})
		}
	}
	return phase
}

// ScriptDecision separates the file action, the record change and the host
// conflicts of each physical endpoint. Reuse does not start a preparation.
type ScriptDecision struct {
	Prepared, Legacy, Withdrawn []target.Target
	Accepted                    []topology.SubjectID
	Hosts, PreviousHosts        []target.Target
	FileWork                    *ScriptFileWork
	WithdrawalOnly              bool
	NeedsDeparture              bool
}

func (s ScriptDecision) clone() ScriptDecision {
	s.Prepared = slices.Clone(s.Prepared)
	s.Legacy = slices.Clone(s.Legacy)
	s.Withdrawn = slices.Clone(s.Withdrawn)
	s.Accepted = slices.Clone(s.Accepted)
	s.Hosts = slices.Clone(s.Hosts)
	s.PreviousHosts = slices.Clone(s.PreviousHosts)
	if s.FileWork != nil {
		work := *s.FileWork
		work.RequestTargets = slices.Clone(work.RequestTargets)
		s.FileWork = &work
	}
	return s
}

func sortedScriptTargets(ts []target.Target) []target.Target {
	slices.Sort(ts)
	return slices.Compact(ts)
}

func (phase ScriptPhase) hosts(subject topology.SubjectID, dest output.Destination, previous *durable.ManagedPathState, requests []target.Target) []target.Target {
	hosts := slices.Clone(requests)
	if previous != nil {
		w, _ := previous.HookAssetWork()
		hosts = append(hosts, w.Prepared()...)
		hosts = append(hosts, w.Legacy()...)
	}
	for _, uses := range []HookAssetUses{phase.Installed, phase.Remaining} {
		for _, u := range uses.At(subject, dest) {
			if u.Use() != HookNo {
				hosts = append(hosts, u.Target)
			}
		}
	}
	return sortedScriptTargets(hosts)
}

func (phase ScriptPhase) Requests(subject topology.SubjectID, selected []target.Target) []target.Target {
	if !phase.Selection.Restricted() {
		return selected
	}
	var named []target.Target
	for _, r := range phase.demand[subject] {
		if phase.Selection.Includes(r.hook) && slices.Contains(selected, r.target) {
			named = append(named, r.target)
		}
	}
	if len(named) == 0 {
		return selected
	}
	return sortedScriptTargets(named)
}

// ScriptExit answers whether this operation can end the old period of management.
type ScriptExit struct {
	Retire  bool
	Blocked string
}

func (phase ScriptPhase) continuing(state durable.ManagedPathState, active []target.Target) (ScriptDecision, ScriptExit) {
	before := phase.Installed.At(state.Subject(), state.Destination())
	after := phase.Remaining.At(state.Subject(), state.Destination())
	work, _ := state.HookAssetWork()
	s := ScriptDecision{Prepared: work.Prepared(), Legacy: work.Legacy(), Hosts: phase.hosts(state.Subject(), state.Destination(), &state, nil)}

	var survivor, uncertain, departure, maybeDeparture, samePath bool
	remaining := make(map[topology.SubjectID]HookEvidence, len(after))
	paths := make(map[string]bool)
	for _, u := range after {
		use := u.Use()
		remaining[u.Hook] = use
		survivor = survivor || use == HookYes
		uncertain = uncertain || use == HookUnknown
		for _, path := range u.UnmatchedPaths {
			paths[path] = true
		}
	}

	// A redirected path survives a rename or a move between handlers.
	// Only the path itself can show that the last structural link is gone.
	for _, old := range before {
		if remaining[old.Hook] != HookNo {
			continue
		}
		unchanged := slices.ContainsFunc(old.UnmatchedPaths, func(p string) bool { return paths[p] })
		departure = departure || old.Use() == HookYes
		samePath = samePath || unchanged
		maybeDeparture = maybeDeparture || old.Use() == HookUnknown || len(old.UnmatchedPaths) != 0 && !unchanged
	}

	if !phase.Selection.Restricted() {
		withdraw := func(t target.Target) bool {
			if !phase.Targets.Contains(t) || slices.Contains(active, t) {
				return false
			}
			if len(work.Legacy()) > 0 && slices.ContainsFunc(after, func(u HookAssetUse) bool { return u.Target == t && u.Use() != HookNo }) {
				return false
			}
			s.Withdrawn = append(s.Withdrawn, t)
			return true
		}
		s.Prepared = slices.DeleteFunc(s.Prepared, withdraw)
		s.Legacy = slices.DeleteFunc(s.Legacy, withdraw)
	}
	if survivor || len(active) != 0 || len(s.Prepared)+len(s.Legacy) != 0 {
		return s, ScriptExit{}
	}
	final := len(s.Withdrawn) != 0
	// A narrow retry must still be able to select this installation.
	s.NeedsDeparture = !phase.Targets.WholeScope() && !final && (departure || maybeDeparture)
	if !phase.Targets.WholeScope() && !departure && !final {
		if maybeDeparture {
			return s, ScriptExit{Blocked: "an uncertain former user cannot select script retirement; reconcile the whole scope"}
		}
		return s, ScriptExit{}
	}
	if uncertain || samePath && !departure && !final {
		return s, ScriptExit{Blocked: "an unresolved managed hook path prevents retiring this script"}
	}
	return s, ScriptExit{Retire: true}
}

func (phase ScriptPhase) Cleanup(state durable.ManagedPathState, active []target.Target) (ScriptDecision, ScriptExit) {
	return phase.continuing(state, active)
}

// Supply starts a new period only for an entry. A repair continues the old
// one; an acceptance consumes an entire preparation but only its own legacy target.
func (phase ScriptPhase) Supply(subject topology.SubjectID, dest output.Destination, previous *durable.ManagedPathState, active, requests []target.Target, kind ManagedPathDecisionKind) (ScriptDecision, ScriptExit) {
	var s ScriptDecision
	entering := previous == nil || previous.Destination() != dest
	if previous != nil {
		if entering {
			old, exit := phase.continuing(*previous, nil)
			s.NeedsDeparture = old.NeedsDeparture
			if !exit.Retire {
				if exit.Blocked == "" {
					exit.Blocked = "the previous script is still in use or its retirement is outside this selection"
					for _, user := range phase.Remaining.At(previous.Subject(), previous.Destination()) {
						if user.Use() == HookYes {
							exit.Blocked = fmt.Sprintf("installed hooks on %s still use %q (%s)", user.Target, previous.Destination(), user.Hook)
							break
						}
					}
				}
				return old, exit
			}
			s.PreviousHosts = old.Hosts
			s.Withdrawn = old.Withdrawn
		} else {
			s, _ = phase.continuing(*previous, active)
		}
	}
	var at *durable.ManagedPathState
	if !entering {
		at = previous
	}
	s.Hosts = phase.hosts(subject, dest, at, requests)
	var acceptedTargets []target.Target
	namedHandler := false
	for _, r := range phase.demand[subject] {
		if !r.qualifies || !slices.Contains(requests, r.target) {
			continue
		}
		namedHandler = true
		if !r.changes && (phase.Selection.Restricted() || (!entering && len(s.Prepared) == 0)) {
			continue
		}
		s.Accepted = append(s.Accepted, r.hook)
		acceptedTargets = append(acceptedTargets, r.target)
	}
	slices.SortFunc(s.Accepted, topology.CompareSubjectID)
	s.Accepted = slices.Compact(s.Accepted)
	if len(s.Accepted) != 0 {
		s.Prepared = nil
		s.Legacy = slices.DeleteFunc(s.Legacy, func(t target.Target) bool { return slices.Contains(acceptedTargets, t) })
	} else if entering {
		s.Prepared = slices.Clone(requests)
	}
	if entering || kind == ManagedPathCreate {
		work := ScriptCreate
		if !entering {
			work = ScriptRepair
		} else if kind == ManagedPathRecord {
			work = ScriptAdopt
		}
		s.FileWork = &ScriptFileWork{Kind: work, RequestTargets: slices.Clone(requests), Coupled: entering && previous != nil || phase.Selection.Restricted() && namedHandler}
	}
	return s, ScriptExit{}
}

func (s ScriptDecision) ChangesEvidence(state durable.ManagedPathState) bool {
	old, current := state.HookAssetWork()
	return !current && len(s.Accepted) > 0 || !slices.Equal(old.Prepared(), s.Prepared) || !slices.Equal(old.Legacy(), s.Legacy)
}

func (s ScriptDecision) Record(state durable.ManagedPathState) (durable.ManagedPathState, error) {
	return state.WithHookAssetWork(s.Prepared, s.Legacy)
}

func (d ManagedPathDecision) Script() (ScriptDecision, bool) {
	s := d.facts().script
	if s == nil {
		return ScriptDecision{}, false
	}
	return s.clone(), true
}

// RecordsScriptWork is a change of obligations under the same file baseline.
func (d ManagedPathDecision) RecordsScriptWork() bool {
	s, ok := d.Script()
	if !ok || d.Kind() != ManagedPathRecord || s.FileWork != nil {
		return false
	}
	old, exists := d.PreviousState()
	return exists && old.Destination() == d.Destination() && old.ContentHash() == d.DesiredHash() && old.PermissionPolicy() == d.PermissionPolicy() && old.FileMode() == d.DesiredFileMode() && old.ContentKind() == d.ContentKind()
}

func (d ManagedPathDecision) PhysicalTargets(previous bool) []target.Target {
	if s, ok := d.Script(); ok {
		if previous {
			return s.PreviousHosts
		}
		return s.Hosts
	}
	if old, ok := d.PreviousState(); ok && previous {
		return old.ConsumerTargets()
	}
	return d.PlacementConsumers()
}
