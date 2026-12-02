package clipresent

import (
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
)

// Selected journals disclose the affected placement and (for a
// copied skill) shipped member names. Neither exposes the saved file images.
type selectedRecovery interface {
	OperationID() string
	OperationDir() string
	FinalizeOnly() bool
	HasErrors() bool
	Targets() []journal.SelectedRecoveryTarget
}

func selectedRecoveryClassification(plan selectedRecovery, targets []journal.SelectedRecoveryTarget) recovery.Classification {
	if plan.FinalizeOnly() {
		return recovery.ClassificationCleanAfter
	}
	if len(targets) == 0 {
		return recovery.ClassificationCleanBefore
	}
	return recovery.ClassificationNeedsRollback
}

func printSelectedRecoverPlan(out io.Writer, p selectedRecovery, options HumanOptions) {
	targets := p.Targets()
	fmt.Fprintf(out, "recover: %s\noperation: %s\n", selectedRecoveryClassification(p, targets), Escape(p.OperationID()))
	if options.Verbose {
		fmt.Fprintf(out, "operation directory: %s\n", humanErrorDetail(p.OperationDir()))
	}
	for _, o := range targets {
		if !o.Subject.IsZero() {
			fmt.Fprintf(out, "restore %s in %s (targets: %v; other entries are retained)\n", humanErrorDetail(o.Subject.String()), humanErrorDetail(o.Path), o.Consumers)
		} else {
			fmt.Fprintf(out, "restore %s (targets: %v)\n", humanErrorDetail(o.Path), o.Consumers)
		}
		for _, name := range o.Members {
			fmt.Fprintf(out, "  member: %s\n", humanErrorDetail(name))
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, "retire the journal without rewriting host files")
	}
}

func selectedRecoveryJSON(mode, phase, fence string, p selectedRecovery) (recoveryPlanJSONOutput, error) {
	targets := p.Targets()
	classification := selectedRecoveryClassification(p, targets)
	actions := make([]recoveryPlanJSONAction, 0, len(targets)+1)
	for _, o := range targets {
		if err := checkExactDisclosureIdentifier("recovery destination", o.Destination); err != nil {
			return recoveryPlanJSONOutput{}, err
		}
		for _, member := range o.Members {
			if err := checkExactDisclosureIdentifier("recovery member", member); err != nil {
				return recoveryPlanJSONOutput{}, err
			}
		}
		action := recoveryPlanJSONAction{Kind: "restore_selected_file", Destination: o.Destination, Scope: string(o.Scope), Members: o.Members}
		if !o.Subject.IsZero() {
			if err := checkExactDisclosureIdentifier("recovery subject", o.Subject.String()); err != nil {
				return recoveryPlanJSONOutput{}, err
			}
			action.Kind = "restore_selected_contribution"
			action.Subject = planJSONSubjectFor(o.Subject)
		}
		if len(o.Members) != 0 {
			action.Kind = "restore_skill_members"
		}
		for _, c := range o.Consumers {
			action.Targets = append(action.Targets, string(c))
		}
		actions = append(actions, action)
	}
	actions = append(actions, recoveryPlanJSONAction{Kind: string(recovery.ActionKindCleanup)})
	return recoveryPlanJSONOutput{SchemaVersion: contractversion.RecoveryJSON, Command: "recover", Mode: mode, Phase: phase, AuthorityKind: journal.RecoveryAuthorityActiveJournal, OperationID: p.OperationID(), OperationDir: p.OperationDir(), Classification: string(classification), ActionCount: len(actions), HasErrors: p.HasErrors(), Actions: actions, CleanupObligations: []recoveryCleanupObligationOutput{}, ContinuingFileSetFence: fence}, nil
}
