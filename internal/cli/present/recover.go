package clipresent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/recoverygate"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
)

func PrintRecoverPlanningFailure(output io.Writer, err error, options HumanOptions) {
	fmt.Fprintln(output, RecoverPlanningDiagnostic(err, options).HumanText())
}

// RecoverPlanningDiagnostic preserves recovery-state precedence and the basic
// no-journal path-neutral projection without flattening its joined evidence.
func RecoverPlanningDiagnostic(err error, options HumanOptions) FailureDiagnostic {
	state := recoverygate.StateOf(err)
	fileSetClear := state.FileSetKnown() && state.FileSet() == fileset.FileSetFenceClear
	if !errors.Is(err, journal.ErrNoRecoverableJournal) ||
		state.Observed() && !fileSetClear && !state.HasContinuingFileSetFence() {
		diagnostic := FailureDiagnosticFromError(err)
		if (!state.Observed() || fileSetClear) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			var protection configuration.NativeProtectionFailure
			if errors.As(err, &protection) {
				diagnostic = diagnostic.WithGuidance(NativeProtectionRecoveryGuidance(protection))
			}
		}
		return diagnostic.WithPrefix("recover failed: ")
	}

	diagnostic := NewFailureDiagnostic("recover failed: no recoverable journal operation").WithGuidance(
		NoteGuidance("journal recovery does not restore ordinary drift, finish pending native attempts, or remove markerless residue"),
	)
	if state.FileSet() != fileset.FileSetFenceClear {
		diagnostic = diagnostic.WithGuidance(textGuidance(GuidanceInstruction, "", continuingFileSetFenceMessage(state.FileSet())))
	}
	if options.Verbose {
		diagnostic = diagnostic.WithGuidance(BoundedEvidenceGuidance(err, 4096, "recover failure evidence: "))
	}
	return diagnostic
}

func PrintRecoverPlanWithFenceOptions(
	output io.Writer,
	disclosure journal.RecoverablePlan,
	fileSetFence fileset.FileSetFenceKind,
	options HumanOptions,
) {
	if release, ok := journal.ManagementReleaseActiveRecoveryPlan(disclosure); ok {
		fmt.Fprintf(output, "recover: release_only\noperation: %s\n", release.OperationID())
		if options.Verbose {
			fmt.Fprintf(output, "operation directory: %s\n", Escape(release.OperationDir()))
		}
		action := managementReleaseRecoveryAction(release)
		fmt.Fprintf(output, "%s (%s)\n", action.Kind, action.Detail)
		for _, control := range action.Controls {
			path := "path withheld"
			if control.Path != "" {
				path = Quote(control.Path)
			}
			if control.Referent != "" {
				path += " -> " + Quote(control.Referent)
			}
			fmt.Fprintf(output, "  %s %s: %s\n", control.Action, control.Role, path)
		}
		printContinuingFileSetFence(output, fileSetFence)
		return
	}
	if release, ok := journal.NativeReleaseActiveRecoveryPlan(disclosure); ok {
		fmt.Fprintf(output, "recover: release_only\noperation: %s\n", release.OperationID())
		if options.Verbose {
			fmt.Fprintf(output, "operation directory: %s\n", Escape(release.OperationDir()))
		}
		fmt.Fprintln(output, "settle_native_release (local metadata and recorded own management only; host data is unchanged)")
		printContinuingFileSetFence(output, fileSetFence)
		return
	}
	if native, ok := journal.NativeActiveRecoveryPlan(disclosure); ok {
		printNativeRecoverPlan(output, native, options)
		printContinuingFileSetFence(output, fileSetFence)
		return
	}
	if plan, ok := journal.ActiveRecoveryPlan(disclosure); ok {
		printActiveRecoverPlan(output, plan, options)
		printContinuingFileSetFence(output, fileSetFence)
		return
	}
	if plan, ok := journal.JournalCleanupPlan(disclosure); ok {
		fmt.Fprintf(output, "recover: %s\n", plan.Classification())
		fmt.Fprintf(output, "operation: %s\n", plan.Authority().OperationID())
		fmt.Fprintln(output, plan.Action())
		fmt.Fprintln(output, "journal cleanup only; host, statefile, and ownership data are unchanged")
		printContinuingFileSetFence(output, fileSetFence)
		return
	}
	fmt.Fprintln(output, "recover: invalid")
}

func printContinuingFileSetFence(output io.Writer, kind fileset.FileSetFenceKind) {
	if kind == fileset.FileSetFenceClear {
		return
	}
	fmt.Fprintln(output, continuingFileSetFenceMessage(kind))
}

func continuingFileSetFenceMessage(kind fileset.FileSetFenceKind) string {
	return fmt.Sprintf(
		"continuing file-set fence: %s; journal recovery does not clear this fence; %s",
		kind,
		fileSetFenceRemediation(kind, true),
	)
}

func continuingFileSetFenceValue(kind fileset.FileSetFenceKind) string {
	if kind == fileset.FileSetFenceClear {
		return ""
	}
	return string(kind)
}

func fileSetFenceObservationValue(observation fileset.FileSetFenceObservation) string {
	if !observation.Observed() {
		return ""
	}
	if !observation.Known() {
		return "unknown"
	}
	return continuingFileSetFenceValue(observation.Kind())
}

func fileSetFenceRemediation(kind fileset.FileSetFenceKind, known bool) string {
	if !known {
		return "preserve recovery and file-set evidence, then inspect the StateDir boundary again"
	}
	switch kind {
	case fileset.FileSetFenceAccessUnprovable:
		return "restore StateDir search/read access and preserve recovery evidence before retrying"
	case fileset.FileSetFenceInvalidEvidence:
		return "preserve and inspect the invalid file-set evidence before continuing"
	case fileset.FileSetFenceAbandonedResidue:
		return "preserve the residue for inspection; do not delete reserved names by prefix"
	case fileset.FileSetFenceCensusLimit:
		return "inspect the bounded StateDir inventory before continuing"
	case fileset.FileSetFencePublishedTransaction:
		return "for an interrupted add or remove, preview with daem recover --declarations --dry-run and the same manifest selection; for other transactions, see 'Manifest Metadata Update Was Interrupted' in docs/troubleshooting.md"
	default:
		return "preserve recovery and file-set evidence, then inspect again"
	}
}

// PrintRecoverExecutionFence emits the fresh terminal file-set fact and
// path-neutral remediation independently of journal completion.
func PrintRecoverExecutionFence(output io.Writer, execution recoverworkflow.ExecutionResult) {
	observation := execution.FileSetFenceObservation()
	if !observation.Observed() || observation.Known() && observation.Kind() == fileset.FileSetFenceClear {
		return
	}
	fmt.Fprintf(
		output,
		"journal recovery completed; continuing file-set fence remains: %s; %s\n",
		fileSetFenceObservationValue(observation),
		fileSetFenceRemediation(observation.Kind(), observation.Known()),
	)
}

func printActiveRecoverPlan(output io.Writer, plan recovery.Plan, options HumanOptions) {
	fmt.Fprintf(output, "recover: %s\n", plan.Classification())
	if len(plan.Actions()) == 0 && len(plan.RemovalCleanupObligations()) == 0 {
		fmt.Fprintln(output, "nothing to recover")
		return
	}
	if plan.OperationID() != "" {
		fmt.Fprintf(output, "operation: %s\n", plan.OperationID())
	}
	if options.Verbose {
		fmt.Fprintf(output, "operation directory: %s\n", Escape(plan.OperationDir()))
	}
	printRecoverActions(output, plan.Actions(), options)
	printRemovalCleanupObligations(output, plan.RemovalCleanupObligations())
}

func printRecoverActions(output io.Writer, actions []recovery.Action, options HumanOptions) {
	for _, action := range actions {
		identityLabel, identityValue := recoveryIdentityLabel(action)
		if identityValue == "" {
			fmt.Fprintf(output, "%s reason=%s", action.Kind, action.Reason)
		} else {
			targetLabel, targetValue := recoveryTargetLabel(action)
			fmt.Fprintf(output, "%s %s=%q %s=%s scope=%s destination=%q reason=%s", action.Kind, identityLabel, identityValue, targetLabel, targetValue, action.Scope, action.Destination, action.Reason)
		}
		if options.Verbose && action.BackupPath != "" {
			fmt.Fprintf(output, " backup=%q", action.BackupPath)
		}
		if action.ContentPath != "" {
			fmt.Fprintf(output, " content_path=%q", action.ContentPath)
		}
		if action.Detail != "" && (options.Verbose || action.Kind == recovery.ActionKindError) {
			fmt.Fprintf(output, " detail=%q", action.Detail)
		}
		fmt.Fprintln(output)
	}
}

func printRemovalCleanupObligations(output io.Writer, obligations []recovery.RemovalCleanupObligation) {
	for _, obligation := range obligations {
		fmt.Fprintf(output, "removal_cleanup readiness=%s scope=%s destination=%q", obligation.Readiness(), obligation.Scope(), obligation.Destination())
		if obligation.Action() != "" {
			fmt.Fprintf(output, " action=%s", obligation.Action())
		}
		if obligation.Reason() != recovery.RemovalCleanupReasonNone {
			fmt.Fprintf(output, " reason=%s", obligation.Reason())
		}
		if obligation.Detail() != "" {
			fmt.Fprintf(output, " detail=%q", obligation.Detail())
		}
		fmt.Fprintln(output)
	}
}

func recoveryIdentityLabel(action recovery.Action) (string, string) {
	subject, hasSubject := action.SubjectID()
	if entityID, ok := topologyprojection.EntityID(subject); hasSubject && ok {
		return "resource", ResourceReference(entityID.Kind(), entityID.Name())
	}
	if hasSubject {
		return "subject", subjectString(*planJSONSubjectFor(subject))
	}
	return "", ""
}

func recoveryTargetLabel(action recovery.Action) (string, string) {
	if action.Target != "" {
		return "target", string(action.Target)
	}
	values := make([]string, 0, len(action.ConsumerTargets))
	for _, value := range action.ConsumerTargets {
		values = append(values, string(value))
	}
	if len(values) == 1 {
		return "target", values[0]
	}
	return "targets", strings.Join(values, ",")
}

type recoveryPlanJSONOutput struct {
	SchemaVersion          int                               `json:"schema_version"`
	Command                string                            `json:"command"`
	Mode                   string                            `json:"mode"`
	Phase                  string                            `json:"phase"`
	AuthorityKind          journal.RecoveryAuthorityKind     `json:"authority_kind,omitempty"`
	OperationID            string                            `json:"operation_id"`
	OperationDir           string                            `json:"operation_dir,omitempty"`
	Classification         string                            `json:"classification,omitempty"`
	ActionCount            int                               `json:"action_count"`
	CleanupObligationCount int                               `json:"cleanup_obligation_count"`
	HasErrors              bool                              `json:"has_errors"`
	Actions                []recoveryPlanJSONAction          `json:"actions"`
	CleanupObligations     []recoveryCleanupObligationOutput `json:"cleanup_obligations"`
	Errors                 []string                          `json:"errors,omitempty"`
	ContinuingFileSetFence string                            `json:"continuing_file_set_fence,omitempty"`
}

type recoveryCleanupObligationOutput struct {
	Action      string `json:"action,omitempty"`
	Readiness   string `json:"readiness"`
	Reason      string `json:"reason,omitempty"`
	Scope       string `json:"scope"`
	Destination string `json:"destination"`
	Detail      string `json:"detail,omitempty"`
}

type recoveryControlOutput struct {
	Role     string `json:"role"`
	Action   string `json:"action"`
	Path     string `json:"path,omitempty"`
	Referent string `json:"referent,omitempty"`
}

type recoveryPlanJSONAction struct {
	Kind        string                   `json:"kind"`
	Reason      string                   `json:"reason,omitempty"`
	Subject     *planJSONSubject         `json:"subject,omitempty"`
	ResourceID  string                   `json:"resource_id,omitempty"`
	Resource    *recoverPlanJSONResource `json:"resource,omitempty"`
	Target      string                   `json:"target,omitempty"`
	Targets     []string                 `json:"targets,omitempty"`
	Controls    []recoveryControlOutput  `json:"controls,omitempty"`
	Scope       string                   `json:"scope,omitempty"`
	Destination string                   `json:"destination,omitempty"`
	ContentPath string                   `json:"content_path,omitempty"`
	ContentKind string                   `json:"content_kind,omitempty"`
	BackupPath  string                   `json:"backup_path,omitempty"`
	BackupHash  string                   `json:"backup_hash,omitempty"`
	BackupKind  string                   `json:"backup_kind,omitempty"`
	Detail      string                   `json:"detail,omitempty"`
}

type recoverPlanJSONResource struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func PrintRecoverResultJSONWithFence(
	output io.Writer,
	mode string,
	disclosure journal.RecoverablePlan,
	fileSetFence fileset.FileSetFenceKind,
	execution *recoverworkflow.ExecutionResult,
	resultErr error,
) error {
	payload, err := recoveryJSONPayload(mode, disclosure, fileSetFence, execution)
	if err != nil {
		return err
	}
	if resultErr != nil {
		payload.HasErrors = true
		payload.Errors = []string{RecoverResultError(disclosure, execution, resultErr).Error()}
	}

	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(payload)
}

// RecoverResultError applies the recovery authority's semantic error
// projection. Retained active recovery preserves actionable detail; terminal
// results and cleanup-only recovery expose path-neutral lifecycle facts.
func RecoverResultError(
	disclosure journal.RecoverablePlan,
	execution *recoverworkflow.ExecutionResult,
	resultErr error,
) error {
	if resultErr == nil {
		return nil
	}
	if execution != nil {
		projected := execution.SemanticError(resultErr)
		observation := execution.FileSetFenceObservation()
		if !observation.Observed() || observation.Known() && observation.Kind() == fileset.FileSetFenceClear {
			return projected
		}
		return fmt.Errorf(
			"%w; continuing file-set fence: %s; %s",
			projected,
			fileSetFenceObservationValue(observation),
			fileSetFenceRemediation(observation.Kind(), observation.Known()),
		)
	}
	if cleanup, ok := journal.JournalCleanupPlan(disclosure); ok {
		return journal.WrapCleanupFailure(cleanup.Action(), resultErr)
	}
	return resultErr
}

func recoveryJSONPayload(
	mode string,
	disclosure journal.RecoverablePlan,
	fileSetFence fileset.FileSetFenceKind,
	execution *recoverworkflow.ExecutionResult,
) (recoveryPlanJSONOutput, error) {
	phase := "planned"
	fileSetFenceValue := continuingFileSetFenceValue(fileSetFence)
	if execution != nil {
		fileSetFenceValue = fileSetFenceObservationValue(execution.FileSetFenceObservation())
		if execution.OperationID() == "" ||
			execution.OperationID() != recoveryOperationID(disclosure) {
			return recoveryPlanJSONOutput{}, fmt.Errorf(
				"recovery execution result does not match the disclosed authority",
			)
		}
		phase = string(execution.Phase())
		current, retained := execution.CurrentDisclosure()
		if !retained {
			return recoveryPlanJSONOutput{
				SchemaVersion:          contractversion.RecoveryJSON,
				Command:                "recover",
				Mode:                   mode,
				Phase:                  phase,
				OperationID:            execution.OperationID(),
				Actions:                []recoveryPlanJSONAction{},
				CleanupObligations:     []recoveryCleanupObligationOutput{},
				ContinuingFileSetFence: fileSetFenceValue,
			}, nil
		}
		if recoveryOperationID(current) != execution.OperationID() ||
			current.AuthorityKind() != execution.AuthorityKind() {
			return recoveryPlanJSONOutput{}, fmt.Errorf(
				"recovery execution result has inconsistent current authority",
			)
		}
		disclosure = current
	}
	if release, ok := journal.ManagementReleaseActiveRecoveryPlan(disclosure); ok {
		return recoveryPlanJSONOutput{
			SchemaVersion: contractversion.RecoveryJSON, Command: "recover", Mode: mode, Phase: phase, AuthorityKind: release.AuthorityKind(),
			OperationID: release.OperationID(), OperationDir: release.OperationDir(), Classification: "release_only", ActionCount: 1, HasErrors: release.HasErrors(),
			Actions: []recoveryPlanJSONAction{managementReleaseRecoveryAction(release)}, CleanupObligations: []recoveryCleanupObligationOutput{},
			ContinuingFileSetFence: fileSetFenceValue,
		}, nil
	}
	if release, ok := journal.NativeReleaseActiveRecoveryPlan(disclosure); ok {
		return recoveryPlanJSONOutput{
			SchemaVersion: contractversion.RecoveryJSON, Command: "recover", Mode: mode, Phase: phase, AuthorityKind: journal.RecoveryAuthorityActiveJournal,
			OperationID: release.OperationID(), OperationDir: release.OperationDir(), Classification: "release_only", ActionCount: 1, HasErrors: release.HasErrors(),
			Actions: []recoveryPlanJSONAction{{Kind: "settle_native_release", Detail: "settle local files and recorded own management; host data is unchanged"}}, CleanupObligations: []recoveryCleanupObligationOutput{},
			ContinuingFileSetFence: fileSetFenceValue,
		}, nil
	}
	if native, ok := journal.NativeActiveRecoveryPlan(disclosure); ok {
		return nativeRecoveryJSONPayload(mode, phase, fileSetFenceValue, native), nil
	}
	if plan, ok := journal.ActiveRecoveryPlan(disclosure); ok {
		actions := plan.Actions()
		cleanupObligations := recoveryCleanupObligations(plan.RemovalCleanupObligations())
		return recoveryPlanJSONOutput{
			SchemaVersion:          contractversion.RecoveryJSON,
			Command:                "recover",
			Mode:                   mode,
			Phase:                  phase,
			AuthorityKind:          disclosure.AuthorityKind(),
			OperationID:            plan.OperationID(),
			OperationDir:           plan.OperationDir(),
			Classification:         string(plan.Classification()),
			ActionCount:            len(actions),
			CleanupObligationCount: len(cleanupObligations),
			HasErrors:              plan.HasErrors(),
			Actions:                recoveryPlanJSONActions(actions),
			CleanupObligations:     cleanupObligations,
			ContinuingFileSetFence: fileSetFenceValue,
		}, nil
	}
	if plan, ok := journal.JournalCleanupPlan(disclosure); ok {
		return recoveryPlanJSONOutput{
			SchemaVersion:          contractversion.RecoveryJSON,
			Command:                "recover",
			Mode:                   mode,
			Phase:                  phase,
			AuthorityKind:          disclosure.AuthorityKind(),
			OperationID:            plan.Authority().OperationID(),
			Classification:         string(plan.Classification()),
			ActionCount:            1,
			CleanupObligations:     []recoveryCleanupObligationOutput{},
			ContinuingFileSetFence: fileSetFenceValue,
			Actions: []recoveryPlanJSONAction{{
				Kind: string(plan.Action()),
			}},
		}, nil
	}
	return recoveryPlanJSONOutput{}, fmt.Errorf("recovery disclosure is uninitialized")
}

func managementReleaseRecoveryAction(plan journal.ManagementReleaseRecoveryPlan) recoveryPlanJSONAction {
	if state := plan.Inspection().State; state.Action != "" {
		detail := "keep the recorded management"
		if plan.Phase() == fileset.CommitPointAfter {
			detail = "finish the recorded management release"
		}
		if plan.Retiring() {
			detail += " and finish the prepared journal retirement"
		}
		control := recoveryControlOutput{Role: "state", Action: string(state.Action)}
		if visibleRecoveryReference(state.LogicalPath) && visibleRecoveryReference(state.Path) {
			control.Path = state.LogicalPath
			if state.Path != state.LogicalPath {
				control.Referent = state.Path
			}
		}
		return recoveryPlanJSONAction{Kind: "settle_management_release", Detail: detail, Controls: []recoveryControlOutput{control}}
	}

	var detail string
	switch {
	case plan.Retiring():
		detail = "retire the already-settled management release"
	case plan.FileSetCleanupPending() && plan.Phase() == fileset.CommitPointBefore:
		detail = "finish clearing the recorded file-set evidence and keep the recorded management"
	case plan.FileSetCleanupPending():
		detail = "finish clearing the recorded file-set evidence and complete the management release"
	case plan.FileSetDisposition() == fileset.RecoveryRollback:
		detail = "restore local files as needed and keep their recorded management"
	case plan.FileSetDisposition() == fileset.RecoveryFinalize:
		detail = "confirm the selected local files and finish the recorded management release"
	case plan.Phase() == fileset.CommitPointBefore:
		detail = "keep the recorded management and retire the uncommitted release"
	default:
		detail = "finish any remaining recorded management release without changing host data"
	}

	action := recoveryPlanJSONAction{Kind: "settle_management_release", Detail: detail}
	for _, selected := range plan.LocalControls() {
		control := recoveryControlOutput{Role: string(selected.Role), Action: "confirm"}
		if plan.FileSetDisposition() == fileset.RecoveryRollback && selected.Target.Write {
			control.Action = "restore"
		}
		if visibleRecoveryReference(selected.LogicalPath) && visibleRecoveryReference(selected.Target.Path) {
			control.Path = selected.LogicalPath
			if selected.Target.Path != control.Path {
				control.Referent = selected.Target.Path
			}
		}
		action.Controls = append(action.Controls, control)
	}
	return action
}

func recoveryOperationID(disclosure journal.RecoverablePlan) string {
	if release, ok := journal.ManagementReleaseActiveRecoveryPlan(disclosure); ok {
		return release.OperationID()
	}
	if release, ok := journal.NativeReleaseActiveRecoveryPlan(disclosure); ok {
		return release.OperationID()
	}
	if native, ok := journal.NativeActiveRecoveryPlan(disclosure); ok {
		return native.OperationID()
	}
	if plan, ok := journal.ActiveRecoveryPlan(disclosure); ok {
		return plan.OperationID()
	}
	if plan, ok := journal.JournalCleanupPlan(disclosure); ok {
		return plan.Authority().OperationID()
	}
	return ""
}

func recoveryCleanupObligations(
	obligations []recovery.RemovalCleanupObligation,
) []recoveryCleanupObligationOutput {
	result := make([]recoveryCleanupObligationOutput, 0, len(obligations))
	for _, obligation := range obligations {
		result = append(result, recoveryCleanupObligationOutput{
			Action:      string(obligation.Action()),
			Readiness:   string(obligation.Readiness()),
			Reason:      string(obligation.Reason()),
			Scope:       string(obligation.Scope()),
			Destination: obligation.Destination().String(),
			Detail:      obligation.Detail(),
		})
	}
	return result
}

func recoveryPlanJSONActions(actions []recovery.Action) []recoveryPlanJSONAction {
	result := make([]recoveryPlanJSONAction, 0, len(actions))
	for _, action := range actions {
		subject, hasSubject := action.SubjectID()
		var entityID entity.ID
		if hasSubject {
			if projected, ok := topologyprojection.EntityID(subject); ok {
				entityID = projected
			}
		}
		consumerTargets := make([]string, 0, len(action.ConsumerTargets))
		for _, value := range action.ConsumerTargets {
			consumerTargets = append(consumerTargets, string(value))
		}
		var resource *recoverPlanJSONResource
		if entityID != (entity.ID{}) {
			resource = &recoverPlanJSONResource{
				Kind: ResourceKindName(entityID.Kind()),
				Name: entityID.Name(),
			}
		}
		result = append(result, recoveryPlanJSONAction{
			Kind:        string(action.Kind),
			Reason:      action.Reason,
			Subject:     planJSONSubjectFor(subject),
			ResourceID:  recoveryEntityIDString(entityID),
			Resource:    resource,
			Target:      string(action.Target),
			Targets:     consumerTargets,
			Scope:       string(action.Scope),
			Destination: action.Destination,
			ContentPath: action.ContentPath,
			ContentKind: string(action.ContentKind),
			BackupPath:  action.BackupPath,
			BackupHash:  action.BackupHash,
			BackupKind:  action.BackupKind,
			Detail:      action.Detail,
		})
	}

	return result
}

func recoveryEntityIDString(entityID entity.ID) string {
	if entityID == (entity.ID{}) {
		return ""
	}
	return ResourceReference(entityID.Kind(), entityID.Name())
}
