package clipresent

import (
	"fmt"
	"io"
	"strings"

	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
)

type carrierAbsenceActionJSON struct {
	CodexHome                   *carrierCodexHomeJSON `json:"codex_home,omitempty"`
	Kind                        string                `json:"kind"`
	Subject                     *planJSONSubject      `json:"subject"`
	CarrierSubject              *planJSONSubject      `json:"carrier_subject"`
	Target                      string                `json:"target"`
	Scope                       string                `json:"scope"`
	SourceNamespace             string                `json:"source_namespace"`
	SourceNamespaceRedacted     bool                  `json:"source_namespace_redacted,omitempty"`
	RequestedOutcome            string                `json:"requested_outcome"`
	SelectedAction              string                `json:"selected_action"`
	Execution                   string                `json:"execution"`
	CorrelationState            string                `json:"correlation_state,omitempty"`
	CorrelationReason           string                `json:"correlation_reason,omitempty"`
	EvidenceAvailability        string                `json:"evidence_availability,omitempty"`
	EvidenceFreshness           string                `json:"evidence_freshness,omitempty"`
	DaemKnownConsumerCount      int                   `json:"daem_known_consumer_count"`
	RemainingDaemKnownConsumers int                   `json:"remaining_daem_known_consumers"`
	RouteID                     string                `json:"route_id,omitempty"`
	RouteRequestHash            string                `json:"route_request_hash,omitempty"`
	PostconditionVerification   string                `json:"postcondition_verification,omitempty"`
	RecoveryContract            string                `json:"recovery_contract,omitempty"`
	RemovedEffects              []string              `json:"removed_effects,omitempty"`
	RetainedEffects             []string              `json:"retained_effects,omitempty"`
	NonClaims                   []string              `json:"non_claims"`
	InvokesHostRoute            bool                  `json:"invokes_host_route"`
	RetiresClaim                bool                  `json:"retires_claim"`
	StateOnly                   bool                  `json:"state_only"`
	BlocksOrdinaryApply         bool                  `json:"blocks_ordinary_apply"`
}

func carrierAbsenceJSONActions(
	actions []carrierabsence.Action,
) []carrierAbsenceActionJSON {
	result := make([]carrierAbsenceActionJSON, 0, len(actions))
	for _, action := range actions {
		disclosure := carrierIdentityDisclosureFor(action.Claim().Identity())
		observation, observed := action.Observation()
		route := action.RouteAdmission()
		operation := route.Operation()
		request := route.Request()
		if pending, present := action.PendingRemoval(); present &&
			request.RouteID() == "" {
			request = pending.RemoveRequest()
		}
		row := carrierAbsenceActionJSON{
			Kind:                        "carrier_absence",
			Subject:                     planJSONSubjectFor(action.Subject()),
			CarrierSubject:              disclosure.carrierSubject,
			Target:                      string(action.Target()),
			Scope:                       string(action.Scope()),
			SourceNamespace:             disclosure.sourceNamespace.Value(),
			SourceNamespaceRedacted:     disclosure.sourceNamespace.Redacted(),
			RequestedOutcome:            string(action.Desired()),
			SelectedAction:              string(action.Decision()),
			Execution:                   carrierAbsenceExecution(action),
			DaemKnownConsumerCount:      action.Occupancy().DaemKnownConsumerCount(),
			RemainingDaemKnownConsumers: len(action.RemainingDaemKnownConsumers()),
			RouteID:                     request.RouteID(),
			RouteRequestHash:            request.CanonicalRequestHash(),
			PostconditionVerification:   carrierAbsenceVerification(action, operation),
			RecoveryContract:            carrierAbsenceRecovery(action, operation),
			RemovedEffects:              route.RemovedEffects(),
			RetainedEffects:             route.RetainedEffects(),
			NonClaims:                   action.NonClaims(),
			InvokesHostRoute:            action.InvokesHostRoute(),
			RetiresClaim:                action.RetiresClaim(),
			StateOnly:                   action.StateOnly(),
			BlocksOrdinaryApply:         action.BlocksOrdinaryApply(),
		}
		if action.Decision() == carrierabsence.DecisionBlockLocation {
			row.CodexHome = codexHomeDisclosure(action.Claim().CodexHome(), observation.Result.Namespace())
		}
		if observed {
			row.CorrelationState = string(observation.Result.State())
			row.CorrelationReason = string(observation.Result.Reason())
			row.EvidenceAvailability = string(observation.Result.EvidenceAvailability())
			row.EvidenceFreshness = string(observation.Result.EvidenceFreshness())
		}
		result = append(result, row)
	}
	return result
}

// PrintCarrierAbsenceActionsWithOptions writes carrier-removal planning without
// implying that route admission or invocation proves the postcondition.
func PrintCarrierAbsenceActionsWithOptions(
	output io.Writer,
	actions []carrierabsence.Action,
	options HumanOptions,
) {
	if len(actions) == 0 {
		return
	}
	visible, unchanged := summarizeUnchanged(actions, options.Verbose, func(action carrierabsence.Action) bool {
		return action.Decision() == carrierabsence.DecisionRetain
	})
	printSectionSummary(output, "carrier absence actions", CountLabel(len(actions), "entry", "entries"), unchanged)
	for _, action := range visible {
		if !options.Verbose {
			printCarrierAbsenceSummary(output, action)
			if action.Decision() == carrierabsence.DecisionBlockLocation {
				observed, _ := action.Observation()
				printCodexCarrierHomes(output, codexHomeDisclosure(action.Claim().CodexHome(), observed.Result.Namespace()))
			}
			continue
		}
		row := carrierAbsenceJSONActions([]carrierabsence.Action{action})[0]
		disclosure := carrierIdentityDisclosureFor(action.Claim().Identity())
		fmt.Fprintf(
			output,
			"  - kind=%s %s carrier=%q target=%s scope=%s source_namespace=%q requested_outcome=%s selected_action=%s execution=%s correlation_state=%s correlation_reason=%s evidence_availability=%s evidence_freshness=%s daem_known_consumers=%d remaining_daem_known_consumers=%d route_id=%q route_request_hash=%q postcondition_verification=%q recovery_contract=%q removed_effects=%q retained_effects=%q non_claims=%q invokes_host_route=%t retires_claim=%t state_only=%t blocks_ordinary_apply=%t\n",
			row.Kind,
			carrierHumanReference(action.Claim().Identity()).fields(true),
			subjectString(*row.CarrierSubject),
			row.Target,
			row.Scope,
			disclosure.verboseSourceNamespace.Value(),
			row.RequestedOutcome,
			row.SelectedAction,
			row.Execution,
			row.CorrelationState,
			row.CorrelationReason,
			row.EvidenceAvailability,
			row.EvidenceFreshness,
			row.DaemKnownConsumerCount,
			row.RemainingDaemKnownConsumers,
			row.RouteID,
			row.RouteRequestHash,
			row.PostconditionVerification,
			row.RecoveryContract,
			row.RemovedEffects,
			row.RetainedEffects,
			row.NonClaims,
			row.InvokesHostRoute,
			row.RetiresClaim,
			row.StateOnly,
			row.BlocksOrdinaryApply,
		)
		printCodexCarrierHomes(output, row.CodexHome)
	}
}

func printCarrierAbsenceSummary(output io.Writer, action carrierabsence.Action) {
	reference := carrierHumanReference(action.Claim().Identity()).fields(false)
	switch {
	case action.BlocksOrdinaryApply():
		fmt.Fprintf(
			output,
			"  - blocked carrier removal %s target=%s scope=%s: %s\n",
			reference,
			action.Target(),
			action.Scope(),
			strings.ReplaceAll(string(action.Decision()), "_", " "),
		)
	case action.StateOnly():
		fmt.Fprintf(
			output,
			"  - retire already-absent carrier claim %s target=%s scope=%s\n",
			reference,
			action.Target(),
			action.Scope(),
		)
	case action.VerifiesPendingRemoval():
		fmt.Fprintf(
			output,
			"  - verify pending carrier removal %s target=%s scope=%s\n",
			reference,
			action.Target(),
			action.Scope(),
		)
	case action.InvokesHostRoute():
		fmt.Fprintf(
			output,
			"  - remove managed carrier relation through host %s target=%s scope=%s\n",
			reference,
			action.Target(),
			action.Scope(),
		)
	case action.MutatesDirectProjection():
		fmt.Fprintf(
			output,
			"  - remove managed carrier relation from host config %s target=%s scope=%s\n",
			reference,
			action.Target(),
			action.Scope(),
		)
	case action.Decision() == carrierabsence.DecisionRetain:
		fmt.Fprintf(
			output,
			"  - retain managed carrier relation %s target=%s scope=%s\n",
			reference,
			action.Target(),
			action.Scope(),
		)
	default:
		fmt.Fprintf(
			output,
			"  - carrier removal decision %s target=%s scope=%s decision=%q\n",
			reference,
			action.Target(),
			action.Scope(),
			action.Decision(),
		)
	}
}

func carrierAbsenceExecution(action carrierabsence.Action) string {
	switch {
	case action.StateOnly():
		return "state_only"
	case action.VerifiesPendingRemoval():
		return "observation_only"
	case action.InvokesHostRoute():
		return "host_route"
	case action.MutatesDirectProjection():
		return "direct_config"
	default:
		return "none"
	}
}

func carrierAbsenceVerification(
	action carrierabsence.Action,
	operation lock.OperationContract,
) string {
	if action.StateOnly() {
		return "fresh_exact_absence"
	}
	if action.VerifiesPendingRemoval() {
		return "fresh_pending_removal_postconditions"
	}
	return string(operation.Verification())
}

func carrierAbsenceRecovery(
	action carrierabsence.Action,
	operation lock.OperationContract,
) string {
	if action.StateOnly() {
		return "state_only_claim_retirement"
	}
	if action.VerifiesPendingRemoval() {
		return "observation_only_pending_settlement"
	}
	return string(operation.Recovery())
}
