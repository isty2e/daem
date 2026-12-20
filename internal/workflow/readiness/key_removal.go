package readiness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired/entity"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type keyMemberships map[entity.ID]lockobserve.KeyMembership

type keyRemovalChecks struct {
	epoch    lockobserve.SourceEpoch
	host     *NativeAssessmentInput
	outside  []aggregate.DocumentAddress
	sources  setting.KeySources
	observed keyMemberships
}

// Reuse the placements already resolved for mode selection, including recipes
// without locked keys. Only the read adapter keeps a source epoch.
func bindKeyRemovals(input Input, epoch lockobserve.SourceEpoch, requests []setting.ModeRequest, records []durable.ManagedAggregateState) (*keyRemovalChecks, error) {
	c := &keyRemovalChecks{epoch: epoch, host: input.Native}
	c.sources = setting.KeySources{
		Recipes:  make(map[aggregate.DocumentAddress][]topology.SubjectID),
		Locked:   make(map[topology.SubjectID]bool),
		Excluded: make(map[topology.SubjectID]bool),
	}
	for _, request := range requests {
		if request.Whole {
			continue
		}
		if !aggregate.IsAgentConfigDocumentSubject(request.File) {
			return nil, fmt.Errorf("configuration recipe lacks a declaration")
		}
		address := request.Document
		if !input.Selection.Includes(address.Target()) && len(c.sources.Recipes[address]) == 0 {
			c.outside = append(c.outside, address)
		}
		c.sources.Recipes[address] = append(c.sources.Recipes[address], request.File)
	}
	exclusions := input.Environment.Unmanaged()
	for _, row := range records {
		id, key, native := topologyprojection.AgentConfigKeyIdentity(row.Subject())
		if !native {
			continue
		}
		doc := row.Contribution().Address().Document()
		_, c.sources.Locked[row.Subject()] = input.Lockfile.Locked.Subject(row.Subject())
		c.sources.Excluded[row.Subject()] = exclusions.ExcludesKey(id, doc.Scope(), doc.Target(), key)
	}
	return c, nil
}

func (checks *keyRemovalChecks) constraints(ctx context.Context, paths daempaths.Paths, aggregates []reconcile.AggregateDecision) ([]setting.Constraint, error) {
	if checks == nil {
		return nil, nil
	}
	pending := setting.KeyDeletions(aggregates)
	if len(pending) == 0 {
		return nil, ctx.Err()
	}
	if checks.host == nil || checks.host.Documents == nil {
		return nil, fmt.Errorf("key removal requires its observed document namespace")
	}
	other, err := journalnamespace.ObserveOrdinaryDocumentAliases(ctx, checks.outside, physicalhostpath.NewResolver(paths).Resolve, checks.host.Budget)
	if err != nil {
		return nil, err
	}
	affected := make(map[aggregate.DocumentAddress]bool)
	for _, item := range pending {
		affected[item.Document] = true
	}
	var groups []setting.KeyLocationGroup
	for _, namespace := range checks.host.Documents.Evidence().Locations() {
		group := setting.KeyLocationGroup{Observed: namespace.Addresses()}
		if !slices.ContainsFunc(group.Observed, func(address aggregate.DocumentAddress) bool { return affected[address] }) {
			continue
		}
		for address, route := range other {
			if namespace.Observation().MayOverlap(route) {
				group.Aliases = append(group.Aliases, address)
			}
		}
		groups = append(groups, group)
	}
	needed, err := checks.sources.Probes(pending, groups)
	if err != nil {
		return nil, err
	}
	if len(needed) == 0 {
		return nil, ctx.Err()
	}
	bySource := make(map[entity.ID][]setting.KeyProbe)
	for file, probes := range needed {
		id, _ := topologyprojection.EntityID(file)
		bySource[id] = append(bySource[id], probes...)
	}
	ids := slices.SortedFunc(maps.Keys(bySource), entity.Compare)
	checks.observed, err = checks.epoch.ObserveKeyMembership(ctx, ids)
	if err != nil {
		return nil, err
	}

	failures := make(control.ReturnChecks)
	for id, probes := range bySource {
		membership := checks.observed[id]
		for _, probe := range probes {
			var err error
			if probe.ExactOnly {
				err = membership.CheckExactAbsence(probe.Key)
			} else {
				err = membership.CheckAbsence(probe.Key)
			}
			switch {
			case errors.Is(err, lockobserve.ErrNativeSourceStale):
				failures.Observe(probe.Subject, control.Stale)
			case err != nil:
				failures.Observe(probe.Subject, control.Unavailable)
			default:
				failures.Observe(probe.Subject, control.Absent)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return pending.Constraints(failures)
}

// RecheckKeyRemovals validates retained inputs at the same boundary as
// active keys. Replanning, not a cache-view check, re-reads working objects.
func (assessment Assessment) RecheckKeyRemovals(ctx context.Context) error {
	for _, membership := range assessment.removalSources {
		if err := membership.Verify(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}
