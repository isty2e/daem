package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Select read requests by declaration, but keep complete expectations and
// recorded state for address collisions, unselected consumers and settlement.
func assessOwnedPathReplacement(ctx context.Context, input Input, selection topologyprojection.ReplacementSelection) (Assessment, error) {
	if err := selection.Validate(); err != nil {
		return Assessment{}, err
	}
	if input.SourceEpoch == nil || input.PersistenceEpoch == nil {
		return Assessment{}, fmt.Errorf("selected replacement requires source and persistence observations")
	}
	before, carriers, err := input.PersistenceEpoch.facts()
	if err != nil {
		return Assessment{}, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return Assessment{}, err
	}
	supplies, err := input.SourceEpoch.Observations(ctx)
	if err != nil {
		return Assessment{}, err
	}
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, err
	}
	all, err := buildManagedPathPlanningInputs(input.Lockfile, before.ManagedPaths(), input.Selection)
	if err != nil {
		return Assessment{}, err
	}

	_, membersOnly := selection.(topologyprojection.SkillReplacementSelection)
	recorded := make(map[topology.SubjectID]durable.ManagedPathState)
	if membersOnly {
		for _, state := range before.ManagedPaths() {
			recorded[state.Subject()] = state
		}
	}
	var requests []liveobserve.ManagedPathRequest
	var addresses []ownershipobserve.ManagedPathInput
	for i, req := range all.requests {
		id, ok := topologyprojection.EntityID(req.Subject)
		if ok && id == selection.Declaration() {
			if membersOnly {
				state, present := recorded[req.Subject]
				if !present || req.Destination != state.Destination() || !state.TreeMembers().Known() {
					return Assessment{}, fmt.Errorf("skill replacement requires recorded membership at %s", req.Destination)
				}
				req.Members, req.MembershipOnly = state.TreeMembers(), true
			}
			requests = append(requests, req)
			addresses = append(addresses, all.ownership[i])
		}
	}
	expectations, err := managedPathExpectations(input.Environment, input.Lockfile.Locked)
	if err != nil {
		return Assessment{}, err
	}
	live, err := liveobserve.ManagedPathEvidence(ctx, input.Resolver, requests)
	if err != nil {
		return Assessment{}, err
	}

	var owner ownershipobserve.Result
	if input.Native != nil {
		if err := input.Native.validatePersistenceEpoch(ctx, input.PersistenceEpoch, before); err != nil {
			return Assessment{}, err
		}
		owner, err = ownershipobserve.Build(ownershipobserve.Input{
			Paths: input.Paths, Resolver: ownershipobserve.DestinationResolver(input.Resolver),
			ManagedPaths: addresses, Selection: input.Selection, Registry: input.Native.Registry,
		})
		if err == nil && !owner.Owner.Equal(input.Native.Owner) {
			return Assessment{}, fmt.Errorf("state authority changed during selected replacement")
		}
	} else {
		owner, err = buildOwnershipObservations(ctx, input.Paths, liveDestinationResolver(input.Resolver), addresses, nil, durable.EmptySnapshot(), input.Selection)
	}
	if err != nil {
		return Assessment{}, err
	}

	claims, home, err := qualifyOrdinaryCodexPlacement(ctx, input.Paths, before, owner.Observations, budget)
	if err != nil {
		return Assessment{}, err
	}
	pathInput := reconcileprojection.ManagedPathInput{
		Locked: input.Lockfile.Locked, Expectations: expectations, SelectedTargets: targets,
		States: before.ManagedPaths(), SupplyObservations: supplies.ExactSupplies(),
		Evidence: live, Ownership: claims, Owner: owner.Owner,
	}
	var rows []reconcile.ManagedPathDecision
	var skills []reconcileprojection.SkillRepairPlacement
	switch pick := selection.(type) {
	case topologyprojection.FileReplacementSelection:
		rows, err = reconcileprojection.BuildSelectedFileReplacementDecisions(pathInput, pick)
	case topologyprojection.SkillReplacementSelection:
		skills, err = reconcileprojection.SelectSkillRepairPlacements(pathInput, pick)
	default:
		return Assessment{}, fmt.Errorf("not a managed path selection")
	}
	if err != nil {
		return Assessment{}, err
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context, ManagedPaths: rows})
	if err != nil {
		return Assessment{}, err
	}
	out := Assessment{
		StatePath: input.Paths.StatefilePath, CurrentState: before, GlobalCarrierClaims: carriers, SkillRepairs: skills,
		SelectedTargets: targets, Reconciliation: result, ManagedPathEvidence: live,
		Owner: owner.Owner, OwnerReference: owner.OwnerReference, Ownership: claims, OrdinaryCodexHome: home,
	}
	if input.Native != nil {
		out.nativeRegistry = input.Native.Registry
	}
	return out, nil
}
