package apply

import (
	"os"
	"path/filepath"
	"testing"

	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestApplyForwardEffectScheduleFitsLegacyReservationDemand(t *testing.T) {
	_, manifestPath := writePiPackageMCPFixture(t)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := prepared.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	planned := prepared.lifecycle.planned
	plan, err := stateDirEffectPlanFor(planned)
	if err != nil {
		t.Fatal(err)
	}
	if err := requireLegacyApplyDemandDominance(plan.schedule.full, plan.demand); err != nil {
		t.Fatal(err)
	}
	if plan.demand.DescendantPath() != planned.assessment.StatePath {
		t.Fatalf(
			"descendant path = %q, want %q",
			plan.demand.DescendantPath(),
			planned.assessment.StatePath,
		)
	}
}

func TestFinalEffectScheduleRejectsChangedManagedInput(t *testing.T) {
	root, manifestPath := writePiPackageMCPFixture(t)
	initial, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	planned := initial.lifecycle.planned
	plan, err := stateDirEffectPlanFor(planned)
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}

	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, filepath.Join(root, "instructions.md"), "managed instructions\n")
	manifest = append(manifest, []byte(`
[instructions.project]
source = "instructions.md"
targets = ["pi"]
`)...)
	writeApplyFile(t, manifestPath, string(manifest))
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{
		ManifestPath: manifestPath,
	}); err != nil {
		t.Fatal(err)
	}
	changed, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := changed.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	if _, err := equivalentFinalSchedule(
		plan.schedule.finalBinding(),
		changed.lifecycle.planned,
	); err == nil {
		t.Fatal("changed managed input retained the reserved final schedule")
	}
}

func TestApplyForwardEffectScheduleIsDeterministic(t *testing.T) {
	_, manifestPath := writePiPackageMCPFixture(t)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := prepared.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	planned := prepared.lifecycle.planned
	applyInput, err := applyEffectInput(planned)
	if err != nil {
		t.Fatal(err)
	}
	first, err := compileApplyForwardEffectSchedule(planned, applyInput)
	if err != nil {
		t.Fatal(err)
	}
	second, err := compileApplyForwardEffectSchedule(planned, applyInput)
	if err != nil {
		t.Fatal(err)
	}
	if !first.full.Equal(second.full) ||
		!first.final.Equal(second.final) ||
		!first.continuation.finalRoutePlan.equal(second.continuation.finalRoutePlan) {
		t.Fatal("identical apply facts produced different effect plans")
	}
}
