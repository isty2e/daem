package reconcile

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/topology"
)

// SelectedProjections identifies the exact projections an apply request may
// change. The zero value leaves projection selection to the target scope.
type SelectedProjections struct {
	subjects map[topology.SubjectID]struct{}
}

func NewSelectedProjections(subjects []topology.SubjectID) (SelectedProjections, error) {
	selected := SelectedProjections{subjects: make(map[topology.SubjectID]struct{}, len(subjects))}
	for _, subject := range subjects {
		if subject.Kind() != topology.SubjectProjection || subject.Validate() != nil {
			return SelectedProjections{}, fmt.Errorf("apply selection requires a projection subject")
		}
		if _, exists := selected.subjects[subject]; exists {
			return SelectedProjections{}, fmt.Errorf("apply selection repeats a projection")
		}
		selected.subjects[subject] = struct{}{}
	}
	return selected, nil
}

// Restricted distinguishes an explicit empty selection from an unrestricted request.
func (selected SelectedProjections) Restricted() bool { return selected.subjects != nil }

// Subjects returns the selected identities in canonical order.
func (selected SelectedProjections) Subjects() []topology.SubjectID {
	return slices.SortedFunc(maps.Keys(selected.subjects), topology.CompareSubjectID)
}

// Includes determines whether a projection may enter effect planning. It does
// not exclude that projection from observation or ownership checks.
func (selected SelectedProjections) Includes(subject topology.SubjectID) bool {
	if !selected.Restricted() {
		return true
	}
	_, included := selected.subjects[subject]
	return included
}
