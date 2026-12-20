package hostroute

import (
	"fmt"
	"sort"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

// CarrierAbsenceInput separates current-authority candidates from the complete
// claim set used to derive daem-known occupancy.
type CarrierAbsenceInput struct {
	Intents         CarrierIntents
	SelectedTargets reconcile.SelectedTargets
	Observations    relationobserve.Batch
	CurrentOwner    stateauthority.Authority
	AllClaims       []durablecarrier.ManagedCarrierClaim
	PendingRemovals []durablecarrier.PendingCarrierRemoval
}

// Only claims of the selected owner can retire. Other claims still
// participate in occupancy, even if they are outside the selection.
func (input CarrierAbsenceInput) candidates() (absenceCandidates, error) {
	if err := input.CurrentOwner.Validate(); err != nil {
		return nil, fmt.Errorf("carrier absence current owner: %w", err)
	}
	records := input.Intents.selected(input.SelectedTargets)
	claims, err := canonicalCarrierClaims(input.AllClaims)
	if err != nil {
		return nil, err
	}
	pendingByClaim, err := pendingCarrierRemovals(
		input.PendingRemovals,
		input.CurrentOwner,
		claims,
	)
	if err != nil {
		return nil, err
	}
	byCarrier := make(map[extensiontopology.Carrier][]durablecarrier.ManagedCarrierClaim)
	for _, claim := range claims {
		carrier := claim.Identity().Carrier()
		byCarrier[carrier] = append(byCarrier[carrier], claim)
	}

	var candidates absenceCandidates
	for index, claim := range claims {
		if !claim.Owner().Equal(input.CurrentOwner) ||
			!input.SelectedTargets.Contains(claim.Identity().Target()) {
			continue
		}
		occupancy, err := claim.RemovalOccupancy(byCarrier[claim.Identity().Carrier()])
		if err != nil {
			return nil, err
		}
		desired := desiredStateForClaim(claim, records)
		actionInput := carrierabsence.ActionInput{
			Claim:     claim,
			Desired:   desired,
			Occupancy: occupancy,
			Route:     carrierabsence.UnavailableRoute(),
		}
		if pending, present := pendingByClaim[carrierClaimKey(claim)]; present {
			actionInput.Pending = &pending
		}
		if desired.RequestsRetirement() {
			observation, err := observationForClaim(claim, input.Observations)
			if err != nil {
				return nil, fmt.Errorf("plan carrier absence observation[%d]: %w", index, err)
			}
			actionInput.Observation = observation
		}
		candidates = append(candidates, actionInput)
	}
	return candidates, nil
}

type absenceCandidates []carrierabsence.ActionInput

func needsRemovalRoute(candidate carrierabsence.ActionInput) bool {
	return candidate.Desired.RequestsRetirement() &&
		candidate.Claim.QualifiesAt(candidate.Observation.Result.Namespace()) &&
		carrierabsence.ObservationAdmitsRouteResolution(candidate.Claim.Identity(), candidate.Observation.Result)
}

func (candidates absenceCandidates) actions() ([]carrierabsence.Action, error) {
	actions := make([]carrierabsence.Action, 0, len(candidates))
	for index, actionInput := range candidates {
		action, err := carrierabsence.NewAction(actionInput)
		if err != nil {
			return nil, fmt.Errorf("plan carrier absence claim[%d]: %w", index, err)
		}
		actions = append(actions, action)
	}
	sort.Slice(actions, func(left int, right int) bool {
		return actions[left].Compare(actions[right]) < 0
	})
	return actions, nil
}

type carrierOwnerRelationKey struct {
	statefileAuthority stateauthority.Key
	subject            topology.SubjectID
}

func carrierClaimKey(claim durablecarrier.ManagedCarrierClaim) carrierOwnerRelationKey {
	return carrierOwnerRelationKey{
		statefileAuthority: claim.Owner().Key(),
		subject:            claim.Identity().RelationSubject(),
	}
}

func canonicalCarrierClaims(
	claims []durablecarrier.ManagedCarrierClaim,
) ([]durablecarrier.ManagedCarrierClaim, error) {
	canonical := make([]durablecarrier.ManagedCarrierClaim, 0, len(claims))
	byOwnerRelation := make(map[carrierOwnerRelationKey]durablecarrier.ManagedCarrierClaim, len(claims))
	for index, claim := range claims {
		if err := claim.Validate(); err != nil {
			return nil, fmt.Errorf("carrier absence claim[%d]: %w", index, err)
		}
		key := carrierClaimKey(claim)
		if existing, present := byOwnerRelation[key]; present {
			if existing.ExactEqual(claim) {
				continue
			}
			return nil, fmt.Errorf(
				"carrier absence claims conflict for owner %q relation %q",
				key.statefileAuthority.String(),
				key.subject,
			)
		}
		byOwnerRelation[key] = claim
		canonical = append(canonical, claim)
	}
	sort.Slice(canonical, func(left int, right int) bool {
		if order := canonical[left].Owner().Key().Compare(canonical[right].Owner().Key()); order != 0 {
			return order < 0
		}
		return topology.CompareSubjectID(
			canonical[left].Identity().RelationSubject(),
			canonical[right].Identity().RelationSubject(),
		) < 0
	})
	return canonical, nil
}

func pendingCarrierRemovals(
	values []durablecarrier.PendingCarrierRemoval,
	currentOwner stateauthority.Authority,
	claims []durablecarrier.ManagedCarrierClaim,
) (map[carrierOwnerRelationKey]durablecarrier.PendingCarrierRemoval, error) {
	claimByKey := make(map[carrierOwnerRelationKey]durablecarrier.ManagedCarrierClaim, len(claims))
	for _, claim := range claims {
		claimByKey[carrierClaimKey(claim)] = claim
	}
	pendingByClaim := make(
		map[carrierOwnerRelationKey]durablecarrier.PendingCarrierRemoval,
		len(values),
	)
	for index, pending := range values {
		if err := pending.Validate(); err != nil {
			return nil, fmt.Errorf("carrier absence pending removal[%d]: %w", index, err)
		}
		if !pending.Owner().ExactEqual(currentOwner) {
			return nil, fmt.Errorf(
				"carrier absence pending removal[%d] belongs to a foreign state authority",
				index,
			)
		}
		key := carrierClaimKey(pending.Claim())
		claim, present := claimByKey[key]
		if !present || !claim.ExactEqual(pending.Claim()) {
			return nil, fmt.Errorf(
				"carrier absence pending removal[%d] has no exact active claim",
				index,
			)
		}
		if _, duplicate := pendingByClaim[key]; duplicate {
			return nil, fmt.Errorf(
				"carrier absence pending removal[%d] duplicates one owner relation",
				index,
			)
		}
		pendingByClaim[key] = pending
	}
	return pendingByClaim, nil
}

func desiredStateForClaim(
	claim durablecarrier.ManagedCarrierClaim,
	records []carrierRelationRecord,
) carrierabsence.DesiredRelationState {
	for _, item := range records {
		if item.matchesClaim(claim) {
			return carrierabsence.DesiredRetained
		}
	}
	for _, item := range records {
		if item.contract.SubjectID() == claim.Identity().RelationSubject() {
			if item.lockBlock != reconcile.ReasonNone {
				return carrierabsence.DesiredTransitionConflict
			}
			if _, err := claim.PinTransitionFor(item.identity, item.relation.RouteRequest()); err == nil {
				return carrierabsence.DesiredRetained
			}
			if claim.Identity().SourceChangeTo(item.identity) {
				return carrierabsence.DesiredReplaced
			}
			return carrierabsence.DesiredTransitionConflict
		}
	}
	return carrierabsence.DesiredAbsent
}

func observationForClaim(
	claim durablecarrier.ManagedCarrierClaim,
	observations relationobserve.Batch,
) (relationobserve.Correlation, error) {
	key, err := relationobserve.NewCorrelationKey(
		claim.Identity().RelationSubject(),
		claim.Identity().ExpectedRelation(),
	)
	if err != nil {
		return relationobserve.Correlation{}, err
	}
	if result, present := observations.Correlation(key); present {
		return relationobserve.Correlation{Key: key, Result: result}, nil
	}
	return relationobserve.Correlation{
		Key: key,
		Result: relationobserve.Correlate(
			claim.Identity().ExpectedRelation(),
			relationobserve.UnsupportedInventory(),
		),
	}, nil
}
