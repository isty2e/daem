package clipresent

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/reconcile"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

func printScriptPlan(output io.Writer, changes []reconcile.HookAssetChange) {
	for _, row := range hookAssetUseRows(changes) {
		printScriptChange(output, row, "planned")
	}
}

// PrintScriptResults keeps the final plan separate from the evidence of execution.
func PrintScriptResults(output io.Writer, result applyworkflow.CommandResult, failed bool) {
	for _, row := range hookAssetUseRows(result.ScriptChanges) {
		outcome := "applied"
		if failed {
			outcome = "planned; completion unconfirmed"
			progress := result.PathReleaseProgress
			switch {
			case row.Phase == "release" && progress.Settled():
				outcome = "settled"
			case row.Phase == "release" && !progress.Attempted():
				outcome = "planned; not attempted"
			case row.Phase == "reconcile" && !result.RemainderAttempted:
				outcome = "planned; not attempted"
			}
		}
		printScriptChange(output, row, outcome)
	}
}

func printScriptChange(output io.Writer, row hookAssetUseJSON, outcome string) {
	fmt.Fprintf(output, "  Hook script %s (%s, %s; %s): %s\n", Escape(row.ResourceID), row.Scope, row.Phase, outcome, Quote(row.Destination))
	if work := row.FileWork; work != nil {
		fmt.Fprintf(output, "    File: %s (%s); requested by %s.\n", work.Kind, work.Dependency, strings.Join(work.RequestTargets, ", "))
		switch {
		case work.KeepIfDeferred:
			fmt.Fprintln(output, "    If all requesting hooks wait, this file work can still proceed on its own with consent to defer.")
		case work.Dependency == "coupled":
			fmt.Fprintln(output, "    File work requires the related hook changes to proceed together.")
		case slices.ContainsFunc(row.Hooks, func(h hookChangeJSON) bool { return h.AcceptsRequest }):
			fmt.Fprintln(output, "    No separate file work if all requesting hooks are deferred.")
		}
	}
	if len(row.WithdrawTargets) > 0 {
		fmt.Fprintf(output, "    Independent withdrawal: %s\n", strings.Join(row.WithdrawTargets, ", "))
	}
	fmt.Fprintf(output, "    Before: %s\n    After:  %s\n", scriptStateText(row.Before), scriptStateText(row.After))
	for _, hook := range row.Hooks {
		fmt.Fprintf(output, "    %s (%s): %s -> %s", Escape(hook.ResourceID), hook.Target, relationshipText(hook.Before), relationshipText(hook.After))
		if hook.AcceptsRequest {
			fmt.Fprint(output, "; accepts request")
		}
		if row.Phase == "release" && hook.After == nil && hook.Before != nil && hook.Before.Reference == nil {
			fmt.Fprint(output, "; this hook may still need this file after release")
		}
		fmt.Fprintln(output)
	}
}

func scriptStateText(snapshot *scriptSnapshotJSON) string {
	if snapshot == nil {
		return "unmanaged"
	}
	text := "managed" + snapshot.scriptRolesJSON.text()
	if snapshot.RetainInstallation {
		text += "; daem must leave the file on disk when management ends"
	}
	return text
}

func (roles scriptRolesJSON) text() string {
	var text strings.Builder
	for _, role := range []struct {
		label   string
		targets []string
	}{
		{"open preparation (selectable by target)", roles.PreparedTargets},
		{"legacy coverage (selectable by target, users unknown)", roles.LegacyTargets},
		{"verified substitutions", roles.SubstitutionTargets},
		{"verified references", roles.ReferencingTargets},
		{"candidates (not proof of use)", roles.CandidateTargets},
	} {
		if len(role.targets) > 0 {
			fmt.Fprintf(&text, "; %s: %s", role.label, strings.Join(role.targets, ", "))
		}
	}
	return text.String()
}

func relationshipText(relationship *hookRelationshipJSON) string {
	if relationship == nil {
		return "unmanaged"
	}
	return "substitution=" + evidenceText(relationship.Substitution) + ", reference=" + evidenceText(relationship.Reference)
}

func evidenceText(evidence *bool) string {
	if evidence == nil {
		return "unknown"
	}
	if *evidence {
		return "yes"
	}
	return "no"
}
