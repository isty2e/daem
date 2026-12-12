package durable

import (
	"fmt"

	"github.com/isty2e/daem/internal/topology"
)

// WithoutManagedProjections drops exactly the selected projection baselines.
// The caller must already have qualified complete placements and any registry
// changes. This operation grants no host access or claim mutation authority.
func (snapshot Snapshot) WithoutManagedProjections(subjects []topology.SubjectID) (Snapshot, error) {
	if len(subjects) == 0 {
		return snapshot, nil
	}

	selected := make(map[topology.SubjectID]struct{}, len(subjects))
	for _, subject := range subjects {
		if _, duplicate := selected[subject]; duplicate {
			return Snapshot{}, fmt.Errorf("managed projection retirement selects subject %q more than once", subject)
		}
		selected[subject] = struct{}{}
	}

	paths := make([]ManagedPathState, 0, len(snapshot.managedPaths))
	aggregates := make([]ManagedAggregateState, 0, len(snapshot.managedAggregates))
	matched := 0
	for _, state := range snapshot.managedPaths {
		if _, remove := selected[state.Subject()]; remove {
			matched++
		} else {
			paths = append(paths, state)
		}
	}
	for _, state := range snapshot.managedAggregates {
		if _, remove := selected[state.Subject()]; remove {
			matched++
		} else {
			aggregates = append(aggregates, state)
		}
	}
	if matched != len(selected) {
		return Snapshot{}, fmt.Errorf("managed projection retirement includes an absent subject")
	}

	return snapshot.WithManagedProjections(paths, aggregates)
}
