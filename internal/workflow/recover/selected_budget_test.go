//go:build darwin || linux

package recover

import (
	"testing"

	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/selectedwork"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

func TestSelectedRecoveryFitsItsPublicationEstimate(t *testing.T) {
	for _, family := range []string{"skill", "file"} {
		t.Run(family, func(t *testing.T) {
			var input PlanInput
			var value record.SelectedPayloadRecord
			var root, id, dir string
			var listings int
			if family == "skill" {
				f := prepareSkillRecoveryFixture(t, false)
				input, value, listings = f.input, f.record, f.listingWork
				root, id, dir = f.paths.RecoveryDir, f.record.OperationID(), f.active.OperationDir()
			} else {
				f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{})
				for _, p := range f.plans {
					if err := p.Execute(t.Context(), f.active); err != nil {
						t.Fatal(err)
					}
				}
				input, value = f.input, f.value
				root, id, dir = f.paths.RecoveryDir, f.value.OperationID(), f.active.OperationDir()
			}
			projection := physicalwork.NewCaptureBudget(nil)
			if err := selectedwork.ReserveInvocation(root, id, value, listings, projection); err != nil {
				t.Fatal(err)
			}
			prepared, err := Plan(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()

			// Remove the projected surplus, not the cost already spent on
			// public planning. Replanning and retirement share what's left.
			live := prepared.lifecycle.planned.(recoveryPreparation).physicalPathBudget.(*physicalwork.Budget)
			if err := live.AdmitPhysicalWork(0, projection.RemainingEntries(), projection.RemainingBytes()); err != nil {
				t.Fatal(err)
			}
			if _, err := Execute(t.Context(), prepared, ExecuteOptions{}); err != nil {
				t.Fatal(err)
			}
			assertRecoverPathAbsent(t, dir)
		})
	}
}

func TestSelectedRecoveryAdmitsAndRefusesAgainstRemainingRetirementWork(t *testing.T) {
	for _, family := range []string{"skill", "file"} {
		for _, low := range []bool{false, true} {
			name := family + "/sufficient"
			if low {
				name = family + "/journal-fits-but-operation-does-not"
			}
			t.Run(name, func(t *testing.T) {
				var input PlanInput
				var path, operationDir, after string
				if family == "skill" {
					f := prepareSkillRecoveryFixture(t, false)
					input, path, operationDir, after = f.input, f.host+"/SKILL.md", f.active.OperationDir(), "locked SKILL.md"
				} else {
					f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{})
					plan := f.plans[0]
					if err := plan.Execute(t.Context(), f.active); err != nil {
						t.Fatal(err)
					}
					input, path, operationDir, after = f.input, plan.Placement().HostPath, f.active.OperationDir(), "locked textual payload\n"
				}
				prepared, err := Plan(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				defer prepared.Close()
				budget := prepared.lifecycle.planned.(recoveryPreparation).physicalPathBudget.(*physicalwork.Budget)
				// Scale production credit, not the active tree dimensions. Both
				// allocations fit one complete tiny tree, whereas 32 entries
				// cannot fit the active seal and all subsequent retirement work.
				remaining := 600
				if low {
					remaining = 32
				}
				if err := budget.AdmitPhysicalWork(0, budget.RemainingEntries()-remaining, budget.RemainingBytes()-(1<<20)); err != nil {
					t.Fatal(err)
				}
				_, err = Execute(t.Context(), prepared, ExecuteOptions{})
				if low {
					if err == nil {
						t.Fatal("insufficient recovery work admitted")
					}
					if got := string(readRecoverTestFile(t, path)); got != after {
						t.Fatalf("recovery spent partial effects despite budget refusal: %q", got)
					}
					assertRecoverPathPresent(t, operationDir)
				} else {
					if err != nil {
						t.Fatal(err)
					}
					assertRecoverPathAbsent(t, operationDir)
					if got := string(readRecoverTestFile(t, path)); got == after {
						t.Fatal("budgeted recovery did not compensate the file")
					}
				}
			})
		}
	}
}
