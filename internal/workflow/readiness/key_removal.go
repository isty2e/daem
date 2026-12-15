package readiness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type keyMemberships map[entity.ID]lockobserve.KeyMembership

// The current and prospective plans borrow the same source and host
// observations. A fresh assessment starts with neither plan's answers.
type keyRemovalChecks struct {
	epoch    lockobserve.SourceEpoch
	host     *NativeAssessmentInput
	observed keyMemberships
}

type departingKey struct {
	subject   topology.SubjectID
	id        entity.ID
	document  aggregate.DocumentAddress
	key       output.KeyPath
	exactOnly bool
}

func (checks *keyRemovalChecks) constraints(ctx context.Context, input assessmentPlanInput, aggregates []reconcile.AggregateDecision) ([]projection.AggregateSubjectConstraint, error) {
	if checks == nil {
		return nil, nil
	}
	var pending []departingKey
	for _, decision := range aggregates {
		for _, p := range decision.Projections() {
			if p.Kind() != reconcile.AggregateRemove || !p.MutatesHost() {
				continue
			}
			for _, state := range p.PreviousStates() {
				id, key, native := topologyprojection.AgentConfigKeyIdentity(state.Subject())
				if native {
					pending = append(pending, departingKey{
						subject: state.Subject(), id: id, key: key,
						document: state.Contribution().Address().Document(),
					})
				}
			}
		}
	}
	if len(pending) == 0 {
		return nil, ctx.Err()
	}

	needed, err := checks.sources(ctx, input, pending)
	if err != nil {
		return nil, err
	}
	var missing []entity.ID
	for id := range needed {
		if _, known := checks.observed[id]; !known {
			missing = append(missing, id)
		}
	}
	if len(missing) != 0 {
		slices.SortFunc(missing, entity.Compare)
		observed, err := checks.epoch.ObserveKeyMembership(ctx, missing)
		if err != nil {
			return nil, err
		}
		maps.Copy(checks.observed, observed)
	}

	failures := make(map[topology.SubjectID]reconcile.ActionReason)
	for id, keys := range needed {
		for _, item := range keys {
			check := checks.observed[id].CheckAbsence
			if item.exactOnly {
				check = checks.observed[id].CheckExactAbsence
			}
			err := check(item.key)
			if errors.Is(err, lockobserve.ErrNativeSourceStale) {
				failures[item.subject] = reconcile.ReasonStaleLock
			} else if err != nil && failures[item.subject] == "" {
				failures[item.subject] = reconcile.ReasonMissingLiveObservation
			}
		}
	}
	var constraints []projection.AggregateSubjectConstraint
	for _, item := range pending {
		reason := failures[item.subject]
		if reason == "" {
			continue
		}
		detail := "cannot check the configuration source before removing this key"
		if reason == reconcile.ReasonStaleLock {
			detail = "configuration source no longer confirms removal of this key; run daem lock"
		}
		constraint, err := projection.NewAggregateSubjectConstraint(item.subject, reason, detail)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, constraint)
	}
	return constraints, ctx.Err()
}

// A renamed declaration can supply the same physical key. Inspect routes
// outside the selected targets for overlap without adding any effect.
func (checks *keyRemovalChecks) sources(ctx context.Context, input assessmentPlanInput, pending []departingKey) (map[entity.ID][]departingKey, error) {
	if checks.host == nil || checks.host.Documents == nil {
		return nil, fmt.Errorf("key removal requires its observed document namespace")
	}
	byDocument := make(map[aggregate.DocumentAddress][]departingKey)
	byID := make(map[entity.ID][]departingKey)
	for _, item := range pending {
		byDocument[item.document] = append(byDocument[item.document], item)
		if _, successor := input.locked.Locked.Subject(item.subject); !successor {
			byID[item.id] = append(byID[item.id], item)
		}
	}

	recipes := make(map[aggregate.DocumentAddress][]entity.ID)
	needed := make(map[entity.ID][]departingKey)
	var outside []aggregate.DocumentAddress
	for _, config := range input.environment.AgentConfigs() {
		if config.Ownership() != agentconfig.OwnershipKeys || input.environment.Unmanaged().ExcludesResource(config.ID(), config.Scope(), config.Target()) {
			continue
		}
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
			Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax(),
		})
		if err != nil {
			return nil, err
		}
		address, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
		if err != nil {
			return nil, err
		}
		if !input.selection.Includes(address.Target()) && len(recipes[address]) == 0 {
			outside = append(outside, address)
		}
		recipes[address] = append(recipes[address], config.ID())
		for _, item := range byID[config.ID()] {
			// Only the same atomic use can return at a different document.
			// A physical alias below still requires the full overlap check.
			if item.document.Target() == address.Target() && item.document.Scope() == address.Scope() && item.document != address &&
				!input.environment.Unmanaged().ExcludesKey(config.ID(), config.Scope(), config.Target(), item.key) {
				item.exactOnly = true
				needed[config.ID()] = append(needed[config.ID()], item)
			}
		}
	}

	other, err := journalnamespace.ObserveOrdinaryDocumentAliases(ctx, outside, physicalhostpath.NewResolver(input.paths).Resolve, checks.host.Budget)
	if err != nil {
		return nil, err
	}
	for _, namespace := range checks.host.Documents.Evidence().Namespaces() {
		addresses := namespace.Addresses()
		var keys []departingKey
		for _, address := range addresses {
			keys = append(keys, byDocument[address]...)
			delete(byDocument, address)
		}
		if len(keys) == 0 {
			continue
		}
		for address, route := range other {
			if namespace.Observation().MayOverlap(route) {
				addresses = append(addresses, address)
			}
		}
		for _, address := range addresses {
			for _, id := range recipes[address] {
				needed[id] = append(needed[id], keys...)
			}
		}
	}
	if len(byDocument) != 0 {
		return nil, fmt.Errorf("key removal has no observed document namespace")
	}
	return needed, ctx.Err()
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
