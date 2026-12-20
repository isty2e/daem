package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
)

// AggregateProjectionSummary is one fresh equivalence summary for a locked
// managed-aggregate realization.
type AggregateProjectionSummary struct {
	subject topology.SubjectID
	target  target.Target
	scope   target.Scope
	current observerelation.ObservationSummary
}

// ObserveAggregateProjectionSummaries reads and compares the selected locked
// aggregate projections named by subjects. Family-specific status semantics do
// not participate in this post-attempt equivalence check.
func ObserveAggregateProjectionSummaries(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	selection targetselection.Selection,
	codecs aggregate.CodecCatalog,
	contributions []aggregate.SubjectContribution,
) ([]AggregateProjectionSummary, error) {
	observations, err := observeAggregateDocuments(
		ctx,
		resolver,
		contributions,
		selection,
		codecs,
		nil,
	)
	if err != nil {
		return nil, err
	}
	evidence := make(map[aggregate.DocumentCodecKey]observe.AggregateEvidence, len(observations.evidence))
	for _, item := range observations.evidence {
		evidence[item.DocumentCodecKey()] = item
	}
	failures := make(map[aggregate.DocumentCodecKey]struct{}, len(observations.failures))
	for _, item := range observations.failures {
		failures[item.DocumentCodecKey()] = struct{}{}
	}

	result := make([]AggregateProjectionSummary, 0, len(contributions))
	for _, contribution := range contributions {
		contract := contribution.Contribution().Contract()
		address := contract.DocumentCodecKey()
		summary := observerelation.ObservationUnknown
		if observed, ok := evidence[address]; ok {
			projection, covered := observed.Snapshot().State(contract)
			if !covered {
				return nil, fmt.Errorf(
					"aggregate projection %q is not covered by its document observation",
					contribution.SubjectID(),
				)
			}
			switch {
			case projection.Absent():
				summary = observerelation.ObservationMissing
			case projection.DeclaredProjection() == contribution.Contribution().CanonicalContribution():
				summary = observerelation.ObservationPresent
			}
		} else if _, failed := failures[address]; !failed {
			return nil, fmt.Errorf(
				"aggregate projection %q has no fresh document observation",
				contribution.SubjectID(),
			)
		}
		result = append(result, AggregateProjectionSummary{
			subject: contribution.SubjectID(),
			target:  contribution.Contribution().Target(),
			scope:   contribution.Contribution().Scope(),
			current: summary,
		})
	}
	return result, nil
}

func (summary AggregateProjectionSummary) Subject() topology.SubjectID {
	return summary.subject
}

func (summary AggregateProjectionSummary) Target() target.Target {
	return summary.target
}

func (summary AggregateProjectionSummary) Scope() target.Scope {
	return summary.scope
}

func (summary AggregateProjectionSummary) Current() observerelation.ObservationSummary {
	return summary.current
}
