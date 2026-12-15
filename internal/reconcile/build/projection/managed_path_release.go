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
	Context             reconcile.OperationContext
	Before              durable.Snapshot
	SelectedTargets     reconcile.SelectedTargets
	SelectedProjections reconcile.SelectedProjections
	Owner               stateauthority.Authority
	Ownership           []observe.OwnershipObservation
}

// ManagedPathRelease separates State-only handoffs from protected paths
// that must remain under ordinary reconciliation.
type ManagedPathRelease struct {
	Retiring    []reconcile.PathRelease
	Constraints ManagedPathConstraints
	After       durable.Snapshot
	Outputs     *ownership.OwnOutputRelease
}

// IncludeHookAssetReleases partitions recorded references before collapsing
// them to targets: two hooks on one target can leave at different times.
func (plan *ManagedPathRelease) IncludeHookAssetReleases(input ManagedPathReleaseInput, excluded map[topology.SubjectID]bool, installed reconcile.HookAssetUses) error {
	if len(installed) == 0 {
		return nil
	}
	observations, conflicts, err := ownershipObservations(input.Ownership)
	if err != nil {
		return err
	}

	released := make(map[topology.SubjectID]bool)
	for _, row := range plan.Retiring {
		released[row.Subject()] = true
	}
	survivors := make(reconcile.HookAssetUses)
	var claims []ownership.Claim
	var retiring []reconcile.PathRelease
	paths := plan.After.ManagedPaths()
	kept := paths[:0]
	for _, state := range paths {
		subject := state.Subject()
		uses, asset := installed[subject]
		if !asset {
			kept = append(kept, state)
			continue
		}
		explicit := excluded[subject] &&
			input.SelectedProjections.Includes(subject) && slices.ContainsFunc(state.ConsumerTargets(), input.SelectedTargets.Contains)
		affected := false
		for _, use := range uses {
			if released[use.Hook] {
				affected = true
			} else {
				survivors[subject] = append(survivors[subject], use)
			}
		}
		if !affected && !explicit {
			kept = append(kept, state)
			continue
		}
		address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
		if reason, detail := managedPathPlacementOwnershipBlock(address, subject, true, input.Owner, observations, conflicts); reason != "" {
			return fmt.Errorf("cannot change management of %q: %s: %s", state.Destination(), reason, detail)
		}

		if len(survivors[subject]) == 0 {
			if state.Scope() == target.ScopeGlobal {
				key := ownershipObservationKey{destination: state.Destination(), footprint: output.WholePathFootprint()}
				claim, _ := observations[key].Claim().Get()
				claims = append(claims, claim)
			}
			participation := pathExclusions{}.participation(nil, state.ConsumerTargets(), input.SelectedTargets)
			retiring = append(retiring, reconcile.NewPathRelease(state, participation))
			continue
		}
		if explicit {
			return fmt.Errorf("cannot release %q while managed hook %q still uses it", state.Destination(), survivors[subject][0].Hook)
		}
		consumers, _ := survivors.Consumers(subject)
		retained, err := state.RetainInstallation(consumers)
		if err != nil {
			return err
		}
		kept = append(kept, retained)
	}

	after, err := plan.After.WithManagedPaths(kept)
	if err != nil {
		return err
	}
	if len(claims) > 0 {
		var documents []ownership.OwnDocumentRelease
		if plan.Outputs != nil {
			claims = append(plan.Outputs.UnboundClaims(), claims...)
			documents = plan.Outputs.Documents()
		}
		combined, err := ownership.NewOwnOutputRelease(input.Owner, claims, documents)
		if err != nil {
			return err
		}
		plan.Outputs = &combined
	}
	plan.After = after
	plan.Retiring = append(plan.Retiring, retiring...)
	return nil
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

	var candidates []reconcile.PathRelease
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
		moves, err := active.movesFrom(state, input.SelectedTargets, input.SelectedProjections)
		if err != nil {
			return ManagedPathRelease{}, err
		}
		if !input.SelectedProjections.Includes(subject) {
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
			err := fmt.Errorf("cannot hand off %q to another resource", state.Destination())
			if input.Context != reconcile.ContextInspect {
				return ManagedPathRelease{}, err
			}
			holds[subject] = pathHold{detail: err.Error()}
			continue
		}
		if request.Scope == state.Scope() && request.Destination == state.Destination() {
			if err := requirePathSuccessor(state, request, input.SelectedTargets); err != nil {
				if input.Context != reconcile.ContextInspect {
					return ManagedPathRelease{}, err
				}
				holds[subject] = pathHold{detail: err.Error()}
			}
			continue
		}

		release, err := exclusions.canRelease(state, input.SelectedTargets)
		if err == nil && release && len(moves) != 0 {
			err = fmt.Errorf("cannot release %q independently of a move", state.Destination())
		}
		if err != nil && input.Context != reconcile.ContextInspect {
			return ManagedPathRelease{}, err
		}
		if err != nil || !release {
			hold := pathHold{destination: state.Destination(), excluded: mergeManagedPathConsumers(exclusions.recorded, exclusions.possible)}
			if err != nil {
				hold.detail = err.Error()
			}
			holds[subject] = hold
			for _, arrival := range moves {
				holds[arrival] = hold
			}
			continue
		}
		usesAtPath := exclusions.participation(nil, consumers, input.SelectedTargets)
		candidates = append(candidates, reconcile.NewPathRelease(state, usesAtPath))
	}

	retiring, outputs, err := qualifyPathReleases(input, candidates, holds)
	if err != nil {
		return ManagedPathRelease{}, err
	}
	subjects := make([]topology.SubjectID, len(retiring))
	for i, path := range retiring {
		subjects[i] = path.Subject()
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

func qualifyPathReleases(input ManagedPathReleaseInput, candidates []reconcile.PathRelease, holds map[topology.SubjectID]pathHold) ([]reconcile.PathRelease, *ownership.OwnOutputRelease, error) {
	if !slices.ContainsFunc(candidates, func(state reconcile.PathRelease) bool { return state.Scope() == target.ScopeGlobal }) {
		return candidates, nil, nil
	}

	observations, conflicts, err := ownershipObservations(input.Ownership)
	if err != nil {
		return nil, nil, err
	}

	var claims []ownership.Claim
	var retiring []reconcile.PathRelease
	for _, state := range candidates {
		if state.Scope() != target.ScopeGlobal {
			retiring = append(retiring, state)
			continue
		}
		address := managedPathAddressKey{scope: state.Scope(), destination: state.Destination()}
		if reason, detail := managedPathPlacementOwnershipBlock(address, state.Subject(), true, input.Owner, observations, conflicts); reason != "" {
			if input.Context != reconcile.ContextInspect {
				return nil, nil, fmt.Errorf("cannot release %q: %s: %s", state.Destination(), reason, detail)
			}
			holds[state.Subject()] = pathHold{reason: reason, detail: detail}
			continue
		}
		key := ownershipObservationKey{destination: state.Destination(), footprint: output.WholePathFootprint()}
		claim, _ := observations[key].Claim().Get()
		claims = append(claims, claim)
		retiring = append(retiring, state)
	}

	if len(claims) == 0 {
		return retiring, nil, nil
	}
	release, err := ownership.NewOwnOutputRelease(input.Owner, claims, nil)
	if err != nil {
		return nil, nil, err
	}
	return retiring, &release, nil
}
