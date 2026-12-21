package apply

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
)

type applyContinuationPlan struct {
	segment                   operationplan.EffectNode
	structure                 operationplan.EffectStructure
	phaseEstablished          bool
	carrierRemovalStructure   operationplan.EffectStructure
	carrierPhaseEstablished   bool
	finalRoutePrefixStructure operationplan.EffectStructure
	statefileInitiallyBound   bool
	carrierRemovals           []applyCarrierScheduleFact
	finalRoutePlan            applyFinalRoutePlan
	available                 bool
}

func (plan applyContinuationPlan) scheduledRemovals() []applyCarrierScheduleFact {
	removals := make([]applyCarrierScheduleFact, 0, len(plan.carrierRemovals))
	for _, removal := range plan.carrierRemovals {
		if removal.mode != applyCarrierScheduleNone {
			removals = append(removals, removal)
		}
	}
	return removals
}

func bindApplyContinuationPlans(reconciliation reconcile.Result, prepared, current applyContinuationPlan) error {
	if err := bindApplyFinalRoutePlans(prepared, current); err != nil {
		return err
	}
	_, err := bindCarrierRemovalPlans(reconciliation.CarrierAbsences(), prepared, current)
	return err
}

func (plan applyContinuationPlan) equal(other applyContinuationPlan) bool {
	return plan.statefileInitiallyBound == other.statefileInitiallyBound &&
		plan.phaseEstablished == other.phaseEstablished &&
		plan.carrierPhaseEstablished == other.carrierPhaseEstablished &&
		plan.structure.Equal(other.structure) &&
		plan.finalRoutePrefixStructure.Equal(other.finalRoutePrefixStructure) &&
		carrierRemovalScheduleFactsEqual(plan.carrierRemovals, other.carrierRemovals) &&
		plan.finalRoutePlan.equal(other.finalRoutePlan)
}

func carrierRemovalScheduleFactsEqual(
	left []applyCarrierScheduleFact,
	right []applyCarrierScheduleFact,
) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		leftFact := left[index]
		rightFact := right[index]
		if leftFact.ref != rightFact.ref ||
			leftFact.action.Compare(rightFact.action) != 0 ||
			!leftFact.fingerprint.Equal(rightFact.fingerprint) ||
			leftFact.mode != rightFact.mode ||
			leftFact.claimStore != rightFact.claimStore {
			return false
		}
	}
	return true
}

type applyContinuationExecution struct {
	cursor         *operationplan.EffectCursor
	statefileBound bool
	terminal       bool
}

func newApplyFinalRoutePrefixExecution(
	prepared applyContinuationPlan,
	current applyContinuationPlan,
) (*applyContinuationExecution, error) {
	if err := bindApplyFinalRoutePlans(prepared, current); err != nil {
		return nil, err
	}
	if !prepared.available || !current.available {
		return nil, fmt.Errorf("apply continuation plan is unavailable")
	}
	if !prepared.finalRoutePrefixStructure.Equal(current.finalRoutePrefixStructure) {
		return nil, fmt.Errorf("prepared and current apply continuation plans differ")
	}
	return &applyContinuationExecution{
		cursor:         current.finalRoutePrefixStructure.Begin(),
		statefileBound: current.finalRoutePlan.statefileInitiallyBound,
	}, nil
}

func (execution *applyContinuationExecution) selectAlternative(
	choiceID string,
	alternative int,
) error {
	if execution == nil || execution.cursor == nil {
		return fmt.Errorf("apply continuation execution is unavailable")
	}
	if err := execution.cursor.SelectAlternative(choiceID, alternative); err != nil {
		return fmt.Errorf("select apply continuation choice %q[%d]: %w", choiceID, alternative, err)
	}
	return nil
}

func (execution *applyContinuationExecution) consume(
	stepID string,
	kind operationplan.EffectStepKind,
) error {
	if execution == nil || execution.cursor == nil {
		return fmt.Errorf("apply continuation execution is unavailable")
	}
	if err := execution.cursor.Consume(stepID, kind); err != nil {
		return fmt.Errorf("consume apply continuation step %q/%d: %w", stepID, kind, err)
	}
	return nil
}

func (execution *applyContinuationExecution) call(
	ref string,
	kind operationplan.EffectStepKind,
	run func() error,
) error {
	if err := execution.consume(ref, kind); err != nil {
		return err
	}
	return execution.settle(ref+"/outcome", run())
}

func (execution *applyContinuationExecution) consumeTerminal(stepID string) error {
	if err := execution.consume(stepID, operationplan.EffectStepTerminal); err != nil {
		return err
	}
	execution.terminal = true
	return nil
}

func (execution *applyContinuationExecution) settle(ref string, cause error) error {
	if cause != nil {
		if err := execution.selectAlternative(ref, 1); err != nil {
			return errors.Join(cause, err)
		}
		return errors.Join(cause, execution.consumeTerminal(ref+"/failure"))
	}
	if err := execution.selectAlternative(ref, 0); err != nil {
		return err
	}
	return execution.consume(ref+"/success", operationplan.EffectStepNoOp)
}

func (execution *applyContinuationExecution) ensureStatefile(
	ctx context.Context,
	prefix string,
	authority *statefileEffectAuthority,
) error {
	if authority == nil {
		return fmt.Errorf("carrier removal statefile authority is required")
	}
	stepID := prefix + "/ensure-validate"
	kind := operationplan.EffectStepValidateDescendant
	ensure := authority.Validate
	if !execution.statefileBound {
		alternative := 1
		stepID = prefix + "/validate-existing"
		if !authority.isBound() {
			alternative = 0
			stepID = prefix + "/bind"
			kind = operationplan.EffectStepBindDescendant
			ensure = authority.Ensure
		}
		if err := execution.selectAlternative(prefix+"/initial-authority", alternative); err != nil {
			return err
		}
	}
	if err := execution.consume(stepID, kind); err != nil {
		return err
	}
	if err := execution.settle(prefix+"/ensure-outcome", ensure(ctx)); err != nil {
		return err
	}
	execution.statefileBound = true
	return nil
}

func (execution *applyContinuationExecution) validateStatefile(
	ctx context.Context,
	prefix string,
	authority *statefileEffectAuthority,
) error {
	return execution.call(prefix+"/validate", operationplan.EffectStepValidateDescendant, func() error {
		return authority.Validate(ctx)
	})
}

func (execution *applyContinuationExecution) finish(resultErr error) error {
	if execution == nil || execution.cursor == nil {
		return errors.Join(resultErr, fmt.Errorf("apply continuation execution is unavailable"))
	}
	if execution.terminal || resultErr == nil {
		return errors.Join(resultErr, execution.cursor.FinishSuccess())
	}
	return errors.Join(resultErr, execution.cursor.AbortBeforeEffect())
}
