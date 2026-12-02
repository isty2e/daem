package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	mcpeffectivehost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func assessMCPReplacement(ctx context.Context, input Input, selection topologyprojection.MCPReplacementSelection) (Assessment, error) {
	if err := selection.Validate(); err != nil {
		return Assessment{}, err
	}
	if input.PersistenceEpoch == nil {
		return Assessment{}, fmt.Errorf("selected MCP assessment requires a persistence epoch")
	}
	before, carriers, err := input.PersistenceEpoch.facts()
	if err != nil {
		return Assessment{}, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return Assessment{}, err
	}
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, err
	}
	facts, err := selectedMCPFacts(input, selection)
	if err != nil {
		return Assessment{}, err
	}
	qualified, qualifiedClaims, err := qualifySelectedContributions(ctx, input, before, facts)
	if err != nil {
		return Assessment{}, err
	}
	for _, selected := range qualified {
		facts.states = append(facts.states, selected.Before)
	}
	native := []nativeAssessmentSources{{input: input.Native}}
	obs, err := observeAggregateDocuments(ctx, input.Resolver, facts.desired, facts.states, input.Selection, input.Codecs, budget, native...)
	if err != nil {
		return Assessment{}, err
	}
	owner := ownershipobserve.Result{Owner: input.Native.Owner, OwnerReference: input.Native.OwnerReference, Observations: qualifiedClaims}
	claims, home, err := qualifyOrdinaryCodexPlacement(ctx, input.Paths, before, owner.Observations, budget)
	if err != nil {
		return Assessment{}, err
	}
	read, err := assessmentConfigReader(native, obs.codexReads)
	if err != nil {
		return Assessment{}, err
	}
	var previous []aggregate.SubjectContribution
	for _, state := range facts.states {
		item, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return Assessment{}, err
		}
		previous = append(previous, item)
	}
	effective, err := mcpeffectivehost.Observe(mcpeffectivehost.Input{Context: ctx, Contracts: facts.expected, Previous: previous, Codecs: input.Codecs, WorkDir: input.Paths.ManifestRoot, ResolveDestination: input.Resolver, ReadFile: read})
	if err != nil {
		return Assessment{}, err
	}
	constraints, err := mcpPublicationConstraints(effective)
	if err != nil {
		return Assessment{}, err
	}
	providers, err := selectedMCPProviders(ctx, input, facts.expected, before, carriers, owner, targets)
	if err != nil {
		return Assessment{}, err
	}
	ds, err := reconcileprojection.BuildMCPReplacementDecisions(reconcileprojection.AggregateInput{
		Locked: input.Lockfile.Locked, Expected: facts.expected, Desired: facts.desired, States: before.ManagedAggregates(), Evidence: obs.evidence, ObservationFailures: obs.failures, PreconditionEvidence: obs.preconditions, Constraints: constraints, SelectedTargets: targets, Owner: owner.Owner, Ownership: claims, Codecs: input.Codecs,
	}, selection)
	if err != nil {
		return Assessment{}, err
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context, Aggregates: ds})
	if err != nil {
		return Assessment{}, err
	}
	for _, decision := range ds {
		for _, projection := range decision.Projections() {
			for _, subject := range projection.SubjectDecisions() {
				if subject.IsBlocked() {
					return Assessment{}, fmt.Errorf("selected MCP publication is not qualified: %s %s", subject.Reason(), subject.Detail())
				}
			}
		}
		if decision.IsBlocked() {
			return Assessment{}, fmt.Errorf("selected MCP publication is not qualified: %s", decision.Reason())
		}
	}
	for i := range qualified {
		if contract, ok := input.Lockfile.Locked.Subject(qualified[i].Before.Subject()); ok {
			if _, delegated := contract.DelegatePlan(); delegated {
				qualified[i].Companion = "delegated host action not included"
			}
		}
	}
	out := Assessment{SelectedContributions: qualified, CurrentState: before, StatePath: input.Paths.StatefilePath, GlobalCarrierClaims: carriers, Owner: owner.Owner, OwnerReference: owner.OwnerReference, Ownership: claims, OrdinaryCodexHome: home, SelectedTargets: targets, Reconciliation: result, AggregateEvidence: obs.evidence, AggregateFailures: obs.failures, AggregatePreconditions: obs.preconditions, MCPEffective: effective.Current, MCPProviders: providers}
	out.nativeRegistry = input.Native.Registry
	return out, nil
}

func selectedMCPFacts(input Input, selection topologyprojection.MCPReplacementSelection) (managedAggregatePlanningInputs, error) {
	if err := selection.Validate(); err != nil {
		return managedAggregatePlanningInputs{}, err
	}
	// Lower together to enforce cross-binding namespace and provider constraints;
	// only the selected server's documents and prerequisites may be observed.
	all, err := lockrefine.MCPSubjects(input.Environment.MCPServers(), input.Environment.Extensions(), input.MCPContributionEncoder)
	if err != nil {
		return managedAggregatePlanningInputs{}, err
	}
	facts := managedAggregatePlanningInputs{}
	for _, c := range all {
		if c.EntityID() != selection.Declaration() {
			continue
		}
		item, ok, err := c.ManagedAggregateContribution()
		if err != nil {
			return managedAggregatePlanningInputs{}, err
		}
		if !ok {
			return managedAggregatePlanningInputs{}, fmt.Errorf("selected MCP binding has no direct configuration contribution")
		}
		if !input.Selection.Includes(item.Contribution().Target()) {
			continue
		}
		if locked, ok := input.Lockfile.Locked.Subject(c.SubjectID()); !ok || !locked.Equal(c) {
			return managedAggregatePlanningInputs{}, fmt.Errorf("selected MCP binding does not match the lock")
		}
		facts.expected = append(facts.expected, c)
		facts.desired = append(facts.desired, item)
	}
	if len(facts.expected) == 0 {
		return managedAggregatePlanningInputs{}, fmt.Errorf("no selected MCP binding")
	}
	return facts, nil
}

// A provider can qualify its consumer, never append an install to the repair.
func selectedMCPProviders(ctx context.Context, input Input, contracts []lock.LockedSubjectContract, before durable.Snapshot, global durablecarrier.GlobalCarrierClaims, owner ownershipobserve.Result, targets reconcile.SelectedTargets) ([]MCPProviderPrerequisite, error) {
	providers, err := observeMCPProviders(ctx, input.Paths, input.Lockfile, contracts)
	if err != nil || len(providers) == 0 {
		return nil, err
	}
	var relations []lock.LockedSubjectContract
	for _, p := range providers {
		c, ok := input.Lockfile.Locked.Subject(p.Carrier().RelationSubject())
		if !ok {
			return nil, fmt.Errorf("selected MCP provider has no locked relation")
		}
		relations = append(relations, c)
	}
	subset := input.Lockfile
	subset.Locked, err = lock.NewLockedSection(relations, nil)
	if err != nil {
		return nil, err
	}
	intents, err := reconcilehostroute.NewCarrierIntents(subset, nil)
	if err != nil {
		return nil, err
	}
	budget, err := input.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return nil, err
	}
	seen, err := resolveCarrierObservations(ctx, relationhost.Input{Paths: input.Paths, Contracts: relations, Selection: input.Selection, PathBudget: budget}, input.RelationObservations)
	if err != nil {
		return nil, err
	}
	actions, err := reconcilehostroute.BuildRelationActions(reconcilehostroute.RelationInput{
		Intents: intents, SelectedTargets: targets, Observations: seen, CurrentOwner: owner.Owner, PendingInstalls: before.PendingCarrierInstalls(), PendingRemovals: before.PendingCarrierRemovals(), ManagedClaims: append(before.ManagedCarrierClaims(), global.Claims()...),
	})
	if err != nil {
		return nil, err
	}
	result, err := planMCPProviderPrerequisites(input.Lockfile, providers, actions)
	if err != nil {
		return nil, err
	}
	for _, p := range result {
		if p.State() != MCPProviderCurrent || p.relationAction.BlocksOrdinaryApply() {
			return nil, fmt.Errorf("selected MCP binding requires an independently current provider: %s %s", p.Reason(), p.Detail())
		}
	}
	return result, nil
}
