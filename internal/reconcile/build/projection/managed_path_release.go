package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathReleaseInput keeps the full installed population separate from
// the selection and its ownership evidence.
type ManagedPathReleaseInput struct {
	Before              durable.Snapshot
	SelectedTargets     reconcile.SelectedTargets
	SelectedProjections reconcile.SelectedProjections
	Owner               stateauthority.Authority
	Ownership           []observe.OwnershipObservation
}

// ManagedPathRelease proposes metadata changes only. The selected old rows
// identify everything that must stay out of ordinary retirement.
type ManagedPathRelease struct {
	Retiring []durable.ManagedPathState
	After    durable.Snapshot
	Outputs  *ownership.OwnOutputRelease
}

// PlanManagedPathRelease compares recorded paths with an explicit unmanaged
// consumer against all active expectations, including unselected ones.
// Omission alone belongs to ordinary reconciliation.
func PlanManagedPathRelease(
	input ManagedPathReleaseInput,
	explicit map[topology.SubjectID]struct{},
	expectations []ManagedPathExpectation,
) (ManagedPathRelease, error) {
	if len(explicit) == 0 {
		return ManagedPathRelease{After: input.Before}, nil
	}

	inUse := make(map[managedPathAddressKey][]target.Target, len(expectations))
	selected := make(map[topology.SubjectID]bool)
	for _, expectation := range expectations {
		facts := expectation.decisionInput()
		address := managedPathAddressKey{scope: facts.Scope, destination: facts.Destination}
		inUse[address] = facts.ConsumerTargets
		selected[facts.Subject] = slices.ContainsFunc(facts.ConsumerTargets, input.SelectedTargets.Contains)
	}

	var retiring []durable.ManagedPathState
	var subjects []topology.SubjectID
	for _, state := range input.Before.ManagedPaths() {
		subject := state.Subject()
		if _, unmanaged := explicit[subject]; !unmanaged || !input.SelectedProjections.Includes(subject) {
			continue
		}
		consumers := state.ConsumerTargets()
		if !selected[subject] && !slices.ContainsFunc(consumers, input.SelectedTargets.Contains) {
			continue
		}

		id, _ := topologyprojection.EntityID(subject)
		if err := profile.ValidateManagedPathOccupancy(id, subject.Namespace(), consumers, state.Scope(), state.Destination().String(), state.ContentKind()); err != nil {
			return ManagedPathRelease{}, fmt.Errorf("qualify installed placement %q: %w", subject, err)
		}
		for _, consumer := range consumers {
			if !input.SelectedTargets.Contains(consumer) {
				return ManagedPathRelease{}, fmt.Errorf("cannot release %q: recorded consumer %s is outside the selection", state.Destination(), consumer)
			}
		}

		// A rename can keep the subject; a new resource can reuse the path.
		address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
		if users := inUse[address]; len(users) != 0 {
			return ManagedPathRelease{}, fmt.Errorf("cannot release %q: still managed for %v", state.Destination(), users)
		}
		retiring = append(retiring, state)
		subjects = append(subjects, subject)
	}

	outputs, err := managedPathReleaseClaims(input, retiring)
	if err != nil {
		return ManagedPathRelease{}, err
	}
	after, err := input.Before.WithoutManagedProjections(subjects)
	if err != nil {
		return ManagedPathRelease{}, err
	}
	return ManagedPathRelease{Retiring: retiring, After: after, Outputs: outputs}, nil
}

func managedPathReleaseClaims(input ManagedPathReleaseInput, retiring []durable.ManagedPathState) (*ownership.OwnOutputRelease, error) {
	if !slices.ContainsFunc(retiring, func(state durable.ManagedPathState) bool { return state.Scope() == target.ScopeGlobal }) {
		return nil, nil
	}
	observations, conflicts, err := ownershipObservations(input.Ownership)
	if err != nil {
		return nil, err
	}

	var claims []ownership.Claim
	for _, state := range retiring {
		if state.Scope() != target.ScopeGlobal {
			continue
		}
		address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
		if reason, detail := managedPathPlacementOwnershipBlock(address, state.Subject(), true, input.Owner, observations, conflicts); reason != "" {
			return nil, fmt.Errorf("cannot release %q: %s: %s", state.Destination(), reason, detail)
		}
		key := ownershipObservationKey{destination: state.Destination(), footprint: output.WholePathFootprint()}
		claim, _ := observations[key].Claim().Get()
		claims = append(claims, claim)
	}

	release, err := ownership.NewOwnOutputRelease(input.Owner, claims, nil)
	if err != nil {
		return nil, err
	}
	return &release, nil
}
