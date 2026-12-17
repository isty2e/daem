package commandhook

import (
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

type occurrence struct {
	address   aggregate.ProjectionAddress
	canonical string
}

// DistinctHandlers reports whether each rendered handler is identifiable without a manifest name.
func DistinctHandlers(items []aggregate.SubjectContribution) bool {
	return len(occurrences(items)) == len(items)
}

// HandlerPredecessors pairs desired subjects with their prior occurrences.
// Reserve unchanged handlers first: a rename can reuse another handler's name.
func HandlerPredecessors(previous, desired []aggregate.SubjectContribution) map[topology.SubjectID]topology.SubjectID {
	old, next := occurrences(previous), occurrences(desired)
	matches := make(map[topology.SubjectID]topology.SubjectID)
	remaining := make(map[topology.SubjectID]occurrence)
	for key, prior := range old {
		if subjects := next[key]; len(prior) == 1 && len(subjects) == 1 {
			matches[subjects[0]] = prior[0]
			continue
		}
		for _, subject := range prior {
			remaining[subject] = key
		}
	}

	for key, subjects := range next {
		for _, subject := range subjects {
			if _, matched := matches[subject]; matched {
				continue
			}
			prior, free := remaining[subject]
			if !free || prior.address != key.address {
				continue
			}
			// A legacy duplicate can keep its own history, never a neighbor's.
			if prior == key || len(old[prior]) == 1 && len(subjects) == 1 {
				matches[subject] = subject
			}
		}
	}
	return matches
}

func occurrences(items []aggregate.SubjectContribution) map[occurrence][]topology.SubjectID {
	index := make(map[occurrence][]topology.SubjectID, len(items))
	for _, item := range items {
		c := item.Contribution()
		key := occurrence{c.Address(), c.CanonicalContribution()}
		index[key] = append(index[key], item.SubjectID())
	}
	return index
}
