package clipresent

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	statusworkflow "github.com/isty2e/daem/internal/workflow/status"
)

// HumanPlanInput carries plan facts without execution or result-history authority.
type HumanPlanInput struct {
	comparisonBudget   *dryRunDiffCellBudget
	Comparisons        map[statusworkflow.Endpoint]statusworkflow.Comparison
	ClaudeHookSettings durable.ClaudeHookSettings
	Reconciliation     reconcile.Result
	ScriptChanges      []reconcile.HookAssetChange
	PathReleases       []reconcile.PathRelease
	CarrierReleases    []durablecarrier.ManagedCarrierIdentity
	PathExclusions     []desired.ManagementUnit
	MCPStatuses        []MCPStatus
}

func PrintDryRunPlanWithOptions(output io.Writer, input HumanPlanInput, options HumanOptions) {
	PrintActionPlanWithOptions(output, "dry-run", input, options)
}

func PrintStatusPlanWithOptions(output io.Writer, input HumanPlanInput, options HumanOptions) {
	PrintActionPlanWithOptions(output, "status", input, options)
}

type PlanJSONInput struct {
	ClaudeHookSettings   durable.ClaudeHookSettings
	PermissionProtection ownershipobserve.ProtectionObservation
	RecoveryCleanup      []applyworkflow.RecoveryCleanupStep
	Command              string
	Handoff              *HandoffJSON
	Mode                 string
	NamedWorkOnly        bool
	DeferredOutputs      []applyworkflow.DeferredOutput
	Fingerprint          string
	LockfilePath         string
	LockfileMissing      bool
	CheckClean           *bool
	LockOnly             LockOnlyResources
	Reconciliation       reconcile.Result
	ScriptChanges        []reconcile.HookAssetChange
	PathReleases         []reconcile.PathRelease
	CarrierReleases      []durablecarrier.ManagedCarrierIdentity
	PathExclusions       []desired.ManagementUnit
	HostRouteAttempts    []durableattempt.HostRouteAttempt
	Guidance             []Guidance
	Diagnostics          []findings.Diagnostic
	MCPStatuses          []MCPStatus
}

type planJSONOutput struct {
	SchemaVersion        int                         `json:"schema_version"`
	Command              string                      `json:"command"`
	Handoff              *HandoffJSON                `json:"handoff,omitempty"`
	Mode                 string                      `json:"mode"`
	Selection            string                      `json:"selection,omitempty"`
	DeferredOutputs      []deferredOutputJSON        `json:"deferred_outputs,omitempty"`
	Fingerprint          string                      `json:"fingerprint,omitempty"`
	Lockfile             *planJSONLockfile           `json:"lockfile,omitempty"`
	LockOnly             LockOnlyResources           `json:"lock_only"`
	ActionCount          int                         `json:"action_count"`
	HasErrors            bool                        `json:"has_errors"`
	CheckClean           *bool                       `json:"check_clean,omitempty"`
	PathExclusions       []planJSONPathExclusion     `json:"path_exclusions,omitempty"`
	Actions              []planJSONAction            `json:"actions"`
	HookAssetUses        []hookAssetUseJSON          `json:"hook_asset_uses"`
	NativeNarrowings     []nativeNarrowingActionJSON `json:"native_narrowing_actions,omitempty"`
	DelegateActions      []delegateActionJSON        `json:"delegate_actions,omitempty"`
	RelationActions      []relationActionJSON        `json:"relation_actions,omitempty"`
	RelationOrders       []relationOrderJSON         `json:"relation_order_actions,omitempty"`
	CarrierAdoptions     []carrierAdoptionActionJSON `json:"carrier_adoption_actions,omitempty"`
	CarrierAbsences      []carrierAbsenceActionJSON  `json:"carrier_absence_actions,omitempty"`
	CarrierHandoffs      *carrierHandoffsJSON        `json:"carrier_handoffs,omitempty"`
	HostRouteAttempts    []hostRouteAttemptJSON      `json:"host_route_attempts,omitempty"`
	Guidance             []jsonGuidance              `json:"guidance,omitempty"`
	Diagnostics          []planJSONDiagnostic        `json:"diagnostics"`
	MCPStatuses          []MCPStatus                 `json:"mcp_statuses,omitempty"`
	PermissionProtection *permissionProtectionJSON   `json:"permission_protection,omitempty"`
	RecoveryCleanup      []recoveryCleanupJSON       `json:"recovery_cleanup,omitempty"`
}

type planJSONLockfile struct {
	Path    string `json:"path"`
	Missing bool   `json:"missing"`
}

type planJSONPathUse struct {
	Target    string `json:"target"`
	Selected  bool   `json:"selected"`
	Requested bool   `json:"requested"`
	Recorded  bool   `json:"recorded"`
	Exclusion string `json:"exclusion,omitempty"`
}

type planJSONPathExclusion struct {
	ResourceID string `json:"resource_id"`
	Scope      string `json:"scope"`
	Target     string `json:"target"`
}

type planJSONPathParticipation struct {
	Uses                     []planJSONPathUse  `json:"uses,omitempty"`
	PreviousUses             []planJSONPathUse  `json:"previous_uses,omitempty"`
	MoveSources              []*planJSONSubject `json:"move_sources,omitempty"`
	RequiresExplicitAdoption bool               `json:"requires_explicit_adoption,omitempty"`
}

type planJSONAction struct {
	planJSONPathParticipation
	Kind                     string                 `json:"kind"`
	Reason                   string                 `json:"reason"`
	Subject                  *planJSONSubject       `json:"subject,omitempty"`
	ResourceID               string                 `json:"resource_id,omitempty"`
	Resource                 *planJSONResource      `json:"resource,omitempty"`
	Projection               *planJSONProjection    `json:"projection,omitempty"`
	Target                   string                 `json:"target,omitempty"`
	Targets                  []string               `json:"targets,omitempty"`
	Scope                    string                 `json:"scope"`
	Destination              string                 `json:"destination"`
	ResolvedPath             string                 `json:"resolved_path,omitempty"`
	ContentPath              string                 `json:"content_path,omitempty"`
	KeyPath                  []string               `json:"key_path,omitempty"`
	PlacementMode            string                 `json:"placement_mode"`
	ContentKind              string                 `json:"content_kind,omitempty"`
	PermissionPolicy         string                 `json:"permission_policy,omitempty"`
	RemovesAdditionalEntries bool                   `json:"removes_additional_entries,omitempty"`
	DesiredFileMode          *uint32                `json:"desired_file_mode,omitempty"`
	LiveFileMode             *uint32                `json:"live_file_mode,omitempty"`
	DesiredHash              string                 `json:"desired_hash"`
	LiveHash                 string                 `json:"live_hash"`
	StateHash                string                 `json:"state_hash"`
	Detail                   string                 `json:"detail"`
	Safety                   string                 `json:"safety"`
	PreviousState            *planJSONPreviousState `json:"previous_state,omitempty"`
}

type planJSONResource struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type planJSONSubject struct {
	Kind         string `json:"kind"`
	Namespace    string `json:"namespace"`
	Name         string `json:"name"`
	NameRedacted bool   `json:"name_redacted,omitempty"`
}

type planJSONProjection struct {
	Target      string   `json:"target"`
	Scope       string   `json:"scope"`
	ConfigPath  string   `json:"config_path"`
	ContentPath string   `json:"content_path,omitempty"`
	KeyPath     []string `json:"key_path,omitempty"`
}

type planJSONPreviousState struct {
	Subject          *planJSONSubject  `json:"subject,omitempty"`
	ResourceID       string            `json:"resource_id,omitempty"`
	Resource         *planJSONResource `json:"resource,omitempty"`
	Target           string            `json:"target,omitempty"`
	Targets          []string          `json:"targets,omitempty"`
	Scope            string            `json:"scope"`
	Destination      string            `json:"destination"`
	ContentPath      string            `json:"content_path,omitempty"`
	KeyPath          []string          `json:"key_path,omitempty"`
	ContentHash      string            `json:"content_hash"`
	ContentKind      string            `json:"content_kind,omitempty"`
	PermissionPolicy string            `json:"permission_policy,omitempty"`
	FileMode         *uint32           `json:"file_mode,omitempty"`
}

type planJSONDiagnostic struct {
	Severity      string           `json:"severity"`
	Code          string           `json:"code"`
	ResourceID    string           `json:"resource_id"`
	Resource      planJSONResource `json:"resource"`
	Target        string           `json:"target"`
	Scope         string           `json:"scope"`
	Event         string           `json:"event"`
	Command       string           `json:"command"`
	Detail        string           `json:"detail"`
	Repairability string           `json:"repairability,omitempty"`
	RepairActions []string         `json:"repair_actions,omitempty"`
	ManualReasons []string         `json:"manual_reasons,omitempty"`
	NextStep      string           `json:"next_step,omitempty"`
}

func PrintPlanJSON(output io.Writer, input PlanJSONInput) error {
	if input.Command == "status" {
		if input.CheckClean == nil {
			return errors.New("status JSON requires a check assessment")
		}
		if len(input.RecoveryCleanup) != 0 {
			return errors.New("status does not plan recovery cleanup")
		}
	} else if input.CheckClean != nil {
		return errors.New("check assessment is only available for status JSON")
	}

	hostRouteAttempts := hostRouteJSONAttempts(input.HostRouteAttempts)
	reconciliation := input.Reconciliation
	actions, err := planJSONActionsForPlan(reconciliation, input.ClaudeHookSettings, input.DeferredOutputs, input.PathReleases, input.CarrierReleases)
	if err != nil {
		return err
	}
	deferred, err := projectDeferredOutputs(input.DeferredOutputs, input.ClaudeHookSettings)
	if err != nil {
		return err
	}
	payload := planJSONOutput{
		PermissionProtection: permissionProtectionJSONFor(input.PermissionProtection),
		RecoveryCleanup:      recoveryCleanupJSONRows(input.RecoveryCleanup, false),
		SchemaVersion:        contractversion.ReconciliationPlanJSON,
		Command:              input.Command,
		Handoff:              input.Handoff,
		Mode:                 input.Mode,
		Selection:            applyScopeJSON(input.NamedWorkOnly, deferred),
		DeferredOutputs:      deferred,
		Fingerprint:          input.Fingerprint,
		LockOnly:             input.LockOnly,
		ActionCount:          len(actions),
		HasErrors: input.LockfileMissing ||
			reconciliation.HasErrors() ||
			hasErrorDiagnostics(input.Diagnostics),
		CheckClean:        input.CheckClean,
		PathExclusions:    pathExclusionRows(input.PathExclusions),
		Actions:           actions,
		HookAssetUses:     hookAssetUseRows(input.ScriptChanges),
		NativeNarrowings:  nativeNarrowingJSONActions(reconciliation.NativeNarrowings()),
		DelegateActions:   delegateJSONActions(reconciliation.Delegates()),
		RelationActions:   relationJSONActions(reconciliation.Relations()),
		RelationOrders:    relationOrderJSONActions(reconciliation.RelationOrders(), reconciliation.Relations()),
		CarrierAdoptions:  carrierAdoptionJSONActions(reconciliation.CarrierAdoptions(), carrierAdoptionPlanned),
		CarrierAbsences:   carrierAbsenceJSONActions(reconciliation.CarrierAbsences()),
		CarrierHandoffs:   carrierHandoffsJSONFor(reconciliation, nil, carrierAdoptionPlanned, nil),
		HostRouteAttempts: hostRouteAttempts,
		Guidance:          guidanceJSON(input.Guidance),
		Diagnostics:       planJSONDiagnostics(input.Diagnostics),
		MCPStatuses:       input.MCPStatuses,
	}
	if input.Command != "release" {
		payload.Lockfile = &planJSONLockfile{Path: input.LockfilePath, Missing: input.LockfileMissing}
	}

	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(payload)
}

func applyScopeJSON(named bool, deferred []deferredOutputJSON) string {
	if len(deferred) != 0 {
		return "ready"
	}
	if named {
		return "named"
	}
	return ""
}

func pathExclusionRows(units []desired.ManagementUnit) []planJSONPathExclusion {
	var rows []planJSONPathExclusion
	for _, unit := range units {
		id := unit.Resource()
		rows = append(rows, planJSONPathExclusion{ResourceID: ResourceReference(id.Kind(), id.Name()), Scope: string(unit.Scope()), Target: string(unit.Target())})
	}
	return rows
}

func planJSONActionsForPlan(planResult reconcile.Result, settings durable.ClaudeHookSettings, deferred []applyworkflow.DeferredOutput, releases []reconcile.PathRelease, carriers []durablecarrier.ManagedCarrierIdentity) ([]planJSONAction, error) {
	result := make([]planJSONAction, 0, planResult.ProjectionDecisionCount()+len(releases)+len(carriers))
	for _, identity := range carriers {
		result = append(result, planJSONAction{
			Kind: "release", Reason: "excluded", Subject: carrierIdentityDisclosureFor(identity).relationSubject,
			Target: string(identity.Target()), Scope: string(identity.Scope()),
		})
	}
	for _, release := range releases {
		resourceID, resource := planJSONEntityResource(release.Subject())
		row := planJSONAction{
			Kind: "release", Reason: "excluded", Subject: planJSONSubjectFor(release.Subject()),
			ResourceID: resourceID, Resource: resource, Scope: string(release.Scope()), Destination: release.Destination().String(),
			StateHash: string(release.ContentHash()),
		}
		if address, setting := release.Setting(); setting {
			content, keys, err := aggregateJSONAddress(release.Subject(), address)
			if err != nil {
				return nil, err
			}
			row.Target = string(address.Document().Target())
			row.ContentPath, row.KeyPath = content, keys
			row.Projection = &planJSONProjection{
				Target: row.Target, Scope: row.Scope, ConfigPath: row.Destination,
				ContentPath: content, KeyPath: keys,
			}
		} else {
			row.Targets, row.ContentKind = targetStrings(release.ConsumerTargets()), string(release.ContentKind())
			row.Uses = pathUseRows(release.Uses())
		}
		result = append(result, row)
	}
	for _, decision := range retainedApplyDecisions(planResult.Decisions(), deferred) {
		action, err := planJSONActionForDecision(decision, settings)
		if err != nil {
			return nil, err
		}
		result = append(result, action)
	}
	return result, nil
}

func planJSONActionForDecision(decision reconcile.Decision, settings durable.ClaudeHookSettings) (planJSONAction, error) {
	if managedPath, ok := decision.ManagedPath(); ok {
		return planJSONManagedPathAction(managedPath), nil
	}
	aggregate, _ := decision.Aggregate()
	action, err := planJSONAggregateAction(aggregate)
	if err != nil {
		return planJSONAction{}, err
	}
	action.ResolvedPath = settings.PathFor(aggregate.Contract().CodecContractID())
	return action, nil
}

func hasErrorDiagnostics(diagnostics []findings.Diagnostic) bool {
	return findings.HasDiagnosticErrors(diagnostics)
}

func planJSONDiagnostics(diagnostics []findings.Diagnostic) []planJSONDiagnostic {
	result := make([]planJSONDiagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		result = append(result, planJSONDiagnostic{
			Severity:   string(diagnostic.Severity),
			Code:       diagnostic.Code,
			ResourceID: ResourceReference(diagnostic.EntityID.Kind(), diagnostic.EntityID.Name()),
			Resource: planJSONResource{
				Kind: ResourceKindName(diagnostic.EntityID.Kind()),
				Name: diagnostic.EntityID.Name(),
			},
			Target:        string(diagnostic.Target),
			Scope:         string(diagnostic.Scope),
			Event:         diagnostic.Event,
			Command:       diagnostic.Command,
			Detail:        diagnostic.Detail,
			Repairability: diagnostic.Repairability,
			RepairActions: append([]string(nil), diagnostic.RepairActions...),
			ManualReasons: append([]string(nil), diagnostic.ManualReasons...),
			NextStep:      diagnostic.NextStep,
		})
	}

	return result
}

func planJSONSubjectFor(subject topology.SubjectID) *planJSONSubject {
	if subject.IsZero() {
		return nil
	}
	row := subjectIDJSON(subject)
	return &row
}

func subjectIDJSON(subject topology.SubjectID) planJSONSubject {
	return planJSONSubject{
		Kind:      string(subject.Kind()),
		Namespace: subject.Namespace(),
		Name:      subject.Key(),
	}
}

func subjectString(subject planJSONSubject) string {
	return subject.Kind + "/" + subject.Namespace + "/" + subject.Name
}

func displaySubjectID(subject topology.SubjectID) string {
	return subjectString(subjectIDJSON(subject))
}

func managedPathSafetyState(decision reconcile.ManagedPathDecision) (string, bool) {
	if decision.Kind() == reconcile.ManagedPathRemove && decision.Reason() == reconcile.ReasonRemovedFromManifest {
		return "deletable", true
	}
	if decision.Kind() != reconcile.ManagedPathBlocked {
		return "", false
	}
	if _, hasPrevious := decision.PreviousState(); !hasPrevious {
		return "", false
	}
	switch decision.Reason() {
	case reconcile.ReasonDriftedOutput:
		return "drift_blocked", true
	case reconcile.ReasonMissingLiveObservation, reconcile.ReasonMissingOutput:
		return "missing_evidence", true
	default:
		return "", false
	}
}
