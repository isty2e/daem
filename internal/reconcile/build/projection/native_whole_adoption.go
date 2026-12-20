package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
)

// WholeFileExpectation translates the verified source and its actual file
// projection into the same file facts used for ordinary path decisions.
func WholeFileExpectation(source, file lock.LockedSubjectContract) (reconcile.ManagedPathDecisionInput, error) {
	expected, err := NewManagedPathExpectation(file)
	if err != nil {
		return reconcile.ManagedPathDecisionInput{}, err
	}
	facts := expected.decisionInput()
	if source.EntityID() != file.EntityID() {
		return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("whole adoption requires a matching file source")
	}
	if err := supplyFileFacts(&facts, source); err != nil {
		return reconcile.ManagedPathDecisionInput{}, err
	}
	return facts, nil
}
