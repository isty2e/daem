package carrierclaim

import (
	"context"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
)

func (store Store) ReservePinTransitionIfCurrent(ctx context.Context, expected durablecarrier.GlobalCarrierClaims, transition durablecarrier.PinTransition) (durablecarrier.GlobalCarrierClaims, error) {
	next, err := expected.WithReservedPinTransition(transition)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	return store.commitSuccessorIfCurrent(ctx, expected, next)
}

func (store Store) CompletePinTransitionIfCurrent(ctx context.Context, expected durablecarrier.GlobalCarrierClaims, transition durablecarrier.PinTransition, observation observerelation.CorrelationResult) (durablecarrier.GlobalCarrierClaims, error) {
	next, err := expected.WithCompletedPinTransition(transition, observation)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	return store.commitSuccessorIfCurrent(ctx, expected, next)
}
