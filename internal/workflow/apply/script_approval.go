package apply

import (
	"encoding/json"
	"slices"

	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

// Name the opaque domain keys explicitly. Serializing their unexported
// representation would make two different handlers indistinguishable.
type scriptApproval struct {
	Asset, Destination string
	Scope              target.Scope
	Before, After      *reconcile.ScriptSnapshot
	Work               *reconcile.ScriptFileWork
	Withdraw           []target.Target
	Hooks              []hookApproval
}

type hookApproval struct {
	Hook          string
	Target        target.Target
	Before, After *reconcile.HookRelationship
	Accept        bool
}

// Slice filtering can leave an allocated empty set. It must compare the
// same as a fresh decision with no targets in that role.
func approvalSnapshot(snapshot *reconcile.ScriptSnapshot) *reconcile.ScriptSnapshot {
	if snapshot == nil {
		return nil
	}
	s := *snapshot
	s.PreparedTargets = slices.Concat(s.PreparedTargets)
	s.LegacyTargets = slices.Concat(s.LegacyTargets)
	return &s
}

func scriptApprovals(changes []reconcile.HookAssetChange, release bool) []scriptApproval {
	var rows []scriptApproval
	for _, c := range changes {
		if c.Release != release {
			continue
		}
		row := scriptApproval{Asset: c.Asset.String(), Destination: c.Destination.String(), Scope: c.Scope, Before: approvalSnapshot(c.Before), After: approvalSnapshot(c.After), Work: c.FileWork, Withdraw: slices.Concat(c.WithdrawTargets)}
		for _, h := range c.Hooks {
			row.Hooks = append(row.Hooks, hookApproval{h.Hook.String(), h.Target, h.Before, h.After, h.AcceptsRequest})
		}
		rows = append(rows, row)
	}
	return rows
}

func pathApproval(planned commandPlan) (json.RawMessage, error) {
	rows := managedPathFingerprintRows(planned.assessment.Reconciliation.ManagedPaths())
	scripts := scriptApprovals(planned.result.ScriptChanges, false)
	if len(scripts) == 0 {
		return marshalApplyFingerprintProjection(rows)
	}
	return marshalApplyFingerprintProjection(struct {
		Paths      []managedPathFingerprintFacts
		WholeScope bool
		Scripts    []scriptApproval
	}{rows, planned.context.Selection.Unfiltered(), scripts})
}

// Dropping an acceptance can remove its State-only record. Compare the
// underlying file qualification here and the remaining transitions separately.
func remainingPathFacts(decisions []reconcile.ManagedPathDecision, selection reconcile.SelectedProjections) []managedPathFingerprintFacts {
	rows := managedPathFingerprintRows(decisions)
	for i, d := range decisions {
		if d.RecordsScriptWork() {
			rows[i].Kind = reconcile.ManagedPathNoOp
			rows[i].Reason = reconcile.ReasonAlreadyCurrent
			rows[i].Detail = ""
		}
	}
	return slices.DeleteFunc(rows, func(row managedPathFingerprintFacts) bool { return selection.Excludes(row.Subject) })
}
