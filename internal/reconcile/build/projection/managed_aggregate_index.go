package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
)

func aggregateContributionFromLocked(
	contract lock.LockedSubjectContract,
) (aggregate.SubjectContribution, bool, error) {
	return contract.ManagedAggregateContribution()
}

func aggregateEvidenceIndex(values []observe.AggregateEvidence) (map[aggregate.DocumentCodecKey]observe.AggregateEvidence, error) {
	result := make(map[aggregate.DocumentCodecKey]observe.AggregateEvidence, len(values))
	for index, evidence := range values {
		address := evidence.DocumentCodecKey()
		if _, duplicate := result[address]; duplicate {
			return nil, fmt.Errorf("duplicate aggregate evidence[%d] for document", index)
		}
		result[address] = evidence
	}
	return result, nil
}

func aggregateObservationFailureIndex(
	values []observe.AggregateObservationFailure,
) (map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure, error) {
	result := make(map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure, len(values))
	for index, failure := range values {
		address := failure.DocumentCodecKey()
		if _, duplicate := result[address]; duplicate {
			return nil, fmt.Errorf("duplicate aggregate observation failure[%d] for document", index)
		}
		result[address] = failure
	}
	return result, nil
}

func aggregatePreconditionEvidenceIndex(
	values []observe.AggregatePreconditionEvidence,
) (map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence, error) {
	result := make(map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence)
	for index, evidence := range values {
		if err := evidence.Owner().Validate(); err != nil {
			return nil, fmt.Errorf("aggregate precondition evidence[%d]: %w", index, err)
		}
		result[evidence.Owner()] = append(result[evidence.Owner()], evidence)
	}
	return result, nil
}

func validateAggregateObservationCoverage[T any](
	documents map[aggregate.DocumentCodecKey]T,
	evidence map[aggregate.DocumentCodecKey]observe.AggregateEvidence,
	failures map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure,
	preconditions map[aggregate.DocumentCodecKey][]observe.AggregatePreconditionEvidence,
) error {
	for address := range evidence {
		if _, selected := documents[address]; !selected {
			return fmt.Errorf("aggregate evidence covers an unselected document")
		}
		if _, alsoFailed := failures[address]; alsoFailed {
			return fmt.Errorf("aggregate document has both evidence and failed observation")
		}
	}
	for address := range failures {
		if _, selected := documents[address]; !selected {
			return fmt.Errorf("aggregate failed observation covers an unselected document")
		}
	}
	for address := range preconditions {
		if _, selected := documents[address]; !selected {
			return fmt.Errorf("aggregate precondition evidence covers an unselected document")
		}
	}
	return nil
}
