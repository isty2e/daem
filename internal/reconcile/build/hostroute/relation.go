package hostroute

import (
	"fmt"
	"sort"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
)

type carrierRelationRecord struct {
	durablecarrier.InstallBinding
	observationPolicy reconciliation.RelationObservationPolicy
	lockBlock         reconciliation.RelationReasonCode
}

// RelationInput separates current passive evidence from durable management
// facts. Neither pending installs nor claims may alter passive correlation.
type RelationInput struct {
	Intents         CarrierIntents
	SelectedTargets reconciliation.SelectedTargets
	Observations    relationobserve.Batch
	CurrentOwner    stateauthority.Authority
	PendingInstalls []durablecarrier.PendingCarrierInstall
	PendingRemovals []durablecarrier.PendingCarrierRemoval
	ManagedClaims   []durablecarrier.ManagedCarrierClaim
}

// BuildRelationActions classifies selected carrier requests from lock proofs,
// passive observations and recorded work. It never invokes host routes.
func BuildRelationActions(input RelationInput) ([]reconciliation.RelationAction, error) {
	if err := validateRelationManagementFacts(input.PendingInstalls, input.ManagedClaims); err != nil {
		return nil, err
	}
	if err := input.CurrentOwner.Validate(); err != nil {
		return nil, fmt.Errorf("relation current owner: %w", err)
	}
	records := input.Intents.selected(input.SelectedTargets)
	actions := make([]reconciliation.RelationAction, 0, len(records))
	for _, item := range records {
		subject := item.Identity().RelationSubject()
		admission, err := item.installAdmission()
		if err != nil {
			return nil, fmt.Errorf("plan carrier relation %q: %w", subject.Key(), err)
		}
		correlation, err := carrierRelationCorrelation(
			item.Identity(),
			input.Observations,
			admission.ObservationPolicy(),
		)
		if err != nil {
			return nil, fmt.Errorf("plan carrier relation %q observation identity: %w", subject.Key(), err)
		}
		action, err := buildCarrierRelationAction(
			item,
			correlation,
			admission,
			input.custodyFor(item, correlation),
		)
		if err != nil {
			return nil, fmt.Errorf("plan carrier relation %q: %w", subject.Key(), err)
		}
		action, err = pinTransitionRelationAction(input, item, records, action)
		if err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	sort.SliceStable(actions, func(left int, right int) bool {
		return actions[left].Compare(actions[right]) < 0
	})
	return actions, nil
}

func carrierRelationCorrelation(
	identity durablecarrier.ManagedCarrierIdentity,
	observations relationobserve.Batch,
	observationPolicy reconciliation.RelationObservationPolicy,
) (relationobserve.CorrelationResult, error) {
	if observationPolicy == reconciliation.ObservationAttemptWhenUnsupported {
		return relationobserve.Correlate(
			identity.ExpectedRelation(),
			relationobserve.UnsupportedInventory(),
		), nil
	}
	key, err := relationobserve.NewCorrelationKey(
		identity.RelationSubject(),
		identity.ExpectedRelation(),
	)
	if err != nil {
		return relationobserve.CorrelationResult{}, err
	}
	if correlation, ok := observations.Correlation(key); ok {
		return correlation, nil
	}
	return relationobserve.Correlate(
		identity.ExpectedRelation(),
		relationobserve.UnsupportedInventory(),
	), nil
}

func buildCarrierRelationAction(
	item carrierRelationRecord,
	correlation relationobserve.CorrelationResult,
	admission reconciliation.RelationRouteAdmissionDecision,
	custody relationCustody,
) (reconciliation.RelationAction, error) {
	return reconciliation.NewRelationAction(reconciliation.RelationActionInput{
		CarrierIdentity:       item.Identity(),
		RouteRequest:          item.Request(),
		Correlation:           correlation,
		RouteAdmission:        admission,
		PendingInstallPresent: custody.pendingInstall,
		ManagedClaimPresent:   custody.managed,
		Scope:                 custody.scope,
		LockBlock:             item.lockBlock,
	})
}

func validateRelationManagementFacts(
	pending []durablecarrier.PendingCarrierInstall,
	claims []durablecarrier.ManagedCarrierClaim,
) error {
	for index, candidate := range pending {
		if err := candidate.Validate(); err != nil {
			return fmt.Errorf("relation pending install[%d]: %w", index, err)
		}
	}
	for index, candidate := range claims {
		if err := candidate.Validate(); err != nil {
			return fmt.Errorf("relation managed claim[%d]: %w", index, err)
		}
	}
	return nil
}

type relationCustody struct {
	pendingInstall bool
	managed        bool
	scope          reconciliation.AcquisitionScope
}

func (input RelationInput) custodyFor(item carrierRelationRecord, observed relationobserve.CorrelationResult) relationCustody {
	var result relationCustody
	subject := item.Identity().RelationSubject()
	scoped := item.Identity().Planning().Home != ""
	home := observed.Namespace()
	unavailable := observed.State() == relationobserve.StateUnavailableEvidence
	openAttempt := false
	for _, pending := range input.PendingInstalls {
		if !pending.Owner().Equal(input.CurrentOwner) || pending.Identity().RelationSubject() != subject {
			continue
		}
		if scoped && (unavailable || !pending.QualifiesAt(home)) {
			result.scope = reconciliation.BlockUnqualifiedAcquisition(pending.CodexHome())
			return result
		}
		openAttempt = true
		result.pendingInstall = result.pendingInstall || (pending.Identity().ExactEqual(item.Identity()) && pending.InstallRequest().Equal(item.Request()))
	}
	if scoped {
		for _, removal := range input.PendingRemovals {
			claim := removal.Claim()
			if !claim.Owner().Equal(input.CurrentOwner) || claim.Identity().RelationSubject() != subject {
				continue
			}
			if unavailable || !claim.QualifiesAt(home) {
				result.scope = reconciliation.BlockUnqualifiedAcquisition(claim.CodexHome())
				return result
			}
			openAttempt = true
		}
	}
	for _, claim := range input.ManagedClaims {
		if !claim.Owner().Equal(input.CurrentOwner) || claim.Identity().RelationSubject() != subject {
			continue
		}
		exact := item.Matches(claim)
		result.managed = result.managed || exact
		if scoped && (!claim.QualifiesAt(home) || unavailable) {
			result.scope = reconciliation.BlockUnqualifiedAcquisition(claim.CodexHome())
			if !openAttempt && exact {
				result.scope = reconciliation.RetainAcquisition(claim.CodexHome())
			}
			return result
		}
	}
	if scoped && unavailable {
		result.scope = reconciliation.BlockUnqualifiedAcquisition(pathauthority.Reference{})
	}
	return result
}

func (item carrierRelationRecord) installAdmission() (reconciliation.RelationRouteAdmissionDecision, error) {
	if item.lockBlock != reconciliation.ReasonNone {
		return reconciliation.NewRelationRouteAdmissionDecision(reconciliation.RelationRouteAdmissionSpec{
			Row:               reconciliation.RouteAdmissionRowInstallCarrier,
			RequestedOutcome:  reconciliation.AdmissionOutcomeOrdinaryMutation,
			SelectedOutcome:   reconciliation.AdmissionOutcomeBlocked,
			ObservationPolicy: reconciliation.ObservationRequireCurrent,
		})
	}
	// This cites the selected RA-01 fact. BuildRelationActions only plans
	// relation facts; workflow/apply owns any later host invocation.
	return reconciliation.NewRelationRouteAdmissionDecision(reconciliation.RelationRouteAdmissionSpec{
		Row:               reconciliation.RouteAdmissionRowInstallCarrier,
		RequestedOutcome:  reconciliation.AdmissionOutcomeOrdinaryMutation,
		SelectedOutcome:   reconciliation.AdmissionOutcomeHostDelegated,
		ObservationPolicy: item.observationPolicy,
	})
}
