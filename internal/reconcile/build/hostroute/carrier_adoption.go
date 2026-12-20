package hostroute

import (
	"fmt"
	"sort"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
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
		withoutAdoption[action.Subject()] = action.AcquisitionLocationRestricted()
	}
	for _, item := range records {
		identity := item.Identity()
		subject := identity.RelationSubject()
		if item.lockBlock != reconcile.ReasonNone || withoutAdoption[subject] {
			continue
		}
		retainedPinChange := false
		for _, claim := range input.AllClaims {
			if !claim.Owner().Equal(input.CurrentOwner) {
				continue
			}
			if _, err := claim.PinTransitionFor(identity, item.Request()); err == nil {
				retainedPinChange = true
				break
			}
		}
		if retainedPinChange {
			continue
		}

		correlation, err := carrierRelationCorrelation(identity, input.Observations, reconcile.ObservationRequireCurrent)
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q observation: %w",
				subject.Key(),
				err,
			)
		}
		removal, err := resolveCurrentCarrierRemovalRoute(identity, item.Request())
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q removal lifecycle: %w",
				subject.Key(),
				err,
			)
		}
		installAdmission, err := item.installAdmission()
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q install admission: %w",
				subject.Key(),
				err,
			)
		}
		installRoute := carrieradoption.InstallRouteRefused
		if installAdmission.AllowsHostRouteInvocation() {
			installRoute = carrieradoption.InstallRouteAdmitted
		}
		lifecycle, err := carrieradoption.NewLifecycle(carrieradoption.LifecycleInput{
			Install:        item.InstallBinding,
			InstallRoute:   installRoute,
			RemovalRoute:   removal,
			StoreAvailable: input.StoreAvailable,
		})
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q lifecycle: %w",
				subject.Key(),
				err,
			)
		}
		action, err := carrieradoption.NewAction(carrieradoption.ActionInput{
			Observation:    correlation,
			CurrentOwner:   input.CurrentOwner,
			Claims:         input.AllClaims,
			Lifecycle:      lifecycle,
			ManageExisting: input.ManageExisting,
		})
		if err != nil {
			return nil, fmt.Errorf(
				"plan carrier adoption %q: %w",
				subject.Key(),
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
