package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

// ConfigurationMode normalizes the locked placement for both named selection
// and reconciliation, including a key declaration with no projections.
func ConfigurationMode(source lock.LockedSubjectContract) (setting.ModeRequest, error) {
	placement, ok := source.AgentConfigPlacement()
	if !ok {
		return setting.ModeRequest{}, fmt.Errorf("configuration source lacks a placement")
	}
	doc, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return setting.ModeRequest{}, err
	}
	file, err := aggregate.AgentConfigDocumentSubject(source.EntityID(), doc.Target(), doc.Scope())
	if err != nil {
		return setting.ModeRequest{}, err
	}
	return setting.ModeRequest{File: file, Document: doc, Grammar: placement.Grammar(), Whole: !placement.UsesKeyOwnership()}, nil
}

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
