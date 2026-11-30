package readiness

import (
	"context"

	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	lock "github.com/isty2e/daem/internal/realization/lock"
)

func resolveCarrierObservations(
	ctx context.Context,
	input relationhost.Input,
	contracts []lock.LockedSubjectContract,
	explicit *relationobserve.Batch,
) (relationobserve.Batch, error) {
	if explicit != nil {
		return explicit.Clone(), nil
	}
	return relationhost.ObserveForAssessment(ctx, input, contracts)
}
