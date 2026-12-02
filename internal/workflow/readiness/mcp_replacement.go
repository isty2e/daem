package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	mcpeffectivehost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcilehostroute "github.com/isty2e/daem/internal/reconcile/build/hostroute"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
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
	// Lower together to enforce cross-binding namespace and provider constraints;
	// only the selected server's documents and prerequisites may be observed.
	all, err := lockrefine.MCPSubjects(input.Environment.MCPServers(), input.Environment.Extensions(), input.MCPContributionEncoder)
	if err != nil {
		return Assessment{}, err
	}
	facts := managedAggregatePlanningInputs{}
	for _, c := range all {
		if c.EntityID() != selection.Declaration() {
			continue
		}
		item, ok, err := c.ManagedAggregateContribution()
		if err != nil {
			return Assessment{}, err
		}
		if !ok {
			return Assessment{}, fmt.Errorf("selected MCP binding has no direct configuration contribution")
		}
		if !targets.Contains(item.Contribution().Target()) {
			continue
		}
		if locked, ok := input.Lockfile.Locked.Subject(c.SubjectID()); !ok || !locked.Equal(c) {
			return Assessment{}, fmt.Errorf("selected MCP binding does not match the lock")
		}
		facts.expected = append(facts.expected, c)
		facts.desired = append(facts.desired, item)
	}
	if len(facts.expected) == 0 {
		return Assessment{}, fmt.Errorf("no selected MCP binding")
	}
	for _, s := range before.ManagedAggregates() {
		if name, ok := topologymcp.ServerID(s.Subject()); ok && name == selection.Declaration().Name() && targets.Contains(s.Contribution().Target()) {
			facts.states = append(facts.states, s)
		}
	}
	for _, item := range facts.desired {
		for _, p := range before.ManagedPaths() {
			if p.Scope() == item.Contribution().Scope() && p.Destination() == item.Contribution().AggregateRoot() {
				return Assessment{}, fmt.Errorf("selected MCP entry overlaps a whole-document owner")
			}
		}
	}

	var native []nativeAssessmentSources
	if input.Native != nil {
		if err := input.Native.validatePersistenceEpoch(ctx, input.PersistenceEpoch, before); err != nil {
			return Assessment{}, err
		}
		native = []nativeAssessmentSources{{input: input.Native}}
	}
	obs, err := observeAggregateDocuments(ctx, input.Resolver, facts.desired, facts.states, input.Selection, input.Codecs, budget, native...)
	if err != nil {
		return Assessment{}, err
	}
	var owner ownershipobserve.Result
	if input.Native != nil {
		owner, err = nativeOwnershipObservations(ctx, input.Paths, liveDestinationResolver(input.Resolver), managedPathPlanningInputs{}, facts, before, input.Selection, input.Native)
	} else {
		owner, err = buildOwnershipObservations(ctx, input.Paths, liveDestinationResolver(input.Resolver), nil, facts.ownershipProjections(), before, input.Selection)
	}
	if err != nil {
		return Assessment{}, err
	}
	claims, home, err := qualifyOrdinaryCodexPlacement(ctx, input.Paths, before, owner.Observations, budget)
	if err != nil {
		return Assessment{}, err
	}
	read, err := assessmentConfigReader(native, obs.codexReads)
	if err != nil {
		return Assessment{}, err
	}
	previous, err := managedMCPProjections(before, input.Selection)
	if err != nil {
		return Assessment{}, err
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
	out := Assessment{CurrentState: before, StatePath: input.Paths.StatefilePath, GlobalCarrierClaims: carriers, Owner: owner.Owner, OwnerReference: owner.OwnerReference, Ownership: claims, OrdinaryCodexHome: home, SelectedTargets: targets, Reconciliation: result, AggregateEvidence: obs.evidence, AggregateFailures: obs.failures, AggregatePreconditions: obs.preconditions, MCPEffective: effective.Current, MCPProviders: providers}
	if input.Native != nil {
		out.nativeRegistry = input.Native.Registry
	}
	return out, nil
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
