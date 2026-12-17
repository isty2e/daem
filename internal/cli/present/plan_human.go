package clipresent

import (
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

// PrintPlanResultWithOptions renders every applied reconciliation decision.
func PrintPlanResultWithOptions(output io.Writer, planResult reconcile.Result, options HumanOptions, deferred []applyworkflow.DeferredOutput) {
	printPlanResult(output, planResult, options, false, deferred)
}

func printPlanResult(output io.Writer, planResult reconcile.Result, options HumanOptions, compact bool, deferred []applyworkflow.DeferredOutput) {
	printNativeNarrowingActions(output, planResult.NativeNarrowings(), options)
	decisions := sortedHumanRows(retainedApplyDecisions(planResult.MutatingDecisions(), deferred), humanDecisionOrder)
	if len(decisions) == 0 {
		return
	}
	if compact {
		printCompactManagedChanges(output, decisions, true)
	} else {
		fmt.Fprintf(output, "output results: %s\n", CountLabel(len(decisions), "output entry", "output entries"))
		if options.Verbose {
			printVerboseDecisionRows(output, decisions)
			return
		}
		counts := make(map[string]int)
		for _, decision := range decisions {
			counts[decisionLabel(decision)]++
		}
		for _, label := range []string{
			"add managed output", "update managed output", "remove managed output",
			"manage existing matching output", "update managed ownership", piMCPUpgradeLabel, "record managed output",
			absentRetirementLabel, absentRelocationLabel, "blocked",
		} {
			if counts[label] != 0 {
				fmt.Fprintf(output, "  %s: %d\n", label, counts[label])
			}
		}
	}
	var ambiguous map[topology.SubjectID]bool
	if compact {
		ambiguous = ambiguousProjectionLocations(decisions)
	}
	for _, group := range groupHumanDecisions(decisions, options) {
		if group.native {
			first, _ := group.decisions[0].Aggregate()
			printNativeGroupHeader(output, first)
			for _, decision := range group.decisions {
				row, _ := decision.Aggregate()
				printNativeGroupKey(output, row, completedAggregateLabel(row))
			}
			continue
		}
		decision := group.decisions[0]
		if managedPath, ok := decision.ManagedPath(); ok {
			if compact {
				if compactManagedVerb(managedPath, true) == "" {
					printManagedResourceDecision(output, managedPath, options, projectionCompletion, ambiguous[managedPath.Subject()])
				}
			} else {
				printManagedPathRows(output, []reconcile.ManagedPathDecision{managedPath}, options)
			}
			continue
		}
		aggregate, _ := decision.Aggregate()
		if compact {
			printAggregateResourcePlan(output, aggregate, options, projectionCompletion, ambiguous[aggregate.Subject()])
		} else {
			printAggregateRows(output, []reconcile.AggregateSubjectDecision{aggregate}, options)
		}
	}
}

func decisionLabel(decision reconcile.Decision) string {
	if managedPath, ok := decision.ManagedPath(); ok {
		return managedPathLabel(managedPath)
	}
	aggregate, _ := decision.Aggregate()
	return aggregateLabel(aggregate)
}

func printVerboseDecisionRows(output io.Writer, decisions []reconcile.Decision) {
	for _, decision := range decisions {
		if managedPath, ok := decision.ManagedPath(); ok {
			printVerboseManagedPathRows(output, []reconcile.ManagedPathDecision{managedPath})
			continue
		}
		aggregate, _ := decision.Aggregate()
		printVerboseAggregateRows(output, []reconcile.AggregateSubjectDecision{aggregate})
	}
}

func printAggregateRows(output io.Writer, decisions []reconcile.AggregateSubjectDecision, options HumanOptions) {
	if options.Verbose {
		printVerboseAggregateRows(output, decisions)
		return
	}
	for _, decision := range decisions {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		fmt.Fprintf(
			output,
			"  %s %s=%s target=%s scope=%s\n",
			aggregateLabel(decision),
			identityLabel,
			Quote(identityValue),
			Escape(string(decision.Target())),
			Escape(string(decision.Scope())),
		)
		printNativeKeyLocation(output, decision)
		printAggregateDetail(output, decision)
	}
}

const piMCPUpgradeLabel = "upgrade management record (entry unchanged)"

func isPiMCPDecision(decision reconcile.AggregateSubjectDecision) bool {
	return topologymcp.IsProjectionFor(target.TargetPi, decision.Scope(), decision.Subject())
}

func printAggregateDetail(output io.Writer, decision reconcile.AggregateSubjectDecision) {
	if decision.IsBlocked() {
		fmt.Fprintf(output, "    blocked: %s\n", actionReasonLabel(decision.Reason()))
		if isPiMCPDecision(decision) && decision.Detail() != "" {
			fmt.Fprintln(output, "    detail: "+Escape(decision.Detail()))
		}
	} else if decision.Kind() == reconcile.AggregateRemove && !decision.RetiresAbsentOutput() && decision.Detail() != "" {
		if isPiMCPDecision(decision) {
			fmt.Fprintln(output, "    detail: "+reconcile.PiMCPRemovalNotice)
		} else {
			fmt.Fprintln(output, "    detail: removal may change the effective host definition; runtime absence is not claimed")
		}
	}
}

func printVerboseAggregateRows(output io.Writer, decisions []reconcile.AggregateSubjectDecision) {
	for _, decision := range decisions {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		label := aggregatePublicKind(decision)
		if decision.RetiresAbsentOutput() {
			label = absentRetirementLabel
		}
		fmt.Fprintf(
			output,
			"%s %s=%s target=%s scope=%s destination=%s content_path=%s reason=%s",
			label,
			identityLabel,
			Quote(identityValue),
			Escape(string(decision.Target())),
			Escape(string(decision.Scope())),
			Quote(decision.Destination().String()),
			Quote(decision.Contract().Address().KeyPath().String()),
			Escape(string(decision.Reason())),
		)
		if _, isMCP := topologymcp.ServerID(decision.Subject()); isMCP {
			fmt.Fprintf(output, " subject=%s", Quote(decision.Subject().String()))
		}
		if decision.Detail() != "" {
			fmt.Fprintf(output, " detail=%s", Quote(decision.Detail()))
		}
		fmt.Fprintln(output)
	}
}

func aggregatePublicKind(decision reconcile.AggregateSubjectDecision) string {
	if decision.RetiresAbsentOutput() {
		if _, _, nativeKey := topologyprojection.AgentConfigKeyIdentity(decision.Subject()); !nativeKey {
			return "record"
		}
	}
	switch decision.Kind() {
	case reconcile.AggregateBlocked:
		return "error"
	case reconcile.AggregateReplace:
		return "update"
	case reconcile.AggregateRemove:
		return "delete"
	default:
		return string(decision.Kind())
	}
}

func projectionIdentityLabel(subject topology.SubjectID) (string, string) {
	if name, isMCP := topologymcp.ServerID(subject); isMCP {
		return "resource", ResourceReference(entity.KindMCPServer, name)
	}
	if entityID, ok := topologyprojection.EntityID(subject); ok {
		return "resource", ResourceReference(entityID.Kind(), entityID.Name())
	}
	if id, _, native := topologyprojection.AgentConfigKeyIdentity(subject); native {
		return "resource", ResourceReference(id.Kind(), id.Name())
	}
	return "subject", subjectString(*planJSONSubjectFor(subject))
}

const (
	absentRetirementLabel = "retire management of missing output"
	absentRelocationLabel = "create at the new path and retire management of the absent file"
)

func aggregateLabel(decision reconcile.AggregateSubjectDecision) string {
	if decision.RetiresAbsentOutput() {
		return absentRetirementLabel
	}
	if decision.Kind() == reconcile.AggregateRecord {
		switch decision.Reason() {
		case reconcile.ReasonManagedExisting:
			return "manage existing matching output"
		case reconcile.ReasonStateStale:
			if decision.UpgradesPiMCP() {
				return piMCPUpgradeLabel
			}
			return "update managed ownership"
		}
	}
	switch decision.Kind() {
	case reconcile.AggregateCreate:
		return "add managed output"
	case reconcile.AggregateReplace:
		return "update managed output"
	case reconcile.AggregateRemove:
		return "remove managed output"
	case reconcile.AggregateRecord:
		return "record managed output"
	case reconcile.AggregateNoOp:
		return "up to date"
	case reconcile.AggregateBlocked:
		return "blocked"
	default:
		return string(decision.Kind())
	}
}

func printManagedPathRows(output io.Writer, decisions []reconcile.ManagedPathDecision, options HumanOptions) {
	if options.Verbose {
		printVerboseManagedPathRows(output, decisions)
		return
	}
	for _, decision := range decisions {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		targetLabel, targetValue := managedPathTargetLabel(decision)
		fmt.Fprintf(
			output,
			"  %s %s=%s %s=%s scope=%s\n",
			managedPathDescription(decision),
			identityLabel,
			Quote(identityValue),
			targetLabel,
			Escape(targetValue),
			Escape(string(decision.Scope())),
		)
		fmt.Fprint(output, managedParticipation(decision))
		if decision.IsBlocked() {
			fmt.Fprintf(output, "    blocked: %s\n", managedPathBlockReason(decision))
		}
	}
}

func printVerboseManagedPathRows(output io.Writer, decisions []reconcile.ManagedPathDecision) {
	for _, decision := range decisions {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		targetLabel, targetValue := managedPathTargetLabel(decision)
		label := managedPathPublicKind(decision)
		if decision.Kind() == reconcile.ManagedPathRetireAbsent {
			label = absentRetirementLabel
		}
		fmt.Fprintf(
			output,
			"%s %s=%s %s=%s scope=%s destination=%s mode=%s reason=%s",
			label,
			identityLabel,
			Quote(identityValue),
			targetLabel,
			Escape(targetValue),
			Escape(string(decision.Scope())),
			Quote(decision.Destination().String()),
			Escape(string(decision.PlacementMode())),
			Escape(string(decision.Reason())),
		)
		if decision.Detail() != "" {
			fmt.Fprintf(output, " detail=%s", Quote(decision.Detail()))
		}
		if safety, ok := managedPathSafetyState(decision); ok {
			fmt.Fprintf(output, " safety=%s", safety)
		}
		if decision.RemovesAdditionalEntries() {
			fmt.Fprintf(output, " note=%s", Quote(skillTreeRemovalNotice))
		}
		if decision.PermissionPolicy() != "" {
			fmt.Fprintf(output, " permission_policy=%s", decision.PermissionPolicy())
			if decision.PermissionPolicy() != "none" && decision.Kind() != reconcile.ManagedPathRetireAbsent && decision.Kind() != reconcile.ManagedPathHandoff {
				fmt.Fprintf(output, " desired_file_mode=%04o", decision.DesiredFileMode().Perm())
				if script, ok := decision.Script(); !ok || !script.WithdrawalOnly || decision.LiveHash() != "" {
					fmt.Fprintf(output, " live_file_mode=%04o", decision.LiveFileMode().Perm())
				}
			}
		}
		fmt.Fprintln(output)
		fmt.Fprint(output, pathParticipation(decision))
	}
}

func managedParticipation(decision reconcile.ManagedPathDecision) string {
	if script, ok := decision.Script(); ok && script.WithdrawalOnly && !decision.IsBlocked() {
		return "    " + Escape(decision.Detail()) + "\n"
	}
	return pathParticipation(decision)
}

func pathParticipation(decision reconcile.ManagedPathDecision) string {
	uses, before := decision.Uses(), decision.PreviousUses()
	if len(uses) < 2 && len(before) == 0 && len(decision.MoveSources()) == 0 && !decision.RequiresExplicitAdoption() {
		return ""
	}
	var lines strings.Builder
	if old, ok := decision.PreviousState(); ok && len(before) != 0 {
		writePathUses(&lines, old.Destination().String(), before)
	}
	writePathUses(&lines, decision.Destination().String(), uses)
	return lines.String()
}

func writePathUses(output io.Writer, destination string, uses []reconcile.PathUse) {
	var selected, requested, recorded, excluded []string
	for _, use := range uses {
		name := string(use.Target)
		if use.Selected {
			selected = append(selected, name)
		}
		if use.Requested {
			requested = append(requested, name)
		}
		if use.Recorded {
			recorded = append(recorded, name)
		}
		switch use.Exclusion {
		case reconcile.ExcludedHere:
			excluded = append(excluded, name)
		case reconcile.ExcludedRecorded:
			excluded = append(excluded, name+" (previously recorded here)")
		case reconcile.ExcludedPossible:
			excluded = append(excluded, name+" (destination unknown)")
		}
	}
	names := func(group []string) string {
		if len(group) == 0 {
			return "none"
		}
		return strings.Join(group, ", ")
	}
	fmt.Fprintf(output, "    %s: selected %s; requested %s; recorded before %s", Escape(destination), names(selected), names(requested), names(recorded))
	if len(excluded) > 0 {
		fmt.Fprint(output, "; excluded "+names(excluded))
	}
	fmt.Fprintln(output)
}

func managedPathPublicKind(decision reconcile.ManagedPathDecision) string {
	switch decision.Kind() {
	case reconcile.ManagedPathBlocked:
		return "error"
	case reconcile.ManagedPathReplace:
		return "update"
	case reconcile.ManagedPathRemove:
		return "delete"
	case reconcile.ManagedPathRetireAbsent, reconcile.ManagedPathHandoff:
		return "record"
	default:
		return string(decision.Kind())
	}
}

// A departing target can be the only selected user. The consumers left
// after the change would name the opposite side of that operation.
func managedPathRowTargets(decision reconcile.ManagedPathDecision) []target.Target {
	if script, ok := decision.Script(); ok && script.WithdrawalOnly {
		return script.Withdrawn
	}
	var selected []target.Target
	for _, use := range decision.Uses() {
		if use.Selected && (use.Requested || use.Recorded) {
			selected = append(selected, use.Target)
		}
	}
	if len(selected) != 0 {
		return selected
	}
	return decision.PlacementConsumers()
}

func managedPathTargetLabel(decision reconcile.ManagedPathDecision) (string, string) {
	consumers := managedPathRowTargets(decision)
	values := targetStrings(consumers)
	if len(values) == 1 {
		return "target", values[0]
	}
	return "targets", strings.Join(values, ",")
}

const skillTreeRemovalNotice = "files not shipped with the skill are removed with the old installation"

func managedPathDescription(decision reconcile.ManagedPathDecision) string {
	label := managedPathLabel(decision)
	if decision.RemovesAdditionalEntries() {
		return label + "; " + skillTreeRemovalNotice
	}
	return label
}

func managedPathLabel(decision reconcile.ManagedPathDecision) string {
	if decision.Kind() == reconcile.ManagedPathReplace && decision.HandsOffPrevious() {
		return "install new script and leave previous script in place"
	}
	if decision.RetiresAbsentPrevious() {
		return absentRelocationLabel
	}
	if decision.Kind() == reconcile.ManagedPathRecord {
		switch decision.Reason() {
		case reconcile.ReasonManagedExisting:
			return "manage existing matching output"
		case reconcile.ReasonStateStale:
			return "update managed ownership"
		}
	}
	switch decision.Kind() {
	case reconcile.ManagedPathCreate:
		return "add managed output"
	case reconcile.ManagedPathReplace:
		return "update managed output"
	case reconcile.ManagedPathRemove:
		return "remove managed output"
	case reconcile.ManagedPathHandoff:
		return "stop managing installed script"
	case reconcile.ManagedPathRetireAbsent:
		return absentRetirementLabel
	case reconcile.ManagedPathRecord:
		return "record managed output"
	case reconcile.ManagedPathNoOp:
		return "up to date"
	case reconcile.ManagedPathBlocked:
		return "blocked"
	default:
		return string(decision.Kind())
	}
}

func managedPathBlockReason(decision reconcile.ManagedPathDecision) string {
	switch decision.Reason() {
	case reconcile.ReasonStaleLock:
		if len(decision.ConsumerTargets()) == 0 && decision.Detail() != "" {
			return Escape(decision.Detail())
		}
	case reconcile.ReasonHookAssetInUse, reconcile.ReasonUnmanagedOutputExists, reconcile.ReasonDestinationConflict, reconcile.ReasonMissingLiveObservation:
		if decision.Detail() != "" {
			return Escape(decision.Detail())
		}
	}
	return actionReasonLabel(decision.Reason())
}

func actionReasonLabel(reason reconcile.ActionReason) string {
	if reason == reconcile.ReasonAggregateSiblingBlocked {
		return "shared file blocked"
	}
	return strings.ReplaceAll(string(reason), "_", " ")
}
