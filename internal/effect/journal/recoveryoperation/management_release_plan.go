package recoveryoperation

import (
	"context"
	"fmt"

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
type ManagementReleaseInspection struct {
	Phase    fileset.CommitPointPhase
	State    ReleaseStateDecision
	Retiring bool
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

func (plan ManagementReleaseRecoveryPlan) Inspection() ManagementReleaseInspection {
	return plan.inspection
}

func (plan ManagementReleaseRecoveryPlan) ObservationFingerprint() string {
	state := plan.inspection.State
	evidence := fmt.Appendf(nil, "%s\x00%s\x00%t\x00%s\x00%s\x00%s\x00%s",
		plan.source.Identity().JournalAuthorityFingerprint(), plan.Phase(), plan.Retiring(),
		state.Action, state.LogicalPath, state.Path, state.Revision)
	return journalrecord.Fingerprint(evidence)
}

func (plan ManagementReleaseRecoveryPlan) SameExecutionAuthority(other RecoverablePlan) bool {
	typed, ok := other.(ManagementReleaseRecoveryPlan)
	return ok && !plan.HasErrors() && !typed.HasErrors() && plan.source.SameSource(typed.source) &&
		plan.inventory.equal(typed.inventory) && plan.inspection == typed.inspection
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
	if observation.Retiring != prepared ||
		(observation.Phase != fileset.CommitPointBefore && observation.Phase != fileset.CommitPointAfter) {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release phase or retirement changed during inspection")
	}
	state := observation.State
	if state.Path == "" || state.LogicalPath == "" ||
		(state.Action != ConfirmState && !state.Writes()) || state.Action == UndoState && (prepared || observation.Phase != fileset.CommitPointBefore) {
		return ManagementReleaseRecoveryPlan{}, fmt.Errorf("management release requires a single qualified State action")
	}
	authority, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return ManagementReleaseRecoveryPlan{}, err
	}
	return ManagementReleaseRecoveryPlan{source: source, inventory: authority, inspection: observation}, nil
}
