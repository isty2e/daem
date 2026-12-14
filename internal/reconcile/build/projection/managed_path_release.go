package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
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

// ManagedPathRelease separates State-only handoffs from protected paths
// that must remain under ordinary reconciliation.
type ManagedPathRelease struct {
	Retiring    []durable.ManagedPathState
	Constraints ManagedPathConstraints
	After       durable.Snapshot
	Outputs     *ownership.OwnOutputRelease
}

// PlanManagedPathRelease considers the entire installation before any
// selected consumer can be detached. Omission alone never requests handoff.
func PlanManagedPathRelease(
	input ManagedPathReleaseInput,
	excluded map[topology.SubjectID][]lockrefine.ExcludedPathUse,
	expectations []ManagedPathExpectation,
) (ManagedPathRelease, error) {
	if len(excluded) == 0 {
		return ManagedPathRelease{After: input.Before}, nil
	}

	active := indexActivePathUses(expectations)
	states := input.Before.ManagedPaths()
	conflicts := managedPathAddressConflicts(expectations, states)
	holds := make(map[topology.SubjectID]pathHold)

	var retiring []durable.ManagedPathState
	var subjects []topology.SubjectID
	for _, state := range states {
		subject := state.Subject()
		uses := excluded[subject]
		if len(uses) == 0 {
			continue
		}
		exclusions := exclusionsAt(state, uses)
		affected := exclusions.targets(state)
		if len(affected) == 0 {
			continue
		}
		consumers := state.ConsumerTargets()
		request := active.bySubject[subject]
		requestSelected := slices.ContainsFunc(request.ConsumerTargets, input.SelectedTargets.Contains)
		moves := active.movesFrom(state, input.SelectedTargets)
		selected := input.SelectedProjections.Includes(subject)
		for _, arrival := range moves {
			if input.SelectedProjections.Includes(arrival) != selected {
				return ManagedPathRelease{}, fmt.Errorf("moving a use of %q requires selecting both placements", state.Destination())
			}
		}
		if !selected {
			continue
		}
		if !requestSelected && !slices.ContainsFunc(affected, input.SelectedTargets.Contains) {
			continue
		}

		id, _ := topologyprojection.EntityID(subject)
		if err := profile.ValidateManagedPathOccupancy(id, subject.Namespace(), consumers, state.Scope(), state.Destination().String(), state.ContentKind()); err != nil {
			return ManagedPathRelease{}, fmt.Errorf("qualify installed placement %q: %w", subject, err)
		}

		address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
		if _, conflict := conflicts[address]; conflict {
			return ManagedPathRelease{}, fmt.Errorf("cannot hand off %q to another resource", state.Destination())
		}
		if request.Scope == state.Scope() && request.Destination == state.Destination() {
			leaving := slices.ContainsFunc(consumers, input.SelectedTargets.Contains)
			if leaving && !requestSelected && !slices.ContainsFunc(request.ConsumerTargets, func(t target.Target) bool {
				return slices.Contains(consumers, t)
			}) {
				return ManagedPathRelease{}, fmt.Errorf("leaving %q also requires selecting its successor from %v", state.Destination(), request.ConsumerTargets)
			}
			continue
		}

		release, err := exclusions.canRelease(state, input.SelectedTargets)
		if err != nil {
			return ManagedPathRelease{}, err
		}
		if !release {
			hold := pathHold{destination: state.Destination(), excluded: mergeManagedPathConsumers(exclusions.recorded, exclusions.possible)}
			holds[subject] = hold
			for _, arrival := range moves {
				holds[arrival] = hold
			}
			continue
		}
		if len(moves) != 0 {
			return ManagedPathRelease{}, fmt.Errorf("cannot release %q independently of a move", state.Destination())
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
	return ManagedPathRelease{
		Retiring: retiring, After: after, Outputs: outputs,
		Constraints: ManagedPathConstraints{holds: holds, excluded: excluded},
	}, nil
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
