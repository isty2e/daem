package apply

import (
	"context"
	"fmt"

	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/effect/execute/delegate"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	lock "github.com/isty2e/daem/internal/realization/lock"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type delegateAttemptKey struct {
	subject topology.SubjectID
	target  string
	scope   string
}

type postAttemptSummary struct {
	observation   observerelation.ObservationSummary
	postcondition observerelation.PostconditionSummary
}

// Snapshot exactly the attempted contributions. A missing read leaves the
// corresponding result unknown, even if the host command succeeded.
func postAttemptInputs(
	locked lock.File,
	selection targetselection.Selection,
	attempts []delegate.AttemptRecord,
) (map[delegateAttemptKey]postAttemptSummary, []aggregate.SubjectContribution) {
	summaries := make(map[delegateAttemptKey]postAttemptSummary, len(attempts))
	var projections []aggregate.SubjectContribution
	for _, attempt := range attempts {
		key := delegateAttemptKeyForAttempt(attempt)
		if _, seen := summaries[key]; seen {
			continue
		}
		summary := postAttemptSummary{observation: observerelation.ObservationNotObserved, postcondition: observerelation.PostconditionNotObserved}
		if contract, present := locked.Locked.Subject(key.subject); present {
			item, managed, err := contract.ManagedAggregateContribution()
			if err != nil || managed {
				summary.observation = observerelation.ObservationUnknown
			}
			if err == nil && managed {
				contribution := item.Contribution()
				if selection.Includes(contribution.Target()) && string(contribution.Target()) == key.target && string(contribution.Scope()) == key.scope {
					projections = append(projections, item)
				}
			}
		}
		summaries[key] = summary
	}
	return summaries, projections
}

func delegateAttemptResults(
	attempts []delegate.AttemptRecord,
	summaries map[delegateAttemptKey]postAttemptSummary,
) ([]DelegateAttemptResult, error) {
	results := make([]DelegateAttemptResult, 0, len(attempts))
	for _, attempt := range attempts {
		summary, ok := summaries[delegateAttemptKeyForAttempt(attempt)]
		if !ok {
			return nil, fmt.Errorf("missing summary for delegate attempt %q", attempt.Subject())
		}
		result, err := newDelegateAttemptResult(attempt, summary.observation, summary.postcondition)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func observeAttemptedProjections(
	ctx context.Context,
	paths daempaths.Paths,
	selection targetselection.Selection,
	projections []aggregate.SubjectContribution,
	summaries map[delegateAttemptKey]postAttemptSummary,
) {
	if len(projections) == 0 {
		return
	}
	observations, err := readiness.ObserveAggregateProjectionSummaries(
		ctx,
		liveobserve.DestinationResolver(destinationResolver(paths).ForBudget(nil).Resolve),
		selection,
		aggregatecodec.Catalog(),
		projections,
	)
	if err != nil {
		return
	}
	for _, observation := range observations {
		key := delegateAttemptKey{
			subject: observation.Subject(),
			target:  string(observation.Target()),
			scope:   string(observation.Scope()),
		}
		summary, ok := summaries[key]
		if !ok {
			continue
		}
		summary.observation = observation.Current()
		summaries[key] = summary
	}
}

func delegateAttemptKeyForAttempt(attempt delegate.AttemptRecord) delegateAttemptKey {
	subject := attempt.Subject()
	return delegateAttemptKey{
		subject: subject,
		target:  attempt.Target(),
		scope:   attempt.Scope(),
	}
}
