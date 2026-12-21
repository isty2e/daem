package apply

import (
	"context"

	"github.com/isty2e/daem/internal/effect/metadataconversion"
	"github.com/isty2e/daem/internal/operationplan"
)

func attemptMetadataConversion(ctx context.Context, planned commandPlan) error {
	needed, err := hasForwardEffects(planned)
	if err != nil || !needed && planned.pathRelease == nil {
		return err
	}
	return metadataconversion.ConvertIfNeeded(ctx, planned.barrier)
}

func hasForwardEffects(planned commandPlan) (bool, error) {
	if planned.nativePlan == nil {
		plan, err := stateDirEffectPlanFor(planned)
		return plan.demand.EnsureCalls() != 0, err
	}
	// Before leases are acquired the native core exposes only its state transition.
	if err := planned.nativePlan.state.Validate(); err != nil {
		return false, err
	}
	input, err := applyScheduleInputFor(planned, planned.assessment.CurrentState, operationplan.EffectSequence(), false)
	if err != nil {
		return false, err
	}
	schedule, err := compileApplySchedule(input)
	if err != nil {
		return false, err
	}
	demand, err := schedule.full.ReservationDemand()
	return planned.nativePlan.state.StateChanged() || demand.EnsureCalls() != 0, err
}
