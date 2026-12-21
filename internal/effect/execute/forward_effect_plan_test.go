package execute

import (
	"context"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation"
)

func TestScheduledDemandMatchesSuccessfulExecution(t *testing.T) {
	fixture := newApplyEventFixture(t)
	actions := []applyEventAction{
		fixture.createAction("create", "CREATE.md", "created\n"),
		fixture.updateAction("update", "UPDATE.md", "old update\n", "new update\n"),
		fixture.deleteAction("delete", "DELETE.md", "delete me\n"),
		fixture.recordAction("record", "RECORD.md", "record me\n"),
	}
	input := fixture.input(actions)
	plan, err := PrepareApplyEffectPlan(input)
	if err != nil {
		t.Fatal(err)
	}
	demand, err := plan.ReservationDemand()
	if err != nil {
		t.Fatal(err)
	}
	maximum := demand.EnsureCalls() + demand.StateDirValidationCalls()
	validationCalls := 0
	_, err = ApplyWithEffectPlan(context.Background(), input, plan, ApplyOptions{
		ValidateBeforeEffects: func(context.Context, mutation.PhysicalAuthoritySet) error {
			validationCalls++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if validationCalls != maximum {
		t.Fatalf("forward validation calls = %d, maximum plan = %d", validationCalls, maximum)
	}
}
