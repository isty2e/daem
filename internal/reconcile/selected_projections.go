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
	adoption bool
	excluded map[topology.SubjectID]struct{}
}

func SelectForAdoption(subjects []topology.SubjectID) (SelectedProjections, error) {
	selected, err := NewSelectedProjections(subjects)
	if err != nil {
		return SelectedProjections{}, err
	}
	selected.adoption = true
	return selected, nil
}

func (selected SelectedProjections) Adopts(subject topology.SubjectID) bool {
	return selected.adoption && selected.Includes(subject)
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
	if selected.Excludes(subject) {
		return false
	}
	if !selected.Restricted() {
		return true
	}
	_, included := selected.subjects[subject]
	return included
}

// NewExcludedProjections keeps target-wide work except for the deferred subjects.
func NewExcludedProjections(subjects []topology.SubjectID) (SelectedProjections, error) {
	if len(subjects) == 0 {
		return SelectedProjections{}, nil
	}
	checked, err := NewSelectedProjections(subjects)
	if err != nil {
		return SelectedProjections{}, err
	}
	return SelectedProjections{excluded: checked.subjects}, nil
}

// Excludes reports an invocation-local deferral, not absence from desired state.
func (selected SelectedProjections) Excludes(subject topology.SubjectID) bool {
	_, excluded := selected.excluded[subject]
	return excluded
}

// LimitsEffects also covers selection by exclusion. Unlike a named request,
// exclusion leaves other classes of work in scope.
func (selected SelectedProjections) LimitsEffects() bool {
	return selected.Restricted() || len(selected.excluded) != 0
}
