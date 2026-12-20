package clipresent

import (
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	statusworkflow "github.com/isty2e/daem/internal/workflow/status"
)

type resourcePlanKey struct {
	subject MCPSubject
	target  string
	scope   string
}

func (input HumanPlanInput) printComparison(out io.Writer, subject topology.SubjectID, destination output.Destination) {
	c, ok := input.Comparisons[statusworkflow.Endpoint{Subject: subject, Destination: destination}]
	if !ok {
		return
	}
	if c.SelectedFile != "" && c.SelectedFile != c.Referent {
		fmt.Fprintf(out, "    selected file: %s\n", Escape(c.SelectedFile))
	}
	if c.Referent != "" {
		fmt.Fprintf(out, "    qualified file: %s\n", Escape(c.Referent))
	}
	fmt.Fprintf(out, "    installed baseline: %s\n", c.Relation)
	if c.Detail != "" {
		fmt.Fprintln(out, "    "+c.Detail)
	}
	for _, member := range c.Members {
		fmt.Fprintf(out, "    %s: %s\n", Escape(member.Path), member.Change)
	}
	if c.File != nil {
		if !isTextDiffContent(c.File.Actual) || !isTextDiffContent(c.File.Desired) {
			fmt.Fprintln(out, "    binary content differs; textual comparison omitted")
			return
		}
		lines, _ := formatTextDiff("actual", c.File.Actual, "desired", c.File.Desired, input.comparisonBudget, true)
		for _, line := range lines {
			fmt.Fprintln(out, "    "+line)
		}
	}
	if c.Changed {
		fmt.Fprintf(out, "    actual: %s\n    desired: %s\n", humanAgentConfigValue(c.Key, c.Actual), humanAgentConfigValue(c.Key, c.Desired))
	}
}

type configurationBlock struct {
	subjectCount int
	reason       reconcile.ActionReason
	causes       []topology.SubjectID
}

type resourcePlanFacts struct {
	statuses map[resourcePlanKey][]MCPStatus
	plans    map[resourcePlanKey][]reconcile.DelegateAction
	blocks   map[aggregate.DocumentCodecKey]configurationBlock
}

func PrintActionPlanWithOptions(output io.Writer, label string, input HumanPlanInput, options HumanOptions) {
	printActionPlan(output, label, input, options, false)
}

func printActionPlan(output io.Writer, label string, input HumanPlanInput, options HumanOptions, compact bool) {
	if input.Comparisons != nil {
		input.comparisonBudget = &dryRunDiffCellBudget{remaining: maximumDryRunDiffReportCells}
	}
	decisions := sortedHumanRows(input.Reconciliation.Decisions(), humanDecisionOrder)
	if compact {
		printCompactManagedChanges(output, decisions, false)
		hasOutputWork := false
		for _, decision := range decisions {
			if !decision.IsNoOp() {
				hasOutputWork = true
				break
			}
		}
		if !hasOutputWork && len(input.Reconciliation.NativeNarrowings()) == 0 && len(input.PathReleases)+len(input.CarrierReleases)+len(input.ScriptChanges) == 0 {
			fmt.Fprintln(output, "  No managed output changes.")
		}
	} else {
		current, pending, blocked := 0, len(input.PathReleases)+len(input.CarrierReleases), 0
		for _, decision := range decisions {
			switch {
			case decision.IsNoOp():
				current++
			case projectionDecisionBlocked(decision):
				blocked++
			default:
				pending++
			}
		}
		fmt.Fprintf(output, "%s: %s (current=%d pending=%d blocked=%d)\n", label,
			CountLabel(input.Reconciliation.ProjectionDecisionCount()+len(input.PathReleases)+len(input.CarrierReleases), "output entry", "output entries"),
			current, pending, blocked)
	}

	for _, unit := range input.PathExclusions {
		id := unit.Resource()
		fmt.Fprintf(output, "  Excluded by declaration: %s  %s (%s)\n", Escape(ResourceReference(id.Kind(), id.Name())), unit.Target(), unit.Scope())
	}
	printReleases(output, input.PathReleases, input.CarrierReleases, "Stop managing")
	printScriptPlan(output, input.ScriptChanges)
	facts := resourcePlanFactsFrom(input)
	var ambiguous map[topology.SubjectID]bool
	if !options.Verbose {
		ambiguous = ambiguousProjectionLocations(decisions)
	}
	phase := projectionPreview
	if label == "status" {
		phase = projectionObservation
	}
	matched := make(map[resourcePlanKey]bool)
	for _, group := range groupHumanDecisions(decisions, options) {
		if group.native {
			printNativeGroupPlan(output, group, facts, matched, options, input, phase)
			continue
		}
		decision := group.decisions[0]
		if managed, ok := decision.ManagedPath(); ok {
			if compact && compactManagedVerb(managed, false) != "" {
				continue
			}
			if !managed.IsNoOp() || options.Verbose || len(managed.Uses()) > 1 {
				printManagedResourceDecision(output, managed, options, phase, ambiguous[managed.Subject()])
				input.printComparison(output, managed.Subject(), managed.Destination())
			}
			continue
		}
		aggregate, _ := decision.Aggregate()
		key := resourcePlanKeyFrom(aggregate.Subject(), aggregate.Target(), aggregate.Scope())
		matched[key] = true
		block, documentBlocked := facts.blocks[aggregate.Contract().DocumentCodecKey()]
		statuses, plans := facts.statuses[key], facts.plans[key]
		if aggregate.IsNoOp() && !options.Verbose && !documentBlocked && len(plans) == 0 && !hasVisibleMCPStatuses(statuses, options) {
			continue
		}

		printAggregateResourcePlan(output, aggregate, options, phase, ambiguous[aggregate.Subject()])
		input.printComparison(output, aggregate.Subject(), aggregate.Destination())
		if path := input.ClaudeHookSettings.PathFor(aggregate.Contract().CodecContractID()); options.Verbose && path != "" {
			fmt.Fprintf(output, "    resolved_path=%s\n", Quote(path))
		}
		if documentBlocked {
			printConfigurationBlock(output, block, aggregate.Subject())
		}
		printResourcePlanExtras(output, statuses, plans, options)
	}

	var unmatchedStatuses []MCPStatus
	for _, status := range input.MCPStatuses {
		key := resourcePlanKey{subject: status.Subject, target: status.Target, scope: status.Scope}
		if !matched[key] {
			unmatchedStatuses = append(unmatchedStatuses, status)
		}
	}
	PrintMCPStatusesWithOptions(output, unmatchedStatuses, options)

	var unmatchedPlans []reconcile.DelegateAction
	for _, plan := range input.Reconciliation.Delegates() {
		if !matched[resourcePlanKeyFrom(plan.Subject(), plan.Target(), plan.Scope())] {
			unmatchedPlans = append(unmatchedPlans, plan)
		}
	}
	printDelegateActionRows(output, unmatchedPlans, options)
	if len(input.Reconciliation.Delegates()) != 0 {
		fmt.Fprintf(output, "MCP command plans: %s\n", CountLabel(len(input.Reconciliation.Delegates()), "plan", "plans"))
		printDelegatePlanLimitations(output, input.Reconciliation.Delegates())
	}
	printNativeNarrowingActions(output, input.Reconciliation.NativeNarrowings(), options)
}

func resourcePlanFactsFrom(input HumanPlanInput) resourcePlanFacts {
	facts := resourcePlanFacts{
		statuses: make(map[resourcePlanKey][]MCPStatus),
		plans:    make(map[resourcePlanKey][]reconcile.DelegateAction),
		blocks:   make(map[aggregate.DocumentCodecKey]configurationBlock),
	}
	for _, status := range input.MCPStatuses {
		key := resourcePlanKey{subject: status.Subject, target: status.Target, scope: status.Scope}
		facts.statuses[key] = append(facts.statuses[key], status)
	}
	for _, plan := range input.Reconciliation.Delegates() {
		key := resourcePlanKeyFrom(plan.Subject(), plan.Target(), plan.Scope())
		facts.plans[key] = append(facts.plans[key], plan)
	}
	for _, document := range input.Reconciliation.Aggregates() {
		if !document.IsBlocked() {
			continue
		}
		block := configurationBlock{subjectCount: len(document.Subjects()), reason: document.Reason()}
		for _, projection := range document.Projections() {
			for _, decision := range projection.SubjectDecisions() {
				if decision.IsBlocked() && decision.Reason() != reconcile.ReasonAggregateSiblingBlocked {
					block.causes = append(block.causes, decision.Subject())
				}
			}
		}
		for _, projection := range document.Projections() {
			facts.blocks[projection.Contract().DocumentCodecKey()] = block
		}
	}
	return facts
}

func resourcePlanKeyFrom(subject topology.SubjectID, selectedTarget target.Target, scope target.Scope) resourcePlanKey {
	return resourcePlanKey{subject: mcpSubjectFromID(subject), target: string(selectedTarget), scope: string(scope)}
}

func hasVisibleMCPStatuses(statuses []MCPStatus, options HumanOptions) bool {
	for _, status := range statuses {
		if options.Verbose || len(selectedMCPDimensions(allMCPDimensions(status), options)) != 0 {
			return true
		}
	}
	return false
}

func projectionDecisionBlocked(decision reconcile.Decision) bool {
	if managed, ok := decision.ManagedPath(); ok {
		return managed.IsBlocked()
	}
	aggregate, _ := decision.Aggregate()
	return aggregate.IsBlocked()
}

type projectionRowPhase uint8

const (
	projectionPreview projectionRowPhase = iota
	projectionObservation
	projectionCompletion
)

func printManagedResourceDecision(output io.Writer, decision reconcile.ManagedPathDecision, options HumanOptions, phase projectionRowPhase, disambiguate bool) {
	if options.Verbose {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		targetLabel, targetValue := managedPathTargetLabel(decision)
		fmt.Fprintf(output, "  %s=%s %s=%s scope=%s\n", identityLabel, Quote(identityValue),
			targetLabel, Escape(targetValue), Escape(string(decision.Scope())))
		fmt.Fprint(output, "    output: ")
		printVerboseManagedPathRows(output, []reconcile.ManagedPathDecision{decision})
		return
	}

	reference := projectionHumanReference(decision.Subject())
	printResourceLocation(output, reference.displayName(), managedPathRowTargets(decision), decision.Scope())
	printProjectionPlacement(output, reference, disambiguate)
	if phase == projectionCompletion {
		printCompletedManagedPathEffect(output, decision)
	} else {
		label := managedPathLabel(decision)
		if phase == projectionObservation {
			label = observedProjectionLabel(label, decision.Reason(), decision.IsNoOp(), decision.IsBlocked())
		}
		fmt.Fprintln(output, "    output: "+label)
	}
	if decision.IsBlocked() {
		fmt.Fprintf(output, "    blocked: %s\n", managedPathBlockReason(decision))
	}
	if decision.RemovesAdditionalEntries() {
		fmt.Fprintln(output, "    "+skillTreeRemovalNotice)
	}
	fmt.Fprint(output, managedParticipation(decision))
}

func printCompletedManagedPathEffect(output io.Writer, decision reconcile.ManagedPathDecision) {
	switch decision.Kind() {
	case reconcile.ManagedPathCreate:
		fmt.Fprintln(output, "    output: created")
	case reconcile.ManagedPathReplace:
		if !decision.RetiresAbsentPrevious() && !decision.HandsOffPrevious() {
			fmt.Fprintln(output, "    output: updated")
			return
		}
		fmt.Fprintln(output, "    output: created at new location")
		if decision.HandsOffPrevious() {
			fmt.Fprintln(output, "    previous script: left in place, no longer managed")
		} else {
			fmt.Fprintln(output, "    previous record: retired (output already absent)")
		}
		if previous, present := decision.PreviousState(); present && previous.Scope() != decision.Scope() {
			location := changeLocation(previous.ConsumerTargets(), previous.Scope())
			fmt.Fprintf(output, "    previous location: %s\n", Escape(location))
		}
	case reconcile.ManagedPathRemove:
		fmt.Fprintln(output, "    output: removed")
	case reconcile.ManagedPathHandoff:
		fmt.Fprintln(output, "    script: left in place, no longer managed")
	case reconcile.ManagedPathRetireAbsent:
		fmt.Fprintln(output, "    record: retired (output already absent)")
	case reconcile.ManagedPathRecord:
		label := "recorded managed output"
		switch decision.Reason() {
		case reconcile.ReasonManagedExisting:
			label = "adopted existing output"
		case reconcile.ReasonStateStale:
			label = "updated managed ownership"
		}
		fmt.Fprintf(output, "    record: %s (files unchanged)\n", label)
	}
}

func printAggregateResourcePlan(output io.Writer, decision reconcile.AggregateSubjectDecision, options HumanOptions, phase projectionRowPhase, disambiguate bool) {
	if options.Verbose {
		identityLabel, identityValue := projectionIdentityLabel(decision.Subject())
		fmt.Fprintf(output, "  %s=%s target=%s scope=%s\n", identityLabel, Quote(identityValue),
			Escape(string(decision.Target())), Escape(string(decision.Scope())))
		fmt.Fprint(output, "    config: ")
		printVerboseAggregateRows(output, []reconcile.AggregateSubjectDecision{decision})
		return
	}

	reference := projectionHumanReference(decision.Subject())
	printTargetLocation(output, reference.displayName(), decision.Target(), decision.Scope())
	printProjectionPlacement(output, reference, disambiguate)
	label := aggregateLabel(decision)
	switch phase {
	case projectionObservation:
		label = observedProjectionLabel(label, decision.Reason(), decision.IsNoOp(), decision.IsBlocked())
	case projectionCompletion:
		label = completedAggregateLabel(decision)
	}
	fmt.Fprintln(output, "    config: "+label)
	printNativeKeyLocation(output, decision)
	printAggregateDetail(output, decision)
}

func completedAggregateLabel(decision reconcile.AggregateSubjectDecision) string {
	if decision.RetiresAbsentOutput() {
		return "management record retired (output missing)"
	}
	switch decision.Kind() {
	case reconcile.AggregateCreate:
		return "added managed output"
	case reconcile.AggregateReplace:
		return "updated managed output"
	case reconcile.AggregateRemove:
		return "removed managed output"
	case reconcile.AggregateRecord:
		switch decision.Reason() {
		case reconcile.ReasonManagedExisting:
			return "recorded existing matching output"
		case reconcile.ReasonStateStale:
			if decision.UpgradesPiMCP() {
				return "upgraded management record (entry unchanged)"
			}
			return "updated managed ownership"
		default:
			return "recorded managed output"
		}
	default:
		return aggregateLabel(decision)
	}
}

func observedProjectionLabel(action string, reason reconcile.ActionReason, current, blocked bool) string {
	switch {
	case current:
		return "current"
	case blocked:
		return "blocked"
	case reason == reconcile.ReasonMissingOutput:
		return "pending (missing output)"
	default:
		return "pending (" + action + ")"
	}
}

func printProjectionPlacement(output io.Writer, reference humanResourceReference, disambiguate bool) {
	if disambiguate && reference.resource != "" {
		fmt.Fprintf(output, "    placement: %s\n", Escape(reference.subject))
	}
}

func ambiguousProjectionLocations(decisions []reconcile.Decision) map[topology.SubjectID]bool {
	type location struct {
		name     string
		consumer target.Target
		scope    target.Scope
	}
	seen := make(map[location]topology.SubjectID)
	ambiguous := make(map[topology.SubjectID]bool)
	for _, decision := range decisions {
		var subject topology.SubjectID
		var consumers []target.Target
		var scope target.Scope
		if managed, ok := decision.ManagedPath(); ok {
			subject, consumers, scope = managed.Subject(), managedPathRowTargets(managed), managed.Scope()
		} else if aggregate, ok := decision.Aggregate(); ok {
			subject, consumers, scope = aggregate.Subject(), []target.Target{aggregate.Target()}, aggregate.Scope()
		} else {
			continue
		}
		label, name := projectionIdentityLabel(subject)
		if label != "resource" {
			continue
		}
		for _, consumer := range consumers {
			key := location{name, consumer, scope}
			if previous, ok := seen[key]; ok && previous != subject {
				ambiguous[subject], ambiguous[previous] = true, true
			} else {
				seen[key] = subject
			}
		}
	}
	return ambiguous
}

func printConfigurationBlock(output io.Writer, block configurationBlock, current topology.SubjectID) {
	causes := make([]string, 0, len(block.causes))
	seen := make(map[string]bool)
	for _, subject := range block.causes {
		if subject == current {
			continue
		}
		reference := configurationCauseDisplay(subject)
		if !seen[reference] {
			seen[reference] = true
			causes = append(causes, reference)
		}
	}
	if len(block.causes) != 0 && len(causes) == 0 {
		return
	}

	label := "configuration document"
	if block.subjectCount > 1 {
		label = "shared configuration"
	}
	fmt.Fprintf(output, "    %s: blocked", label)
	if len(causes) != 0 {
		fmt.Fprintf(output, " by %s", strings.Join(causes, ", "))
	} else {
		fmt.Fprintf(output, " (%s)", actionReasonLabel(block.reason))
	}
	fmt.Fprintln(output, "; apply will be refused until resolved")
}

func printResourcePlanExtras(output io.Writer, statuses []MCPStatus, plans []reconcile.DelegateAction, options HumanOptions) {
	for _, status := range statuses {
		if options.Verbose {
			fmt.Fprintf(output, "    MCP observation: subject=%s target=%s scope=%s", Quote(mcpSubjectString(status.Subject)), Escape(status.Target), Escape(status.Scope))
			printMCPStatusMetadata(output, status)
			fmt.Fprintln(output)
		}
		printMCPStatusDimensions(output, status, options)
	}
	for _, plan := range plans {
		printDelegateActionBody(output, plan, options)
	}
}
