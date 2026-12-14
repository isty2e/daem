package recoveryoperation

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
)

// ManagementReleaseBlockedError retains the known active journal when its
// recovery plan cannot be qualified. The journal alone is not a usable plan.
type ManagementReleaseBlockedError struct {
	Err error
}

func (blocked *ManagementReleaseBlockedError) Error() string {
	return fmt.Sprintf("%v; cannot plan recovery for the active management release", blocked.Err)
}

func (blocked *ManagementReleaseBlockedError) Unwrap() []error {
	return []error{ErrInterruptedApply, blocked.Err}
}

// ManagementReleaseControl keeps the selected logical name paired with the
// exact file-set entry qualified for this role, including a symlink referent.
type ManagementReleaseControl struct {
	Role        journalrecord.ReleaseControlRole
	LogicalPath string
	Target      fileset.RecoveryTarget
}

type StateAction string

const (
	ConfirmState  StateAction = "confirm"
	RecreateState StateAction = "recreate"
	UndoState     StateAction = "undo"
)

// ReleaseStateDecision binds disclosure and write authority to one observation.
// An absent entry has no revision. The journal supplies the desired bytes.
type ReleaseStateDecision struct {
	Action      StateAction
	LogicalPath string
	Path        string
	Revision    string
}

func (state ReleaseStateDecision) Writes() bool {
	return state.Action == RecreateState || state.Action == UndoState
}

// ManagementReleaseInspection projects qualified local evidence, not write authority.
// Phase is the expected terminal phase. State repair and file-set recovery are disjoint.
type ManagementReleaseInspection struct {
	Phase       fileset.CommitPointPhase
	Disposition fileset.RecoveryDisposition
	Controls    []ManagementReleaseControl
	Cleanup     fileset.CommitCleanup
	State       ReleaseStateDecision
	Retiring    bool
}

// ManagementReleaseRecoveryPlan keeps the selected active journal separate from
// cleanup-only recovery. Its local targets are qualified locators, not paths from the record.
type ManagementReleaseRecoveryPlan struct {
	source     journalinventory.ActiveJournal
	inventory  recoverableInventoryAuthority
	inspection ManagementReleaseInspection
}

func (ManagementReleaseRecoveryPlan) recoverablePlan() {}

func (plan ManagementReleaseRecoveryPlan) Clone() RecoverablePlan {
	plan.inspection.Controls = plan.LocalControls()
	return plan
}

func (ManagementReleaseRecoveryPlan) AuthorityKind() RecoveryAuthorityKind {
	return RecoveryAuthorityActiveJournal
}

func (plan ManagementReleaseRecoveryPlan) HasErrors() bool {
	return plan.inspection.Phase == ""
}

func (plan ManagementReleaseRecoveryPlan) OperationID() string {
	return plan.source.Identity().OperationID()
}

func (plan ManagementReleaseRecoveryPlan) OperationDir() string {
	return plan.source.OperationDir()
}

func (plan ManagementReleaseRecoveryPlan) Source() journalinventory.ActiveJournal { return plan.source }

func (plan ManagementReleaseRecoveryPlan) Phase() fileset.CommitPointPhase {
	return plan.inspection.Phase
}

func (plan ManagementReleaseRecoveryPlan) Retiring() bool { return plan.inspection.Retiring }

func (plan ManagementReleaseRecoveryPlan) FileSetDisposition() fileset.RecoveryDisposition {
	return plan.inspection.Disposition
}

func (plan ManagementReleaseRecoveryPlan) FileSetCleanupPending() bool {
	return plan.inspection.Cleanup.Phase() != ""
}

func (plan ManagementReleaseRecoveryPlan) LocalControls() []ManagementReleaseControl {
	return slices.Clone(plan.inspection.Controls)
}

// Inspection returns the qualified recovery direction and its selected controls.
func (plan ManagementReleaseRecoveryPlan) Inspection() ManagementReleaseInspection {
	observation := plan.inspection
	observation.Controls = plan.LocalControls()
	return observation
}

func (plan ManagementReleaseRecoveryPlan) ObservationFingerprint() string {
	evidence := fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s\x00%t",
		plan.source.Identity().JournalAuthorityFingerprint(), plan.Phase(), plan.FileSetDisposition(), plan.inspection.Cleanup.Fingerprint(), plan.Retiring())
	if state := plan.inspection.State; state.Action != "" {
		evidence = fmt.Appendf(evidence, "\x00%s\x00%s\x00%s\x00%s", state.Action, state.LogicalPath, state.Path, state.Revision)
	}
	return journalrecord.Fingerprint(evidence)
}

func (plan ManagementReleaseRecoveryPlan) SameExecutionAuthority(other RecoverablePlan) bool {
	typed, ok := other.(ManagementReleaseRecoveryPlan)
	return ok && !plan.HasErrors() && !typed.HasErrors() && plan.source.SameSource(typed.source) &&
		plan.inventory.equal(typed.inventory) && plan.Phase() == typed.Phase() &&
		plan.FileSetDisposition() == typed.FileSetDisposition() && plan.Retiring() == typed.Retiring() &&
		plan.inspection.State == typed.inspection.State &&
		plan.inspection.Cleanup == typed.inspection.Cleanup && slices.Equal(plan.inspection.Controls, typed.inspection.Controls)
}

func ManagementReleaseActiveRecoveryPlan(selection RecoverablePlan) (ManagementReleaseRecoveryPlan, bool) {
	plan, ok := selection.(ManagementReleaseRecoveryPlan)
	return plan, ok
}

func loadManagementReleaseRecoveryPlan(ctx context.Context, options PlanLoadOptions, inventory journalinventory.RootInventory) (ManagementReleaseRecoveryPlan, error) {
	if options.InspectManagementRelease == nil {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release requires its recovery inspector")
	}
	if !options.TreeBaseline.Empty() {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("a baseline tree requires an active journal with a recorded directory")
	}
	source := *inventory.Active()
	observation, err := options.InspectManagementRelease(ctx, source)
	if err != nil {
		return ManagementReleaseRecoveryPlan{}, err
	}

	prepared := inventory.Decision().State() == retirement.StatePrepared
	if observation.Retiring != prepared || (prepared && observation.Disposition != "") ||
		(observation.Phase != fileset.CommitPointBefore && observation.Phase != fileset.CommitPointAfter) {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release phase or retirement changed during inspection")
	}
	if phase := observation.Cleanup.Phase(); phase != "" && (phase != observation.Phase || prepared || observation.Disposition != "") {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release cleanup did not select a single terminal phase")
	}
	release, _ := source.Record().ManagementRelease()
	if _, bound := release.StateStorage(); bound {
		state := observation.State
		if observation.Disposition != "" || observation.Cleanup.Phase() != "" || state.Path == "" || state.LogicalPath == "" ||
			(state.Action != ConfirmState && !state.Writes()) || state.Action == UndoState && (prepared || observation.Phase != fileset.CommitPointBefore) {
			return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release requires a single qualified State action")
		}
	} else if observation.State != (ReleaseStateDecision{}) {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("a file-set release has no State recovery images")
	}
	switch observation.Disposition {
	case "":
		if len(observation.Controls) != 0 {
			return ManagementReleaseRecoveryPlan{}, fmt.Errorf("a settled management release cannot select local recovery targets")
		}
	case fileset.RecoveryRollback:
		if observation.Phase != fileset.CommitPointBefore {
			return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release rollback did not select its before phase")
		}
	case fileset.RecoveryFinalize:
		if observation.Phase != fileset.CommitPointAfter {
			return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release finalization did not select its after phase")
		}
	default:
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("unrecognized management release file-set disposition")
	}
	authority, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return ManagementReleaseRecoveryPlan{}, err
	}
	observation.Controls = slices.Clone(observation.Controls)
	return ManagementReleaseRecoveryPlan{source: source, inventory: authority, inspection: observation}, nil
}
