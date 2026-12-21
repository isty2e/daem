package recoveryoperation

import (
	"errors"
	"testing"
)

// Keep the expected trace independent of both the gate and the filesystem operations.
func activeRetirementRuntimeSteps(control RetirementExecutionStep) []RetirementExecutionStep {
	return []RetirementExecutionStep{
		RetirementStepValidateActivePlan, RetirementStepValidatePreparedLayout,
		RetirementStepValidateActiveIdentity, control, RetirementStepValidateActiveRecord,
		RetirementStepRetireActiveJournal, RetirementStepValidatePhaseAdvanceLayout,
		RetirementStepAdvanceRecord, RetirementStepValidateFinalizingLayout,
		RetirementStepCleanupResidue, RetirementStepRetireControl, RetirementStepCleanupGarbage,
	}
}

func TestActiveRetirementExecutionStopsAtTheFirstFailure(t *testing.T) {
	failure := errors.New("retirement failed")
	for _, control := range []RetirementExecutionStep{RetirementStepPublishControl, RetirementStepControlPresent} {
		steps := activeRetirementRuntimeSteps(control)
		for stop := 0; stop <= len(steps); stop++ {
			if stop < len(steps) && steps[stop] == RetirementStepControlPresent {
				continue
			}
			execution := NewActiveRetirementExecution()
			var cause error
			for i, step := range steps {
				if err := execution.AdmitRetirementStep(step); err != nil {
					t.Fatalf("admit step %d: %v", step, err)
				}
				if err := execution.SettleRetirementStep(step, i != stop); err != nil {
					t.Fatalf("settle step %d: %v", step, err)
				}
				if i == stop {
					cause = failure
					if i+1 < len(steps) && execution.AdmitRetirementStep(steps[i+1]) == nil {
						t.Fatalf("admitted a successor after step %d failed", step)
					}
					break
				}
			}
			if err := execution.Finish(cause); err != cause {
				t.Fatalf("control %d, stop %d: got %v, want %v", control, stop, err, cause)
			}
		}
	}
}

func TestRetirementInterruptionBetweenStepsKeepsOriginalError(t *testing.T) {
	execution := NewActiveRetirementExecution()
	if err := executeRetirementStep(execution, RetirementStepValidateActivePlan, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	interrupted := errors.New("visibility check failed")
	if err := execution.Finish(interrupted); err != interrupted {
		t.Fatalf("interruption between settled steps: got %v, want only %v", err, interrupted)
	}

	execution = NewActiveRetirementExecution()
	if err := execution.AdmitRetirementStep(RetirementStepValidateActivePlan); err != nil {
		t.Fatal(err)
	}
	if err := execution.Finish(interrupted); err == interrupted || !errors.Is(err, interrupted) {
		t.Fatalf("missing settlement must be reported alongside the interruption: %v", err)
	}
}

func TestActiveRetirementExecutionMismatchDoesNotConsumeExpectedStep(t *testing.T) {
	execution := NewActiveRetirementExecution()
	if err := execution.AdmitRetirementStep(RetirementStepValidatePreparedLayout); err == nil {
		t.Fatal("mismatched active retirement step was admitted")
	}
	first := RetirementStepValidateActivePlan
	if err := execution.AdmitRetirementStep(first); err != nil {
		t.Fatalf("admit expected step after mismatch: %v", err)
	}
	if err := execution.AdmitRetirementStep(first); err == nil {
		t.Fatal("active retirement admitted a duplicate pending step")
	}
	if err := execution.SettleRetirementStep(RetirementStepValidatePreparedLayout, true); err == nil {
		t.Fatal("active retirement settled a step that was not admitted")
	}
	if err := execution.SettleRetirementStep(first, true); err != nil {
		t.Fatalf("settle expected step: %v", err)
	}
	if err := execution.Finish(nil); err == nil {
		t.Fatal("under-consumed active retirement finished successfully")
	}
}
