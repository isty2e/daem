package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

// ReplacementOutput is text-free placement disclosure. The approved plan
// binds actual and desired content separately from this display summary.
type ReplacementOutput struct {
	InstalledBaseline observe.InstalledRelation
	File              string
	Referent          string
	Consumers         []target.Target
	Action            string
}

func replacementFileOutputs(planned commandPlan) ([]ReplacementOutput, error) {
	var outputs []ReplacementOutput
	for _, row := range planned.assessment.Reconciliation.ManagedPaths() {
		if row.IsBlocked() {
			return nil, fmt.Errorf("selected file is blocked: %s", row.Reason())
		}
		action := "current"
		switch row.Kind() {
		case reconcile.ManagedPathCreate:
			action = "recreate"
		case reconcile.ManagedPathReplace:
			action = "replace"
		case reconcile.ManagedPathRecord:
			action = "record"
		case reconcile.ManagedPathNoOp:
		default:
			return nil, fmt.Errorf("unsupported selected file action")
		}
		request, auth, err := nativeWholeAuthorityRequestFor(planned.assessment.NativeApproval, row.Subject(), row.Destination())
		if err != nil {
			return nil, err
		}
		previous, recorded := row.PreviousState()
		if !recorded {
			return nil, fmt.Errorf("selected file lacks installed state")
		}
		relation := observe.BaselineUnavailable
		for _, seen := range planned.assessment.ManagedPathEvidence {
			if seen.Subject() == row.Subject() && seen.Destination() == row.Destination() {
				relation = seen.CompareInstalledHashes(previous.ContentHash(), row.DesiredHash())
				break
			}
		}
		ref, _ := auth.Reference()
		outputs = append(outputs, ReplacementOutput{InstalledBaseline: relation, File: request.Path, Referent: ref.Locator(), Action: action, Consumers: slices.Clone(row.ConsumerTargets())})
	}
	return outputs, nil
}

func (plan *NativeReplacementPlan) FileDiffs(ctx context.Context) (DryRunDiffCollection, error) {
	return BuildDiffs(ctx, DryRunPlan{CommandResult: plan.prepared.CommandResult, planned: plan.prepared.lifecycle.planned})
}
