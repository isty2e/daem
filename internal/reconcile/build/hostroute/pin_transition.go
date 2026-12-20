package hostroute

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
)

func pinTransitionRelationAction(input RelationInput, item carrierRelationRecord, records []carrierRelationRecord, ordinary reconciliation.RelationAction) (reconciliation.RelationAction, error) {
	for _, claim := range input.ManagedClaims {
		if !claim.Owner().Equal(input.CurrentOwner) || claim.Identity().RelationSubject() != ordinary.Subject() {
			continue
		}
		transition, err := claim.PinTransitionFor(item.Identity(), item.Request())
		if err != nil {
			if claim.RequireStable() != nil {
				return ordinary.BlockForPinTransition(), nil
			}
			continue
		}
		before, err := carrierRelationCorrelation(claim.Identity(), input.Observations, reconciliation.ObservationRequireCurrent)
		if err != nil {
			return reconciliation.RelationAction{}, err
		}
		after, _ := ordinary.Correlation()
		return reconciliation.NewPinTransitionAction(reconciliation.PinTransitionActionInput{
			Transition: transition, CurrentClaim: claim,
			BeforeCorrelation: before, AfterCorrelation: after,
			RouteAdmission: ordinary.RouteAdmission(),
			Exclusive:      pinTransitionExclusive(input, records, transition),
		})
	}

	for _, claim := range input.ManagedClaims {
		if claim.RequireStable() != nil && durablecarrier.SharesPiGitFootprint(claim.Identity(), ordinary.CarrierIdentity()) {
			return ordinary.BlockForPinTransition(), nil
		}
	}
	return ordinary, nil
}

func pinTransitionExclusive(input RelationInput, records []carrierRelationRecord, transition durablecarrier.PinTransition) bool {
	before := transition.Before()
	if _, err := transition.Reserve(input.ManagedClaims); err != nil {
		return false
	}
	for _, pending := range input.PendingInstalls {
		if durablecarrier.SharesPiGitFootprint(pending.Identity(), transition.Identity()) {
			return false
		}
	}
	for _, pending := range input.PendingRemovals {
		if durablecarrier.SharesPiGitFootprint(pending.Identity(), transition.Identity()) {
			return false
		}
	}
	for _, item := range records {
		if item.Identity().RelationSubject() == before.Identity().RelationSubject() {
			continue
		}
		if durablecarrier.SharesPiGitFootprint(item.Identity(), transition.Identity()) {
			return false
		}
	}
	return true
}
