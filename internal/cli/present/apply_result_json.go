package clipresent

import (
	"encoding/json"
	"io"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/execute/managementrelease"
	"github.com/isty2e/daem/internal/effect/fileset"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/recoverygate"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

type recoveryBarrierJSON struct {
	Journal string `json:"journal,omitempty"`
	FileSet string `json:"file_set,omitempty"`
}

func recoveryBarrierJSONFor(state recoverygate.State) *recoveryBarrierJSON {
	if !state.Observed() {
		return nil
	}
	result := recoveryBarrierJSON{}
	if state.JournalObserved() {
		result.Journal = "unknown"
		if state.JournalKnown() {
			switch state.Journal() {
			case journal.InterruptionClear:
				result.Journal = "clear"
			case journal.InterruptionActiveApply:
				result.Journal = "active_apply"
			case journal.InterruptionCleanupOnly:
				result.Journal = "cleanup_only"
			case journal.InterruptionInvalid:
				result.Journal = "invalid"
			}
		}
	}
	if state.FileSetObserved() {
		result.FileSet = "unknown"
		if state.FileSetKnown() {
			switch state.FileSet() {
			case fileset.FileSetFenceClear:
				result.FileSet = "clear"
			case fileset.FileSetFencePublishedTransaction:
				result.FileSet = "published_transaction"
			case fileset.FileSetFenceInvalidEvidence:
				result.FileSet = "invalid_evidence"
			case fileset.FileSetFenceAbandonedResidue:
				result.FileSet = "abandoned_residue"
			case fileset.FileSetFenceCensusLimit:
				result.FileSet = "census_limit"
			case fileset.FileSetFenceAccessUnprovable:
				result.FileSet = "access_unprovable"
			}
		}
	}
	return &result
}

type ApplyResultJSONInput struct {
	Command                string
	Handoff                *HandoffJSON
	ClaudeHookSettings     durable.ClaudeHookSettings
	CarrierHandoffProgress *applyworkflow.CarrierHandoffProgress
	RecoveryCleanup        []applyworkflow.RecoveryCleanupStep
	PermissionProtection   ownershipobserve.ProtectionObservation
	ActionCount            int
	StatefilePath          string
	LockOnly               LockOnlyResources
	Reconciliation         reconcile.Result
	ScriptChanges          []reconcile.HookAssetChange
	PathReleases           []reconcile.PathRelease
	CarrierReleases        []durablecarrier.ManagedCarrierIdentity
	PathReleaseProgress    managementrelease.Progress
	RemainderAttempted     bool
	ExecutionAttempted     bool
	NamedWorkOnly          bool
	DeferredOutputs        []applyworkflow.DeferredOutput
	DelegateAttempts       []DelegateAttemptInput
	HostRouteAttempts      []durableattempt.HostRouteAttempt
	CarrierAdoptionResults []durablecarrier.ManagedCarrierClaim
	RelationOrderResults   []applyworkflow.RelationOrderExecutionResult
	MCPStatuses            []MCPStatus
	Diagnostics            []findings.Diagnostic
	Failure                *applyworkflow.Failure
}

type applyResultJSONOutput struct {
	SchemaVersion        int                         `json:"schema_version"`
	Command              string                      `json:"command"`
	Handoff              *HandoffJSON                `json:"handoff,omitempty"`
	Mode                 string                      `json:"mode"`
	Selection            string                      `json:"selection,omitempty"`
	DeferredOutputs      []deferredOutputJSON        `json:"deferred_outputs,omitempty"`
	ActionCount          int                         `json:"action_count"`
	StatefilePath        string                      `json:"statefile_path"`
	LockOnly             LockOnlyResources           `json:"lock_only"`
	Actions              []planJSONAction            `json:"actions"`
	HookAssetUses        []hookAssetUseJSON          `json:"hook_asset_uses"`
	PathRelease          *pathReleaseResultJSON      `json:"path_release,omitempty"`
	NativeNarrowings     []nativeNarrowingActionJSON `json:"native_narrowing_actions,omitempty"`
	DelegateActions      []delegateActionJSON        `json:"delegate_actions,omitempty"`
	RelationActions      []relationActionJSON        `json:"relation_actions,omitempty"`
	RelationOrders       []relationOrderJSON         `json:"relation_order_actions,omitempty"`
	RelationOrderResults []relationOrderResultJSON   `json:"relation_order_results,omitempty"`
	CarrierAdoptions     []carrierAdoptionActionJSON `json:"carrier_adoption_actions,omitempty"`
	CarrierAbsences      []carrierAbsenceActionJSON  `json:"carrier_absence_actions,omitempty"`
	CarrierHandoffs      *carrierHandoffsJSON        `json:"carrier_handoffs,omitempty"`
	DelegateAttempts     []delegateAttemptJSON       `json:"delegate_attempts,omitempty"`
	HostRouteAttempts    []hostRouteAttemptJSON      `json:"host_route_attempts,omitempty"`
	MCPStatuses          []MCPStatus                 `json:"mcp_statuses,omitempty"`
	Diagnostics          []planJSONDiagnostic        `json:"diagnostics"`
	HasErrors            bool                        `json:"has_errors"`
	Errors               []applyResultJSONError      `json:"errors"`
	PermissionProtection *permissionProtectionJSON   `json:"permission_protection,omitempty"`
	RecoveryCleanup      []recoveryCleanupJSON       `json:"recovery_cleanup,omitempty"`
}

type applyResultJSONError struct {
	Code            applyworkflow.FailureReason  `json:"code"`
	Phase           applyworkflow.FailurePhase   `json:"phase"`
	Outcome         applyworkflow.FailureOutcome `json:"outcome"`
	Message         string                       `json:"message"`
	RecoveryBarrier *recoveryBarrierJSON         `json:"recovery_barrier,omitempty"`
}

type pathReleaseResultJSON struct {
	Outcome            string `json:"outcome"`
	JournalRetired     bool   `json:"journal_retired"`
	RemainderAttempted bool   `json:"remainder_attempted"`
}

func (input ApplyResultJSONInput) pathReleaseResult() *pathReleaseResultJSON {
	if len(input.PathReleases)+len(input.CarrierReleases) == 0 {
		return nil
	}
	progress := input.PathReleaseProgress
	outcome := "not_attempted"
	switch {
	case progress.Settled():
		outcome = "settled"
	case progress.Attempted():
		outcome = "unconfirmed"
	}
	return &pathReleaseResultJSON{Outcome: outcome, JournalRetired: progress.Retired(), RemainderAttempted: input.RemainderAttempted}
}

func PrintApplyResultJSON(output io.Writer, input ApplyResultJSONInput) error {
	if input.Command == "" {
		input.Command = "apply"
	}
	blocked := input.Reconciliation.HasBlockedRelations() ||
		input.Reconciliation.HasBlockedRelationOrders() ||
		input.Reconciliation.HasBlockedCarrierAdoptions() ||
		input.Reconciliation.HasBlockedCarrierAbsences()
	if _, handoff := input.Reconciliation.CarrierHandoff(); handoff {
		blocked = input.Reconciliation.HasErrors()
	}
	hostRouteAttempts := hostRouteJSONAttempts(input.HostRouteAttempts)
	relations := input.Reconciliation.Relations()
	actions, err := planJSONActionsForPlan(input.Reconciliation, input.ClaudeHookSettings, input.DeferredOutputs, input.PathReleases, input.CarrierReleases)
	if err != nil {
		return err
	}
	deferred, err := projectDeferredOutputs(input.DeferredOutputs, input.ClaudeHookSettings)
	if err != nil {
		return err
	}
	release := input.pathReleaseResult()
	ordinaryAttempted := input.ExecutionAttempted
	if release != nil {
		ordinaryAttempted = release.RemainderAttempted
	}
	payload := applyResultJSONOutput{
		PermissionProtection: permissionProtectionJSONFor(input.PermissionProtection),
		RecoveryCleanup:      recoveryCleanupJSONRows(input.RecoveryCleanup, true),
		SchemaVersion:        contractversion.ApplyResultJSON,
		Command:              input.Command,
		Handoff:              input.Handoff,
		Mode:                 "write",
		Selection:            applyScopeJSON(input.NamedWorkOnly, deferred),
		DeferredOutputs:      deferred,
		ActionCount:          input.ActionCount,
		StatefilePath:        input.StatefilePath,
		LockOnly:             input.LockOnly,
		Actions:              actions,
		HookAssetUses:        hookAssetUseRows(input.ScriptChanges),
		PathRelease:          release,
		NativeNarrowings:     nativeNarrowingJSONActions(input.Reconciliation.NativeNarrowings()),
		DelegateActions:      delegateJSONActions(input.Reconciliation.Delegates()),
		RelationActions:      relationJSONActions(relations),
		RelationOrders:       relationOrderJSONActions(input.Reconciliation.RelationOrders(), relations),
		RelationOrderResults: relationOrderResultJSONRows(input.RelationOrderResults),
		CarrierAdoptions: carrierAdoptionJSONActionsWithResults(
			input.Reconciliation.CarrierAdoptions(),
			applyResultCarrierAdoptionPhase(input.Failure != nil, ordinaryAttempted),
			input.CarrierAdoptionResults,
		),
		CarrierAbsences:   carrierAbsenceJSONActions(input.Reconciliation.CarrierAbsences()),
		CarrierHandoffs:   carrierHandoffsJSONFor(input.Reconciliation, input.CarrierHandoffProgress, applyResultCarrierAdoptionPhase(input.Failure != nil, ordinaryAttempted), input.CarrierAdoptionResults),
		DelegateAttempts:  delegateJSONAttempts(input.DelegateAttempts),
		HostRouteAttempts: hostRouteAttempts,
		MCPStatuses:       input.MCPStatuses,
		Diagnostics:       planJSONDiagnostics(input.Diagnostics),
		HasErrors:         hasErrorDiagnostics(input.Diagnostics) || blocked,
		Errors:            []applyResultJSONError{},
	}
	if input.Failure != nil {
		payload.HasErrors = true
		payload.Errors = append(payload.Errors, applyResultJSONError{
			Code:            input.Failure.Reason(),
			Phase:           input.Failure.Phase(),
			Outcome:         input.Failure.Outcome(),
			Message:         input.Failure.Detail(),
			RecoveryBarrier: recoveryBarrierJSONFor(input.Failure.RecoveryBarrier()),
		})
	}

	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(payload)
}

func applyResultCarrierAdoptionPhase(failed bool, executionAttempted bool) carrierAdoptionPhase {
	if failed {
		if executionAttempted {
			return carrierAdoptionUnconfirmed
		}
		return carrierAdoptionNotRecorded
	}
	return carrierAdoptionCommitted
}
