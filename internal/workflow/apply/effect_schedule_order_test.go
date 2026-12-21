package apply

import (
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/target"
)

func TestApplyScheduleRejectsMissingOrDuplicateFactReferences(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		input applyScheduleInput
		want  string
	}{
		{
			name: "missing",
			input: applyScheduleInput{finalRoutes: []applyRouteScheduleFact{{
				work: operationplan.RouteWork{InvokesHost: true},
			}}},
			want: "is not canonical",
		},
		{
			name: "duplicate",
			input: applyScheduleInput{
				finalRoutes: []applyRouteScheduleFact{{
					ref:  "shared-route",
					work: operationplan.RouteWork{InvokesHost: true},
				}, {
					ref:  "shared-route",
					work: operationplan.RouteWork{InvokesHost: true},
				}},
			},
			want: "is shared",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := compileApplySchedule(test.input)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("compileApplySchedule error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestCarrierRemovalRejectsDriftBeforeEffects(t *testing.T) {
	fixture := newWorkflowFixture(t, target.ScopeProject)
	input := fixture.input(t)
	current := scheduledCarrierRemovalTestPlan(t, input.Actions)
	other := newWorkflowFixture(t, target.ScopeProject)
	prepared := scheduledCarrierRemovalTestPlan(t, other.input(t).Actions)
	if !prepared.carrierRemovalStructure.Equal(current.carrierRemovalStructure) {
		t.Fatal("expected the same schedule for different carrier identities")
	}
	if _, err := runScheduledCarrierRemovals(t.Context(), input, prepared, current); err == nil ||
		fixture.executorCalls != 0 || input.StatefileAuthority.isBound() {
		t.Fatalf("carrier drift reached execution or escaped rejection: %v", err)
	}
}

func TestContinuationBindsOnlyTheWorkItRuns(t *testing.T) {
	t.Parallel()
	base := mustCompileSyntheticApplySchedule(t, applyScheduleInput{}).continuation
	other := mustCompileSyntheticApplySchedule(t, applyScheduleInput{hasGlobalAdoption: true}).continuation
	if base.equal(other) {
		t.Fatal("whole continuation ignored global adoption")
	}
	if _, err := bindCarrierRemovalPlans(nil, applyContinuationPlan{}, base); err == nil {
		t.Fatal("missing prepared removal plan accepted")
	}
	if _, err := bindCarrierRemovalPlans(nil, base, applyContinuationPlan{}); err == nil {
		t.Fatal("missing current removal plan accepted")
	}
	if _, err := runScheduledCarrierRemovals(t.Context(), carrierRemovalInput{}, base, other); err != nil {
		t.Fatalf("unrelated adoption changed empty carrier removal: %v", err)
	}
}

func TestScheduledContinuationRefusesWrongStepBeforeCleanup(t *testing.T) {
	t.Parallel()

	var builder operationplan.EffectStructureBuilder
	structure, err := builder.Compile(builder.Step("other-cleanup", operationplan.EffectStepCleanup))
	if err != nil {
		t.Fatal(err)
	}
	execution := &applyContinuationExecution{cursor: structure.Begin()}
	err = scheduledContinuationCall(execution, "expected-cleanup", operationplan.EffectStepCleanup, func() error {
		t.Fatal("cleanup ran for the wrong cursor step")
		return nil
	})
	if err == nil {
		t.Fatal("scheduled cleanup accepted the wrong cursor step")
	}
}

func TestApplyScheduleReservesPrefixSeparatelyFromRemainingWork(t *testing.T) {
	t.Parallel()
	var builder operationplan.EffectStructureBuilder
	input := applyScheduleInput{
		coreChanged:       true,
		core:              builder.Step("core/forward", operationplan.EffectStepForwardEffect),
		hasGlobalAdoption: true,
	}
	withoutPrefix := mustCompileSyntheticApplySchedule(t, input)
	input.positivePrefix = &input.core
	schedule := mustCompileSyntheticApplySchedule(t, input)
	if !schedule.final.Equal(withoutPrefix.final) || !schedule.continuation.equal(withoutPrefix.continuation) {
		t.Fatal("prefix changed the separately bound remaining continuation")
	}
	demand, err := schedule.full.ReservationDemand()
	if err != nil || demand.EnsureCalls() != 2 || demand.BarrierValidationCalls() != 1 ||
		demand.StateDirValidationCalls() != 2 || demand.DescendantBindings() != 0 {
		t.Fatalf("prefix, replan barrier and remaining work: %#v, %v", demand, err)
	}
}

func TestApplyScheduleReservesPossibleOrderMutationWithoutAuthorizingDefiniteMutation(t *testing.T) {
	t.Parallel()
	input := applyScheduleInput{orderClasses: []applyOrderScheduleFact{{ref: "relation-order"}}}
	fixed := mustCompileSyntheticApplySchedule(t, input)
	if demand, err := fixed.full.ReservationDemand(); err != nil || !demand.Empty() {
		t.Fatalf("unchanged order reserved work: %#v, %v", demand, err)
	}
	input.mayReclassifyOrder = true
	possible := mustCompileSyntheticApplySchedule(t, input)
	input.mayReclassifyOrder = false
	input.orderClasses[0].requiresMutation = true
	definite := mustCompileSyntheticApplySchedule(t, input)
	reserved, err := possible.full.ReservationDemand()
	if err != nil || reserved.EnsureCalls() != 1 {
		t.Fatalf("possible order mutation: %#v, %v", reserved, err)
	}
	if demand, err := definite.full.ReservationDemand(); err != nil || demand != reserved {
		t.Fatalf("definite mutation: %#v, %v; want %#v", demand, err, reserved)
	}
	if possible.continuation.equal(definite.continuation) {
		t.Fatal("equal capacity hid a change in order reclassification")
	}
}

func TestApplyScheduleSharesOneBindingAcrossProjectAndGlobalHostRoutes(t *testing.T) {
	t.Parallel()
	schedule := mustCompileSyntheticApplySchedule(t, applyScheduleInput{finalRoutes: []applyRouteScheduleFact{
		{ref: "project", work: operationplan.RouteWork{InvokesHost: true}},
		{ref: "global", work: operationplan.RouteWork{InvokesHost: true, Global: true}},
	}})
	full, err := schedule.full.ReservationDemand()
	if err != nil || full.DescendantBindings() != 1 || full.DescendantValidations() != 17 ||
		full.DescendantFileCommits() != 8 {
		t.Fatalf("project and global host settlement: %#v, %v", full, err)
	}
	if final, err := schedule.final.ReservationDemand(); err != nil || final != full {
		t.Fatalf("remaining work without a prefix: %#v, %v; want %#v", final, err, full)
	}
}

func mustCompileSyntheticApplySchedule(
	t *testing.T,
	input applyScheduleInput,
) applyForwardEffectSchedule {
	t.Helper()
	schedule, err := compileApplySchedule(input)
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}
