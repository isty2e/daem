package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/topology"
)

func newManagedPathBlocked(input reconcile.ManagedPathDecisionInput, reason reconcile.ActionReason, detail string) reconcile.ManagedPathDecisionInput {
	return installation.Decide(input, reconcile.ManagedPathBlocked, reason, detail)
}

func canonicalManagedPathDecisions(values []reconcile.ManagedPathDecisionInput) ([]reconcile.ManagedPathDecision, error) {
	result := make([]reconcile.ManagedPathDecision, 0, len(values))
	for index, value := range values {
		decision, err := reconcile.NewManagedPathDecision(value)
		if err != nil {
			return nil, fmt.Errorf("managed path decision[%d]: %w", index, err)
		}
		result = append(result, decision)
	}
	return result, nil
}

func compareManagedPathDecisions(left reconcile.ManagedPathDecisionInput, right reconcile.ManagedPathDecisionInput) int {
	if subject := topology.CompareSubjectID(left.Subject, right.Subject); subject != 0 {
		return subject
	}
	if left.Destination.String() < right.Destination.String() {
		return -1
	}
	if left.Destination.String() > right.Destination.String() {
		return 1
	}
	if left.Kind < right.Kind {
		return -1
	}
	if left.Kind > right.Kind {
		return 1
	}
	return 0
}
