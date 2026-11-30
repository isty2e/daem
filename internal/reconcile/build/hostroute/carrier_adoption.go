package hostroute

import (
	"fmt"
	"sort"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/realization"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// CarrierAdoptionInput contains the current pure facts needed to classify
// explicit external-carrier adoption. StoreAvailable means both selected-scope
// claim stores required by the assessment were loaded successfully.
type CarrierAdoptionInput struct {
	Intents         CarrierIntents
	SelectedTargets reconcile.SelectedTargets
	Observations    relationobserve.Batch
	CurrentOwner    stateauthority.Authority
	Relations       []reconcile.RelationAction
	AllClaims       []durablecarrier.ManagedCarrierClaim
	ManageExisting  bool
	StoreAvailable  bool
}

// BuildCarrierAdoptionActions plans one immutable state-only adoption decision
// for every selected locked carrier relation. It performs no host or store I/O.
func BuildCarrierAdoptionActions(
	input CarrierAdoptionInput,
) ([]carrieradoption.Action, error) {
	if err := input.CurrentOwner.Validate(); err != nil {
		return nil, fmt.Errorf("carrier adoption current owner: %w", err)
	}
	for index, claim := range input.AllClaims {
		if err := claim.Validate(); err != nil {
			return nil, fmt.Errorf("carrier adoption claim[%d]: %w", index, err)
		}
	}
	records := input.Intents.selected(input.SelectedTargets)
	actions := make([]carrieradoption.Action, 0, len(records))
	withoutAdoption := make(map[topology.SubjectID]bool)
	for _, action := range input.Relations {
		withoutAdoption[action.Subject()] = action.Kind() == reconcile.ActionRetain ||
			action.Reason() == reconcile.ReasonCodexHomeUnqualified
	}
	for _, item := range records {
		if item.lockBlock != reconcile.ReasonNone || withoutAdoption[item.contract.SubjectID()] {
			continue
		}
		retainedPinChange := false
		for _, claim := range input.AllClaims {
			if !claim.Owner().Equal(input.CurrentOwner) {
				continue
			}
			if _, err := claim.PinTransitionTo(item.contract); err == nil {
				retainedPinChange = true
				break
			}
		}
		if retainedPinChange {
			continue
		}

		correlation, err := carrierAdoptionCorrelation(
			item.contract,
			item.relation,
			input.Observations,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q observation: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(item.contract)
		if err != nil {
			return nil, fmt.Errorf("plan carrier adoption %q identity: %w", item.contract.SubjectID().Key(), err)
		}
		if !admitted {
			return nil, fmt.Errorf(
				"plan carrier adoption %q requires admitted carrier identity",
				item.contract.SubjectID().Key(),
			)
		}
		acquisition, err := lock.DelegatedOperationRequest(item.contract, lock.OperationInstall)
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q acquisition request: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		removal, err := resolveCurrentCarrierRemovalRoute(identity, acquisition)
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q removal lifecycle: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		installAdmission, err := carrierRelationInstallAdmission(item.contract, reconcile.ReasonNone)
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q install admission: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		installRoute := carrieradoption.InstallRouteRefused
		if installAdmission.AllowsHostRouteInvocation() {
			installRoute = carrieradoption.InstallRouteAdmitted
		}
		lifecycle, err := carrieradoption.NewLifecycle(carrieradoption.LifecycleInput{
			Locked:         item.contract,
			InstallRoute:   installRoute,
			RemovalRoute:   removal,
			StoreAvailable: input.StoreAvailable,
		})
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q lifecycle: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		var codexHome pathauthority.Reference
		if identity.Target() == target.TargetCodex {
			codexHome = input.Observations.CodexHome()
		}
		action, err := carrieradoption.NewAction(carrieradoption.ActionInput{
			CodexHome:      codexHome,
			Locked:         item.contract,
			Observation:    correlation,
			CurrentOwner:   input.CurrentOwner,
			Claims:         input.AllClaims,
			Lifecycle:      lifecycle,
			ManageExisting: input.ManageExisting,
		})
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q: %w",
				item.contract.SubjectID().Key(),
				err,
			)
		}
		actions = append(actions, action)
	}
	sort.Slice(actions, func(left int, right int) bool {
		return actions[left].Compare(actions[right]) < 0
	})
	return actions, nil
}

func carrierAdoptionCorrelation(
	locked lock.LockedSubjectContract,
	relation realization.DelegatedRelation,
	observations relationobserve.Batch,
) (relationobserve.CorrelationResult, error) {
	key, err := relationobserve.NewCorrelationKey(
		locked.SubjectID(),
		relation.ExpectedRelation(),
	)
	if err != nil {
		return relationobserve.CorrelationResult{}, err
	}
	if correlation, present := observations.Correlation(key); present {
		return correlation, nil
	}
	return relationobserve.Correlate(
		relation.ExpectedRelation(),
		relationobserve.UnsupportedInventory(),
	), nil
}
