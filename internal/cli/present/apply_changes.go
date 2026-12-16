package clipresent

import (
	"fmt"
	"io"
	"strings"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	lock "github.com/isty2e/daem/internal/realization/lock"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

// PrintApplyChangesWithOptions discloses the selected carrier and output work.
func PrintApplyChangesWithOptions(output io.Writer, input HumanPlanInput, options HumanOptions) {
	if options.Verbose {
		PrintCarrierReconciliationWithOptions(output, input.Reconciliation, options)
		PrintActionPlanWithOptions(output, "apply", input, options)
		return
	}
	fmt.Fprintln(output, "Changes to apply:")
	printCompactApplyCarrierPlan(output, input.Reconciliation, options)
	printActionPlan(output, "apply", input, options, true)
}

// PrintApplyCarrierPlanWithOptions discloses host work before noninteractive apply.
func PrintApplyCarrierPlanWithOptions(output io.Writer, result reconcile.Result, options HumanOptions) {
	if options.Verbose {
		PrintCarrierReconciliationWithOptions(output, result, options)
		return
	}
	printCompactApplyCarrierPlan(output, result, options)
}

func printCompactApplyCarrierPlan(output io.Writer, result reconcile.Result, options HumanOptions) {
	if _, handoff := result.CarrierHandoff(); handoff {
		PrintCarrierReconciliationWithOptions(output, result, options)
		return
	}

	installs := make(map[topology.SubjectID][]reconcile.RelationAction)
	for _, action := range result.Relations() {
		if action.InvokesHostRoute() && action.Kind() != reconcile.ActionChangePin {
			installs[action.Subject()] = append(installs[action.Subject()], action)
			ref := carrierHumanReference(action.CarrierIdentity())
			printChangeRow(output, "+ Install", ref.displayName(), "via "+changeLocation([]target.Target{action.Target()}, action.Scope()))
			fmt.Fprintf(output, "      %s may retain packages, caches, credentials, trust data, or logs.\n", Escape(string(action.Target())))
		} else if action.Kind() != reconcile.ActionNoOp || pinChangeForAction(action) != nil {
			printRelationActionSummary(output, action)
		} else {
			continue
		}
		printCodexCarrierHomes(output, relationAcquisitionHomes(action))
		printPinChange(output, action)
	}
	printCompactApplyOrderPlan(output, result.RelationOrders())

	for _, action := range result.CarrierAdoptions() {
		if action.Result() == carrieradoption.ResultAlreadyClaimedCurrent || describesPlannedInstall(action, installs[action.Subject()]) {
			continue
		}
		printCarrierAdoptionSummary(output, action)
	}
	var absences []carrierabsence.Action
	for _, action := range result.CarrierAbsences() {
		if action.Decision() != carrierabsence.DecisionRetain {
			absences = append(absences, action)
		}
	}
	PrintCarrierAbsenceActionsWithOptions(output, absences, options)
}

func describesPlannedInstall(adoption carrieradoption.Action, installs []reconcile.RelationAction) bool {
	if adoption.Result() != carrieradoption.ResultMissingRelation || adoption.BlocksOrdinaryApply() {
		return false
	}
	for _, install := range installs {
		if adoption.CarrierIdentity().ExactEqual(install.CarrierIdentity()) &&
			adoption.AcquisitionRequest().Equal(install.RouteRequest()) {
			return true
		}
	}
	return false
}

type orderLocation struct {
	target target.Target
	scope  target.Scope
}

func printCompactApplyOrderPlan(output io.Writer, decisions []reconcile.RelationOrderDecision) {
	byLocation := make(map[orderLocation]int)
	for _, row := range decisions {
		byLocation[orderLocation{row.Target(), row.Scope()}]++
	}
	for _, decision := range decisions {
		if decision.IsExact() {
			continue
		}
		place := orderLocation{decision.Target(), decision.Scope()}
		location := changeLocation([]target.Target{place.target}, place.scope)
		if byLocation[place] > 1 {
			location += "; sequence " + string(decision.SequenceID())
		}
		if decision.RuntimeMeaning() == hostrelation.ConfigOrderOnly {
			location += "; configuration order only"
		}
		switch decision.Kind() {
		case reconcile.OrderConditionalAfterCarrierChange:
			detail := "; after carrier change; update if needed"
			switch decision.Reason() {
			case reconcile.OrderReasonPendingCarrierInstall:
				detail = "; after install; update if needed"
			case reconcile.OrderReasonPendingCarrierRemoval:
				detail = "; after removal; update if needed"
			}
			printChangeRow(output, "  Recheck order", "extension order", location+detail)
		case reconcile.OrderNormalize:
			printChangeRow(output, "~ Update order", "extension order", location)
		default:
			printRelationOrderSummary(output, decision)
			continue
		}
		printRelationOrderRiskDetails(output, decision)
	}
}

type applyRouteReferenceKey struct {
	subject     topology.SubjectID
	target      target.Target
	scope       target.Scope
	routeID     string
	requestHash string
}

func applyRouteReferences(planned, settled reconcile.Result) map[applyRouteReferenceKey]humanResourceReference {
	references := make(map[applyRouteReferenceKey]humanResourceReference)
	for _, result := range []reconcile.Result{planned, settled} {
		for _, action := range result.Relations() {
			route := action.RouteRequest()
			key := applyRouteReferenceKey{action.Subject(), action.Target(), action.Scope(), string(route.RouteID()), route.CanonicalRequestHash()}
			references[key] = carrierHumanReference(action.CarrierIdentity())
		}
	}
	return references
}

// PrintApplyHostAttemptsWithOptions reports this invocation's evidence, not stored history.
func PrintApplyHostAttemptsWithOptions(output io.Writer, attempts []durableattempt.HostRouteAttempt, planned, settled reconcile.Result, options HumanOptions) error {
	if options.Verbose {
		return PrintHostRouteAttemptsWithOptions(output, attempts, options)
	}
	references := applyRouteReferences(planned, settled)
	for _, attempt := range attempts {
		key := applyRouteReferenceKey{attempt.Subject(), attempt.Target(), attempt.Scope(), attempt.RouteID(), attempt.RouteRequestHash()}
		ref, found := references[key]
		if !found {
			ref.subject = identityDisclosureFor(displaySubjectID(attempt.Subject())).Value()
		}

		operation := string(attempt.Operation())
		verb := "  " + operation + " attempt"
		observation := string(attempt.ObservationSummary()) + "; " + string(attempt.PostconditionSummary())
		present := attempt.Operation() == lock.OperationInstall && attempt.AttemptObserved() &&
			attempt.ResultClass() == durableattempt.HostRouteResultAttemptedObservedPresent
		if present {
			verb, observation = "  Ran install", "extension found afterward"
		} else {
			observation += "; " + strings.ReplaceAll(string(attempt.Reason()), "_", " ")
		}

		location := changeLocation([]target.Target{attempt.Target()}, attempt.Scope())
		printChangeRow(output, verb, ref.displayName(), location+"; "+observation)
		if checks := attempt.EffectPostconditions().Summaries(); len(checks) != 0 {
			fmt.Fprintf(output, "      Checks: %s\n", Escape(strings.Join(effectPostconditionSummaryStrings(checks), ", ")))
		}
		if !present {
			fmt.Fprintln(output, "      The host may retain packages, caches, credentials, trust data, or logs.")
		}
	}
	return nil
}

func printCompactApplyOrderResults(output io.Writer, results []applyworkflow.RelationOrderExecutionResult, planned []reconcile.RelationOrderDecision) {
	type sequenceKey struct {
		class    hostrelation.OrderClassID
		sequence hostrelation.PhysicalSequenceID
	}
	conditional := make(map[sequenceKey]bool)
	for _, row := range planned {
		if row.Kind() == reconcile.OrderConditionalAfterCarrierChange {
			conditional[sequenceKey{row.ClassID(), row.SequenceID()}] = true
		}
	}
	byLocation := make(map[orderLocation]int)
	for _, row := range results {
		byLocation[orderLocation{row.Target(), row.Scope()}]++
	}
	for _, result := range results {
		verb := "  Order unchanged"
		switch result.Outcome() {
		case applyworkflow.RelationOrderExact:
			if !conditional[sequenceKey{result.ClassID(), result.SequenceID()}] {
				continue
			}
		case applyworkflow.RelationOrderConverged:
			if result.Changed() {
				verb = "~ Updated order"
			}
		default:
			verb = "! Order " + strings.ReplaceAll(string(result.Outcome()), "_", " ")
		}
		place := orderLocation{result.Target(), result.Scope()}
		location := changeLocation([]target.Target{place.target}, place.scope)
		if byLocation[place] > 1 {
			location += "; sequence " + string(result.SequenceID())
		}
		if detail := result.PublicDetail(); detail != "" {
			location += "; " + detail
		}
		printChangeRow(output, verb, "extension order", location)
	}
}

func printReleases(output io.Writer, paths []reconcile.PathRelease, carriers []durablecarrier.ManagedCarrierIdentity, verb string) {
	for _, identity := range carriers {
		location := changeLocation([]target.Target{identity.Target()}, identity.Scope())
		printChangeRow(output, verb, carrierHumanReference(identity).displayName(), location+"; host unchanged")
	}
	for _, path := range paths {
		name := projectionHumanReference(path.Subject()).displayName()
		location := changeLocation(path.ConsumerTargets(), path.Scope())
		item := path.Destination().String()
		if address, setting := path.Setting(); setting {
			item += " key " + Quote(address.KeyPath().String())
		}
		printChangeRow(output, verb, name, location+"; "+item+" unchanged")
		if uses := path.Uses(); len(uses) > 1 {
			writePathUses(output, path.Destination().String(), uses)
		}
	}
}

func PrintReleases(output io.Writer, result applyworkflow.CommandResult) {
	printReleases(output, result.PathReleases, result.CarrierReleases, "Stopped managing")
}

// PrintApplyChangeResults reports successful apply's independently observed outcomes.
func PrintApplyChangeResults(output io.Writer, result applyworkflow.CommandResult, planned reconcile.Result) error {
	rows := &applyResultsWriter{output: output}
	if err := PrintApplyHostAttemptsWithOptions(rows, result.HostRouteAttempts, planned, result.Reconciliation, HumanOptions{}); err != nil {
		return err
	}
	printCompactApplyOrderResults(rows, result.RelationOrderResults, planned.RelationOrders())
	PrintReleases(rows, result)
	PrintScriptResults(rows, result, false)
	printPlanResult(rows, result.Reconciliation, HumanOptions{}, true, result.DeferredOutputs)
	PrintApplyCarrierRecordRetirements(rows, result.CarrierRecordRetirements)
	if !rows.started && result.ActionCount == 0 && len(result.DelegateAttempts) == 0 && len(result.CarrierAdoptionResults) == 0 {
		if len(result.RecoveryCleanup) == 0 {
			fmt.Fprintln(rows, "  No changes applied.")
		} else {
			fmt.Fprintln(rows, "  No further changes applied.")
		}
	}
	return nil
}

type applyResultsWriter struct {
	output  io.Writer
	started bool
}

func (writer *applyResultsWriter) Write(row []byte) (int, error) {
	if len(row) == 0 {
		return 0, nil
	}
	if !writer.started {
		writer.started = true
		if _, err := fmt.Fprintln(writer.output, "Apply results:"); err != nil {
			return 0, err
		}
	}
	return writer.output.Write(row)
}

// PrintApplyCarrierRecordRetirements reports settled management records, not removals run on the host.
func PrintApplyCarrierRecordRetirements(output io.Writer, claims []durablecarrier.ManagedCarrierClaim) {
	for _, claim := range claims {
		identity := claim.Identity()
		reference := carrierHumanReference(identity)
		location := changeLocation([]target.Target{identity.Target()}, identity.Scope())
		printChangeRow(output, "~ Retired daem record", reference.displayName(), location)
	}
}
