package applyprogram

import (
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output/ownership"
)

type Execution struct {
	cursor           *operationplan.EffectCursor
	promotionIndexes map[ownership.LogicalKey]int
	pendingFailure   ForwardFailure
}

type ForwardFailure uint8

const (
	noFailure ForwardFailure = iota
	FailureNoCompensation
	FailureClaimPreparation
	FailurePreparedEffects
	FailureGuardedRecovery
	failureStatefilePublication
)

// Begin checks the current plan against the one admitted for execution.
func Begin(
	prepared Plan,
	expected Plan,
) (*Execution, error) {
	if !prepared.valid {
		return nil, fmt.Errorf("prepared apply effect plan is unavailable")
	}
	if !expected.valid {
		return nil, fmt.Errorf("current apply effect plan is unavailable")
	}
	if prepared.changed != expected.changed || !prepared.SameStructure(expected) {
		return nil, fmt.Errorf("prepared and current apply effect plans differ")
	}
	return &Execution{
		cursor:           prepared.structure.Begin(),
		promotionIndexes: expected.promotionIndexes,
	}, nil
}

func (execution *Execution) RunStep(
	id string,
	kind operationplan.EffectStepKind,
	failure ForwardFailure,
	action func() error,
) error {
	if execution == nil || execution.cursor == nil {
		return fmt.Errorf("apply effect execution is unavailable")
	}
	if failure == noFailure {
		return fmt.Errorf("apply effect step %q requires a failure disposition", id)
	}
	if action == nil {
		return fmt.Errorf("apply effect step %q action is required", id)
	}
	var consumeErr error
	if kind == operationplan.EffectStepForwardEffect {
		_, consumeErr = execution.cursor.ConsumeForwardEffect(id)
	} else {
		consumeErr = execution.cursor.Consume(id, kind)
	}
	if consumeErr != nil {
		return fmt.Errorf("consume apply effect step %q: %w", id, consumeErr)
	}
	actionErr := action()
	alternative := 0
	outcomeID := id + "/outcome/success"
	outcomeKind := operationplan.EffectStepNoOp
	if actionErr != nil {
		execution.pendingFailure = failure
		alternative = 1
		outcomeID = id + "/outcome/failure"
		outcomeKind = operationplan.EffectStepTerminal
	}
	settleErr := execution.cursor.SelectAlternative(id+"/outcome", alternative)
	if settleErr == nil {
		settleErr = execution.cursor.Consume(outcomeID, outcomeKind)
	}
	if actionErr != nil {
		return errors.Join(actionErr, settleErr)
	}
	return settleErr
}

func (execution *Execution) Observe(
	id string,
	failure ForwardFailure,
	action func() error,
) error {
	return execution.RunStep(
		id,
		operationplan.EffectStepObservation,
		failure,
		action,
	)
}

func (execution *Execution) VisibilityGate(
	base VisibilityGate,
	id string,
	settlement operationplan.EffectStepKind,
	failure ForwardFailure,
) VisibilityGate {
	base.schedule = &applyVisibilityExecution{
		execution:         execution,
		id:                id,
		settlement:        settlement,
		validationFailure: failure,
		settlementFailure: failure,
		acceptanceFailure: failure,
	}
	return base
}

func (execution *Execution) StatefileVisibilityGate(
	base VisibilityGate,
) VisibilityGate {
	base.schedule = &applyVisibilityExecution{
		execution:         execution,
		id:                "apply/statefile-publication",
		settlement:        operationplan.EffectStepPersistence,
		validationFailure: FailureGuardedRecovery,
		settlementFailure: failureStatefilePublication,
		acceptanceFailure: FailureNoCompensation,
	}
	return base
}

// A failed forward step may transfer control only once, after the cursor
// reached its terminal. Recovery has its own authority and schedule.
func (execution *Execution) handoff(allowed ...ForwardFailure) (ForwardFailure, error) {
	if execution == nil || execution.cursor == nil || !slices.Contains(allowed, execution.pendingFailure) {
		return noFailure, fmt.Errorf("apply failure does not permit the requested settlement")
	}
	if err := execution.cursor.FinishHandoff(); err != nil {
		return noFailure, fmt.Errorf("finish apply forward failure handoff: %w", err)
	}
	execution.cursor = nil
	return execution.pendingFailure, nil
}

func (execution *Execution) HandoffPreHostRollback() (ForwardFailure, error) {
	return execution.handoff(FailureClaimPreparation, FailurePreparedEffects)
}

func (execution *Execution) HandoffGuardedRecovery() error {
	_, err := execution.handoff(FailureGuardedRecovery, failureStatefilePublication)
	return err
}

func (execution *Execution) SettleFailureWithoutCompensation(primary error) error {
	if _, err := execution.handoff(FailureNoCompensation, failureStatefilePublication); err != nil {
		return errors.Join(primary, err)
	}
	return primary
}

func (execution *Execution) SelectPromotion(
	key ownership.LogicalKey,
	promoted bool,
) error {
	if execution == nil || execution.cursor == nil {
		return fmt.Errorf("apply effect execution is unavailable")
	}
	prefix, err := execution.PromotionReference(key)
	if err != nil {
		return err
	}
	alternative := 0
	if promoted {
		alternative = 1
	}
	if err := execution.cursor.SelectAlternative(prefix+"/choice", alternative); err != nil {
		return err
	}
	if promoted {
		return nil
	}
	return execution.cursor.Consume(prefix+"/noop", operationplan.EffectStepNoOp)
}

func (execution *Execution) PromotionReference(
	key ownership.LogicalKey,
) (string, error) {
	if execution == nil {
		return "", fmt.Errorf("apply effect execution is unavailable")
	}
	index, present := execution.promotionIndexes[key]
	if !present {
		return "", fmt.Errorf(
			"apply ownership promotion for %q footprint %s is not scheduled",
			key.Destination,
			key.ScopeLabel(),
		)
	}
	return OwnershipPromotionReference(index), nil
}

func (execution *Execution) Finish(primary error) error {
	if execution == nil || execution.cursor == nil {
		return nil
	}
	if execution.pendingFailure != noFailure {
		return fmt.Errorf("apply forward failure settlement was not selected")
	}
	if primary != nil && execution.cursor.AbortBeforeEffect() == nil {
		execution.cursor = nil
		return nil
	}
	finishErr := execution.cursor.FinishSuccess()
	if finishErr == nil {
		execution.cursor = nil
		return nil
	}
	if primary == nil {
		return fmt.Errorf("finish apply effect execution: %w", finishErr)
	}
	return fmt.Errorf("apply effect execution remained incomplete after failure: %w", finishErr)
}

type applyVisibilityExecution struct {
	execution         *Execution
	id                string
	settlement        operationplan.EffectStepKind
	validationFailure ForwardFailure
	settlementFailure ForwardFailure
	acceptanceFailure ForwardFailure
}

func (execution *applyVisibilityExecution) validate(action func() error) error {
	if execution == nil || execution.execution == nil {
		return fmt.Errorf("apply visibility validation schedule is unavailable")
	}
	return execution.execution.RunStep(
		execution.id+"/forward",
		operationplan.EffectStepForwardEffect,
		execution.validationFailure,
		action,
	)
}

func (execution *applyVisibilityExecution) apply(action func() error) error {
	if execution == nil || execution.execution == nil {
		return fmt.Errorf("apply visibility effect schedule is unavailable")
	}
	return execution.execution.RunStep(
		execution.id+"/settlement",
		execution.settlement,
		execution.settlementFailure,
		action,
	)
}

func (execution *applyVisibilityExecution) accept(action func() error) error {
	if execution == nil || execution.execution == nil {
		return fmt.Errorf("apply visibility acceptance schedule is unavailable")
	}
	return execution.execution.RunStep(
		execution.id+"/acceptance",
		operationplan.EffectStepObservation,
		execution.acceptanceFailure,
		action,
	)
}
