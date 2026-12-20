package setting

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// Batch correlates every decision with the exact subset for which a read
// is possible. An unexpected lock entry alone does not request host access.
type Batch struct {
	Groups      []Group
	Decision    aggregate.Selection
	Observation *aggregate.Selection
}

func batchFor(groups []Group) (Batch, error) {
	var all, observed []aggregate.ProjectionContract
	for _, group := range groups {
		all = append(all, group.Contract)
		if len(group.Desired) != 0 || len(group.Previous) != 0 {
			observed = append(observed, group.Contract)
		} else if len(group.Blocked) == 0 {
			return Batch{}, fmt.Errorf("aggregate projection has neither participants nor blockers")
		}
	}
	selection, err := aggregate.NewSelection(all)
	if err != nil {
		return Batch{}, err
	}
	batch := Batch{Groups: groups, Decision: selection}
	if len(observed) == len(all) {
		batch.Observation = &selection
	} else if len(observed) > 0 {
		subset, err := aggregate.NewSelection(observed)
		if err != nil {
			return Batch{}, err
		}
		batch.Observation = &subset
	}
	return batch, nil
}

func (d Documents) Addresses() []aggregate.DocumentCodecKey {
	return slices.SortedFunc(maps.Keys(d.Batches), aggregate.DocumentCodecKey.Compare)
}

func (d Documents) Reads() []aggregate.Selection {
	var requests []aggregate.Selection
	for _, key := range d.Addresses() {
		if request := d.Batches[key].Observation; request != nil {
			requests = append(requests, *request)
		}
	}
	return requests
}

func (d Documents) Selection() reconcile.SelectedProjections {
	return d.participants.SelectedProjections
}

// WithConstraints reassesses the same membership when a retained source
// disqualifies a removal. Additional failures cannot select another read.
func (d Documents) WithConstraints(extra []Constraint) (Documents, error) {
	input := d.participants
	input.Constraints = slices.Concat(input.Constraints, extra)
	return input.GroupDocuments()
}
