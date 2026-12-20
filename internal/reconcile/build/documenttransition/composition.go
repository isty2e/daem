package documenttransition

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

// Composition pairs the admitted plan with the bytes retained by the adapter.
// A diagnostic render contributes only to Projections.
type Composition struct {
	Projections []setting.Projection
	Plan        aggregate.Plan
	Rendered    aggregate.RenderedDocument
}

// Compose uses one image throughout, including alternate readings and
// diagnostic retries. The settings assessment selects and accepts each edit.
func Compose(batch setting.Batch, evidence observe.AggregateEvidence, codecs aggregate.CodecCatalog, manage, replace bool) (Composition, error) {
	id := batch.Decision.CodecContractID()
	codec, ok := codecs.Lookup(id)
	if !ok {
		return Composition{}, fmt.Errorf("aggregate codec %q is not admitted", id)
	}
	image, before := evidence.Document(), evidence.Snapshot()
	edits := batch.Edits(before, replace)
	projections := make([]setting.Projection, 0, len(batch.Groups))
	intents := make([]aggregate.ProjectionIntent, 0, len(batch.Groups))
	for _, group := range batch.Groups {
		p, intent, err := edits.Propose(group)
		if err != nil {
			return Composition{}, err
		}
		if p.Kind != reconcile.AggregateBlocked && len(p.Previous) != 0 {
			p, intent, err = qualify(codec, codecs, image, group, p, intent, replace)
			if err != nil {
				return Composition{}, err
			}
		}
		projections = append(projections, p)
		if p.Kind != reconcile.AggregateBlocked {
			intents = append(intents, intent)
		}
	}
	candidate, err := setting.NewCandidate(before, projections, intents, manage, replace)
	if err != nil {
		return Composition{}, err
	}
	if candidate.Request() == nil {
		return Composition{Projections: candidate.Projections()}, nil
	}
	rendered, failure := candidate.Request().Render(codec, image)
	if failure != nil && failure.Reason() == aggregate.CodecFailureNameCollision {
		conflicts := make(map[output.KeyPath]bool)
		for _, p := range projections {
			key := p.Contract.Address().KeyPath()
			if failure.ConflictsAt(key) {
				conflicts[key] = true
			}
		}
		candidate, err = candidate.WithoutCollisions(conflicts)
		if err != nil {
			return Composition{}, err
		}
		if candidate.Request() == nil {
			return Composition{Projections: candidate.Projections()}, nil
		}
		rendered, failure = candidate.Request().Render(codec, image)
	}
	if failure != nil {
		return Composition{Projections: candidate.Failed(failure.Error())}, nil
	}

	composed, err := candidate.Bind(rendered.Result())
	if err != nil {
		return Composition{}, err
	}
	occupancy := make(map[aggregate.ProjectionAddress]aggregate.ContributionOccupancySet)
	for _, request := range composed.Occupancy() {
		state, err := codec.ClassifyContributionOccupancy(request.Before, request.Entering)
		if err != nil {
			return Composition{}, fmt.Errorf("observe aggregate subject occupancy: %w", err)
		}
		occupancy[request.Before.Contract().Address()] = state
	}
	projections, complete := composed.Assess(occupancy)
	if !complete {
		return Composition{Projections: projections}, nil
	}
	return Composition{Projections: projections, Plan: candidate.Request().Plan(), Rendered: rendered}, nil
}

func qualify(codec aggregate.Codec, codecs aggregate.CodecCatalog, image aggregate.Document, group setting.Group, p setting.Projection, intent aggregate.ProjectionIntent, replace bool) (setting.Projection, aggregate.ProjectionIntent, error) {
	if other, upgrade := p.AlternateView(); upgrade {
		reader, ok := codecs.Lookup(other.CodecContractID())
		if !ok {
			return p, intent, fmt.Errorf("Pi MCP codec %q is not admitted", other.CodecContractID())
		}
		selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{other})
		if err != nil {
			return p, intent, err
		}
		view, failure := reader.Read(image, selection)
		if failure != nil {
			return p.RetainEquivalent(aggregate.ProjectionState{}, failure.Error())
		}
		state, ok := view.State(other)
		if !ok {
			return p, intent, fmt.Errorf("alternate reader omitted the retained entry")
		}
		return p.RetainEquivalent(state, "")
	}
	previous, err := setting.PreviousContributions(p.Previous)
	if err != nil {
		return p, intent, err
	}
	p.ManagedBaseline, err = codec.CanonicalProjection(*previous)
	if err != nil {
		return p, intent, err
	}
	p.HasManagedBaseline = true
	if _, hook := aggregate.HookPlacementForCodec(group.Contract.CodecContractID()); !hook || len(p.AbsentSubjects) != 0 {
		return p, intent, nil
	}
	if !replace && p.Before.Present() && p.Before.DeclaredProjection() != p.ManagedBaseline {
		observed, err := codec.ClassifyContributionOccupancy(p.Before, *previous)
		if err != nil {
			return p, intent, err
		}
		remaining, absent, err := group.HandlerRemainder(*previous, observed)
		if err != nil {
			return p, intent, err
		}
		if remaining != nil {
			explained, err := codec.CanonicalProjection(*remaining)
			if err != nil {
				return p, intent, err
			}
			if p.Before.DeclaredProjection() == explained {
				p.AbsentSubjects = absent
				return p, intent, nil
			}
		}
	}
	merger, ok := codec.(interface {
		MergeHandlers(aggregate.ProjectionIntent, aggregate.ContributionSet) (aggregate.ProjectionIntent, *aggregate.ContributionSet, error)
	})
	if !ok {
		return p, intent, fmt.Errorf("hook codec cannot reconcile handlers")
	}
	merged, unowned, err := merger.MergeHandlers(intent, *previous)
	if err != nil {
		return setting.Block(p, reconcile.ReasonDriftedOutput, "managed hook cannot be independently identified"), aggregate.ProjectionIntent{}, nil
	}
	p.Unowned, p.HandlersQualified = unowned, true
	if merged.MergedHooks() != "" {
		intent, err = intent.WithMergedHooks(merged.MergedHooks())
	}
	return p, intent, err
}
