package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

type ReferencedAsset struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// ReplacementOutput is text-free placement disclosure. The approved plan
// binds actual and desired content separately from this display summary.
type ReplacementOutput struct {
	Scope             target.Scope
	Members           []skillrepair.MemberChange
	InstalledBaseline observe.InstalledRelation
	File              string
	Referent          string
	Consumers         []target.Target
	Hooks             []HookConsumer
	Assets            []ReferencedAsset
	Companion         string
	Action            string
}

func replacementFileOutputs(planned commandPlan) ([]ReplacementOutput, error) {
	var outputs []ReplacementOutput
	for i, row := range planned.assessment.Reconciliation.ManagedPaths() {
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
		out := ReplacementOutput{Scope: row.Scope(), Action: action, Consumers: row.ConsumerTargets()}
		if len(planned.fileWitnesses) != 0 {
			if i >= len(planned.fileWitnesses) || planned.fileWitnesses[i].Subject != row.Subject().String() {
				return nil, fmt.Errorf("file placement differs from its approval evidence")
			}
			w := planned.fileWitnesses[i]
			out.File, out.Referent, out.Hooks = w.File, w.QualifiedFile, slices.Clone(w.Hooks)
		} else {
			request, auth, err := nativeWholeAuthorityRequestFor(planned.assessment.NativeApproval, row.Subject(), row.Destination())
			if err != nil {
				return nil, err
			}
			ref, _ := auth.Reference()
			out.File, out.Referent = request.Path, ref.Locator()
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
		out.InstalledBaseline = relation
		outputs = append(outputs, out)
	}
	return outputs, nil
}

func (plan *NativeReplacementPlan) FileDiffs(ctx context.Context) (DryRunDiffCollection, error) {
	return BuildDiffs(ctx, DryRunPlan{CommandResult: plan.prepared.CommandResult, planned: plan.prepared.lifecycle.planned})
}
