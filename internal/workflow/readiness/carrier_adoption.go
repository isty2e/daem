package readiness

import (
	"context"
	"fmt"
	"slices"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/extension"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
	"github.com/isty2e/daem/internal/topology"
)

// AssessCarrierAdoption observes only the named installations. Peer claims
// constrain adoption but are never candidates for removal or reconciliation.
func AssessCarrierAdoption(ctx context.Context, input Input, request desired.ManagementSelection) (Assessment, error) {
	if input.PersistenceEpoch == nil || !input.ManageUnmanagedMatches || len(request.Resources) == 0 {
		return Assessment{}, fmt.Errorf("carrier adoption requires a selection and current management facts")
	}
	recipes := make(map[entity.ID]extension.Extension)
	for _, recipe := range input.Environment.ManagedExtensions() {
		if _, ok := slices.BinarySearchFunc(request.Resources, recipe.ID(), entity.Compare); !ok || !input.Selection.Includes(recipe.Target()) || request.Scope != "" && request.Scope != recipe.Scope() {
			continue
		}
		if _, ok := recipes[recipe.ID()]; ok {
			return Assessment{}, fmt.Errorf("multiple placements for %q; narrow with --target or --scope", recipe.ID())
		}
		recipes[recipe.ID()] = recipe
	}
	var chosen []extension.Extension
	for _, id := range request.Resources {
		recipe, ok := recipes[id]
		if !ok {
			return Assessment{}, fmt.Errorf("adoption requires an active recipe for %q", id)
		}
		chosen = append(chosen, recipe)
	}
	contracts, err := lockrefine.Extensions(chosen)
	if err != nil {
		return Assessment{}, err
	}
	declared, err := reconcilehostroute.BindCarrierDeclarations(input.Lockfile, contracts)
	if err != nil {
		return Assessment{}, err
	}
	intents, err := declared.Adoption()
	if err != nil {
		return Assessment{}, err
	}

	state, global, err := input.PersistenceEpoch.facts()
	if err != nil {
		return Assessment{}, err
	}
	selected := make(map[topology.SubjectID]bool)
	for _, contract := range contracts {
		selected[contract.SubjectID()] = true
	}
	for _, pending := range state.PendingCarrierInstalls() {
		if selected[pending.Identity().RelationSubject()] {
			return Assessment{}, fmt.Errorf("cannot adopt a pending installation; use ordinary apply")
		}
	}
	for _, pending := range state.PendingCarrierRemovals() {
		if selected[pending.Identity().RelationSubject()] {
			return Assessment{}, fmt.Errorf("cannot adopt a pending removal; use ordinary apply")
		}
	}
	registry, err := loadOutputRegistry(ctx, input.Paths)
	if err != nil {
		return Assessment{}, err
	}
	own, err := ownershipobserve.Build(ownershipobserve.Input{
		Paths: input.Paths, Resolver: ownershipobserve.DestinationResolver(input.Resolver), Selection: input.Selection, Registry: registry,
	})
	if err != nil {
		return Assessment{}, err
	}
	if !own.Owner.ExactEqual(input.PersistenceEpoch.owner) {
		return Assessment{}, fmt.Errorf("management owner changed since State was read")
	}
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return Assessment{}, err
	}
	observations, err := resolveCarrierObservations(ctx, relationhost.Input{
		Paths: input.Paths, Contracts: intents.ObservableContracts(), Selection: input.Selection, PathBudget: budget,
	}, input.RelationObservations)
	if err != nil {
		return Assessment{}, err
	}
	facts, err := buildCarrierEntryFacts(assessmentPlanInput{
		carrierIntents: intents, selectedTargets: targets, owner: own.Owner, currentState: state, manageUnmanagedMatches: true,
	}, append(state.ManagedCarrierClaims(), global.Claims()...), state.PendingCarrierRemovals(), observations)
	if err != nil {
		return Assessment{}, err
	}

	for _, relation := range facts.relations {
		if relation.InvokesHostRoute() || relation.Kind() != reconcile.ActionNoOp && relation.Reason() != reconcile.ReasonPresentUnclaimed {
			return Assessment{}, fmt.Errorf("extension %q is not a passive match (%s: %s); use ordinary apply", relation.Subject(), relation.Kind(), relation.Reason())
		}
	}
	for _, action := range facts.adoptions {
		if !selected[action.Subject()] || (!action.StateOnly() && action.Result() != carrieradoption.ResultAlreadyClaimedCurrent) {
			return Assessment{}, fmt.Errorf("extension %q is not eligible for adoption: %s", action.Subject(), action.Result())
		}
		delete(selected, action.Subject())
	}
	if len(selected) != 0 {
		return Assessment{}, fmt.Errorf("cannot qualify every selected extension for adoption")
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context, Relations: facts.relations, CarrierAdoptions: facts.adoptions})
	if err != nil {
		return Assessment{}, err
	}
	if result.HasErrors() {
		return Assessment{}, fmt.Errorf("cannot adopt the selected extension relations")
	}
	assessment := Assessment{StatePath: input.Paths.StatefilePath, CurrentState: state, GlobalCarrierClaims: global, Owner: own.Owner, OwnerReference: own.OwnerReference, SelectedTargets: targets, RelationObservations: observations, Reconciliation: result}
	if err := assessment.bindNativeDocuments(ctx, input.Native, nil); err != nil {
		return Assessment{}, err
	}
	return assessment, nil
}
