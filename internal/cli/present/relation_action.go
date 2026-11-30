package clipresent

import (
	"fmt"
	"io"
	"strings"

	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

type relationActionJSON struct {
	CodexHome                  *carrierCodexHomeJSON `json:"codex_home,omitempty"`
	PinChange                  *pinChangeJSON        `json:"pin_change,omitempty"`
	Kind                       string                `json:"kind"`
	Subject                    *planJSONSubject      `json:"subject,omitempty"`
	Target                     string                `json:"target"`
	Scope                      string                `json:"scope"`
	SourceNamespace            string                `json:"source_namespace"`
	SourceNamespaceRedacted    bool                  `json:"source_namespace_redacted,omitempty"`
	SourceKind                 string                `json:"source_kind"`
	SourceRef                  string                `json:"source_ref"`
	SourceRefRedacted          bool                  `json:"source_ref_redacted,omitempty"`
	RelationSubjectKey         string                `json:"relation_subject_key"`
	RelationSubjectKeyRedacted bool                  `json:"relation_subject_key_redacted,omitempty"`
	EvidenceSource             string                `json:"evidence_source"`
	EvidenceAvailability       string                `json:"evidence_availability"`
	EvidenceFreshness          string                `json:"evidence_freshness"`
	RouteID                    string                `json:"route_id"`
	RouteRequestHash           string                `json:"route_request_hash"`
	RouteAdmissionRow          string                `json:"route_admission_row"`
	RequestedOutcome           string                `json:"requested_outcome"`
	SelectedOutcome            string                `json:"selected_outcome"`
	CorrelationState           string                `json:"correlation_state"`
	CorrelationReason          string                `json:"correlation_reason,omitempty"`
	Reason                     string                `json:"reason,omitempty"`
	Execution                  string                `json:"execution"`
	Watchpoints                []string              `json:"watchpoints,omitempty"`
	ReplayBoundary             string                `json:"replay_boundary"`
	RetainedEffects            []string              `json:"retained_effects"`
	NonClaims                  []string              `json:"non_claims"`
	InvokesHostRoute           bool                  `json:"invokes_host_route"`
	AllowsHostRoute            bool                  `json:"allows_host_route_invocation"`
	BlocksOrdinaryApply        bool                  `json:"blocks_ordinary_apply"`
}

var relationActionRetainedEffects = []string{
	"host_selected_artifacts",
	"provider_contributions",
	"package_cache",
	"credentials",
	"trust_session_state",
	"runtime_state",
	"logs",
}

var relationActionNonClaims = []string{
	"host_route_invocation",
	"exact_artifact_replay",
	"current_contribution_inventory",
	"runtime_readiness",
	"tool_inventory",
	"auth_trust_state",
	"package_cache_convergence",
	"carrier_removal",
	"destructive_cleanup",
	"future_skip_authority",
}

func relationJSONActions(actions []reconciliation.RelationAction) []relationActionJSON {
	result := make([]relationActionJSON, 0, len(actions))
	for _, action := range actions {
		route := action.RouteRequest()
		admission := action.RouteAdmission()
		identity := action.CarrierIdentity()
		disclosure := carrierIdentityDisclosureFor(identity)
		result = append(result, relationActionJSON{
			PinChange:                  pinChangeForAction(action),
			CodexHome:                  relationCodexHomeDisclosure(action),
			Kind:                       string(action.Kind()),
			Subject:                    planJSONSubjectFor(action.Subject()),
			Target:                     string(action.Target()),
			Scope:                      string(action.Scope()),
			SourceNamespace:            disclosure.sourceNamespace.Value(),
			SourceNamespaceRedacted:    disclosure.sourceNamespace.Redacted(),
			SourceKind:                 string(identity.Carrier().Source().Kind()),
			SourceRef:                  disclosure.sourceRef.Value(),
			SourceRefRedacted:          disclosure.sourceRef.Redacted(),
			RelationSubjectKey:         disclosure.relationSubjectKey.Value(),
			RelationSubjectKeyRedacted: disclosure.relationSubjectKey.Redacted(),
			EvidenceSource:             action.EvidenceSource(),
			EvidenceAvailability:       string(action.EvidenceAvailability()),
			EvidenceFreshness:          string(action.EvidenceFreshness()),
			RouteID:                    route.RouteID(),
			RouteRequestHash:           route.CanonicalRequestHash(),
			RouteAdmissionRow:          string(admission.Row()),
			RequestedOutcome:           string(admission.RequestedOutcome()),
			SelectedOutcome:            string(admission.SelectedOutcome()),
			CorrelationState:           string(action.CorrelationState()),
			CorrelationReason:          string(action.CorrelationReason()),
			Reason:                     string(action.Reason()),
			Execution:                  string(action.Execution()),
			Watchpoints:                relationWatchpoints(action),
			ReplayBoundary:             action.ReplayBoundary(),
			RetainedEffects:            relationRetainedEffects(),
			NonClaims:                  relationNonClaimsForAction(action),
			InvokesHostRoute:           action.InvokesHostRoute(),
			AllowsHostRoute:            admission.AllowsHostRouteInvocation(),
			BlocksOrdinaryApply:        action.BlocksOrdinaryApply(),
		})
	}
	return result
}

func relationRetainedEffects() []string {
	return append([]string(nil), relationActionRetainedEffects...)
}

func relationNonClaims() []string {
	return append([]string(nil), relationActionNonClaims...)
}

func relationNonClaimsForAction(action reconciliation.RelationAction) []string {
	claims := relationNonClaims()
	if !action.InvokesHostRoute() {
		return claims
	}
	result := claims[:0]
	for _, claim := range claims {
		if claim != "host_route_invocation" {
			result = append(result, claim)
		}
	}
	return result
}

func relationWatchpoints(action reconciliation.RelationAction) []string {
	watchpoints := action.Watchpoints()
	result := make([]string, 0, len(watchpoints))
	for _, watchpoint := range watchpoints {
		result = append(result, string(watchpoint))
	}
	return result
}

func relationCodexHomeDisclosure(action reconciliation.RelationAction) *carrierCodexHomeJSON {
	if action.Kind() != reconciliation.ActionRetain && action.Reason() != reconciliation.ReasonCodexHomeUnqualified {
		return nil
	}
	return codexHomeDisclosure(action.RecordedCodexHome(), action.CodexHome())
}

// PrintRelationActions writes relation action rows without implying host route
// execution unless the underlying action explicitly says so.
func PrintRelationActionsWithOptions(output io.Writer, actions []reconciliation.RelationAction, options HumanOptions) {
	if len(actions) == 0 {
		return
	}
	visible, unchanged := summarizeUnchanged(actions, options.Verbose, func(action reconciliation.RelationAction) bool {
		return action.Kind() == reconciliation.ActionNoOp && pinChangeForAction(action) == nil
	})
	printSectionSummary(output, "relation actions", CountLabel(len(actions), "entry", "entries"), unchanged)
	for _, action := range visible {
		if !options.Verbose {
			printRelationActionSummary(output, action)
			printCodexCarrierHomes(output, relationCodexHomeDisclosure(action))
			printPinChange(output, action)
			continue
		}
		route := action.RouteRequest()
		admission := action.RouteAdmission()
		identity := action.CarrierIdentity()
		carrier := identity.Carrier()
		disclosure := carrierIdentityDisclosureFor(identity)
		fmt.Fprintf(
			output,
			"  - kind=%s %s target=%s scope=%s source_kind=%q source_ref=%q source_namespace=%q relation_subject_key=%q evidence_source=%s evidence_availability=%s evidence_freshness=%s execution=%s reason=%s correlation_state=%s correlation_reason=%s route_id=%q route_request_hash=%q route_admission_row=%q requested_outcome=%s selected_outcome=%s replay_boundary=%s retained_effects=%q non_claims=%q invokes_host_route=%t allows_host_route_invocation=%t blocks_ordinary_apply=%t\n",
			action.Kind(),
			carrierHumanReference(identity).fields(true),
			action.Target(),
			action.Scope(),
			carrier.Source().Kind(),
			disclosure.verboseSourceRef.Value(),
			disclosure.verboseSourceNamespace.Value(),
			disclosure.verboseRelationSubjectKey.Value(),
			action.EvidenceSource(),
			action.EvidenceAvailability(),
			action.EvidenceFreshness(),
			action.Execution(),
			action.Reason(),
			action.CorrelationState(),
			action.CorrelationReason(),
			route.RouteID(),
			route.CanonicalRequestHash(),
			admission.Row(),
			admission.RequestedOutcome(),
			admission.SelectedOutcome(),
			action.ReplayBoundary(),
			relationRetainedEffects(),
			relationNonClaimsForAction(action),
			action.InvokesHostRoute(),
			admission.AllowsHostRouteInvocation(),
			action.BlocksOrdinaryApply(),
		)
		printCodexCarrierHomes(output, relationCodexHomeDisclosure(action))
		printPinChange(output, action)
	}
}

func printRelationActionSummary(output io.Writer, action reconciliation.RelationAction) {
	reference := carrierHumanReference(action.CarrierIdentity()).fields(false)

	switch action.Kind() {
	case reconciliation.ActionNoOp:
		fmt.Fprintf(output, "  - no change planned for extension relation %s target=%s scope=%s\n", reference, action.Target(), action.Scope())
		return
	case reconciliation.ActionRetain:
		if action.EvidenceAvailability() == relationobserve.InventoryUnavailable {
			fmt.Fprintf(output, "  - retained existing Codex management for %s; check the selected Codex home and config.toml to verify this plugin\n", reference)
		} else {
			fmt.Fprintf(output, "  - retained existing Codex management for %s; selected home evidence: %s\n", reference, strings.ReplaceAll(string(action.CorrelationState()), "_", " "))
		}
		return
	case reconciliation.ActionObserveOnly:
		fmt.Fprintf(output, "  - observe extension relation only %s target=%s scope=%s: %s\n", reference, action.Target(), action.Scope(), strings.ReplaceAll(string(action.Reason()), "_", " "))
		return
	case reconciliation.ActionChangePin:
		fmt.Fprintf(output, "  - change managed Pi pin %s target=%s scope=%s\n", reference, action.Target(), action.Scope())
		return
	case reconciliation.ActionCreate, reconciliation.ActionAttempt, reconciliation.ActionAssistCandidate, reconciliation.ActionBlock:
		if action.InvokesHostRoute() {
			fmt.Fprintf(output, "  - install extension through host %s target=%s scope=%s\n", reference, action.Target(), action.Scope())
			fmt.Fprintln(output, "    host may retain packages, caches, credentials, trust data, or logs")
			return
		}
		if action.Reason() == reconciliation.ReasonPresentUnclaimed {
			fmt.Fprintf(
				output,
				"  - external carrier present but unclaimed %s target=%s scope=%s\n",
				reference,
				action.Target(),
				action.Scope(),
			)
			return
		}
		if action.BlocksOrdinaryApply() {
			fmt.Fprintf(output, "  - blocked %s target=%s scope=%s: %s\n", reference, action.Target(), action.Scope(), relationBlockDetail(action))
			return
		}
	}

	fmt.Fprintf(output, "  - relation action kind=%q %s target=%s scope=%s\n", action.Kind(), reference, action.Target(), action.Scope())
}

func relationBlockDetail(action reconciliation.RelationAction) string {
	switch action.Reason() {
	case reconciliation.ReasonCarrierLockMissing, reconciliation.ReasonCarrierLockStale:
		return "the current extension declaration is not locked; run daem lock"
	case reconciliation.ReasonRelationEvidenceUnavailable:
		if action.Target() == target.TargetCodex {
			return "could not verify this plugin; check the selected Codex home and config.toml"
		}
	case reconciliation.ReasonCodexHomeUnqualified:
		return "this change cannot proceed without the recorded Codex home"
	}
	return strings.ReplaceAll(string(action.Reason()), "_", " ")
}
