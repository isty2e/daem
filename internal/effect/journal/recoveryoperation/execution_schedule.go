package recoveryoperation

import (
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/effect/journal/retirement"
)

// RetirementExecution checks the steps requested by the journal against the
// selected recovery path. The journal still validates and changes the files.
type RetirementExecution struct {
	remaining []RetirementExecutionStep
	pending   RetirementExecutionStep
	failed    bool
}

func NewActiveRetirementExecution() *RetirementExecution {
	return retirementSequence([]RetirementExecutionStep{
		RetirementStepValidateActivePlan, RetirementStepValidatePreparedLayout,
		RetirementStepValidateActiveIdentity, RetirementStepPublishControl,
		RetirementStepValidateActiveRecord, RetirementStepRetireActiveJournal,
	}, true, true)
}

func NewCleanupRetirementExecution(plan retirement.CleanupPlan) (*RetirementExecution, error) {
	if plan.Action() == "" {
		return nil, fmt.Errorf("journal cleanup plan is uninitialized")
	}
	authority := plan.Authority()
	return retirementSequence([]RetirementExecutionStep{
		RetirementStepValidateCleanupAuthority, RetirementStepValidatePreparedLayout,
	}, authority.RequiresPhaseAdvance(), authority.ResiduePresent()), nil
}

func retirementSequence(steps []RetirementExecutionStep, advance, residue bool) *RetirementExecution {
	if advance {
		steps = append(steps, RetirementStepValidatePhaseAdvanceLayout, RetirementStepAdvanceRecord)
	}
	steps = append(steps, RetirementStepValidateFinalizingLayout)
	if residue {
		steps = append(steps, RetirementStepCleanupResidue)
	}
	return &RetirementExecution{remaining: append(steps, RetirementStepRetireControl, RetirementStepCleanupGarbage)}
}

func (execution *RetirementExecution) AdmitRetirementStep(step RetirementExecutionStep) error {
	if execution == nil || execution.failed || len(execution.remaining) == 0 {
		return fmt.Errorf("journal retirement has no remaining step")
	}
	if execution.pending != 0 {
		return fmt.Errorf("journal retirement step %d is awaiting settlement", execution.pending)
	}
	want := execution.remaining[0]
	// The journal may already have published this control before interruption.
	if step != want && !(want == RetirementStepPublishControl && step == RetirementStepControlPresent) {
		return fmt.Errorf("journal retirement step is %d, not %d", want, step)
	}
	execution.pending = step
	return nil
}

func (execution *RetirementExecution) SettleRetirementStep(step RetirementExecutionStep, succeeded bool) error {
	if execution == nil || step == 0 || execution.pending != step {
		return fmt.Errorf("journal retirement step %d was not admitted", step)
	}
	if !succeeded && step == RetirementStepControlPresent {
		return fmt.Errorf("an already published control has no publication failure")
	}
	execution.pending = 0
	execution.remaining = execution.remaining[1:]
	execution.failed = !succeeded
	return nil
}

// Finish rejects incomplete success and preserves the original retirement failure.
func (execution *RetirementExecution) Finish(err error) error {
	if execution == nil || execution.remaining == nil {
		return errors.Join(err, fmt.Errorf("journal retirement execution is closed or uninitialized"))
	}
	pending, failed, remaining := execution.pending, execution.failed, len(execution.remaining)
	*execution = RetirementExecution{}
	if pending != 0 {
		return errors.Join(err, fmt.Errorf("journal retirement step %d was not settled", pending))
	}
	if err != nil {
		return err
	}
	if failed {
		return fmt.Errorf("journal retirement failed without an execution error")
	}
	if remaining != 0 {
		return fmt.Errorf("journal retirement skipped %d steps", remaining)
	}
	return nil
}
