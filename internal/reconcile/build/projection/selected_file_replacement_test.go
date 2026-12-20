package projection

import (
	"os"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/ownershiptest"
)

func TestSelectedReplacementOnlyDisplacesItsObservedOwnedFile(t *testing.T) {
	locked, supply, file, dest, want := managedHookAssetPathLock(t)
	selection, err := topologyprojection.SelectOwnedFiles(file.EntityID())
	if err != nil {
		t.Fatal(err)
	}
	different := artifact.HashFileContent([]byte("host edit"))
	installed := managedFileState(t, file, dest, want, realization.PathPermissionsExact, 0o700)
	_, _, unrelated := managedPathLock(t, "other", "other", []target.Target{target.TargetCodex}, "skill")
	otherState := managedPathState(t, unrelated, []target.Target{target.TargetCodex}, ".agents/skills/other", "old")
	for _, tc := range []struct {
		name                     string
		recorded, symlink, stale bool
		actual                   artifact.ContentHash
		kind                     reconcile.ManagedPathDecisionKind
	}{
		{"owned drift", true, false, false, different, reconcile.ManagedPathReplace},
		{"owned absent", true, false, false, "", reconcile.ManagedPathCreate},
		{"already desired", true, false, false, want, reconcile.ManagedPathNoOp},
		{"wrong type", true, true, false, "", reconcile.ManagedPathBlocked},
		{"unclaimed", false, false, false, want, reconcile.ManagedPathBlocked},
		{"missing state and file", false, false, false, "", reconcile.ManagedPathBlocked},
		{"stale source", true, false, true, different, reconcile.ManagedPathBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen observe.ManagedPathEvidence
			var err error
			if tc.symlink {
				seen, err = observe.NewWrongKind(file.SubjectID(), dest, os.ModeSymlink)
			} else {
				mode := os.FileMode(0)
				if tc.actual != "" {
					mode = 0o640
				}
				seen, err = observe.NewManagedPathEvidence(file.SubjectID(), dest, tc.actual != "", tc.actual, mode)
			}
			if err != nil {
				t.Fatal(err)
			}
			in := ManagedPathInput{
				Locked: locked, Expectations: []ManagedPathExpectation{managedPathExpectation(t, file)},
				SelectedTargets: planSelectedTargets(t, target.TargetCodex), SupplyObservations: []observe.ExactSupplyObservation{exactSupplyObservation(t, supply, tc.stale)},
				States: []durable.ManagedPathState{otherState}, Evidence: []observe.ManagedPathEvidence{seen},
				Settings: ownershiptest.UnclaimedPaths(seen),
			}
			if tc.recorded {
				in.States = append(in.States, installed)
			}
			rows, err := BuildSelectedFileReplacementDecisions(in, selection)
			if err != nil || len(rows) != 1 || rows[0].Subject() != file.SubjectID() || rows[0].Kind() != tc.kind {
				t.Fatalf("replacement: %v, %v", rows, err)
			}
			if tc.kind == reconcile.ManagedPathReplace && (rows[0].LiveHash() != different || rows[0].DesiredHash() != want || rows[0].LiveFileMode() != 0o640) {
				t.Fatal("replacement did not bind the displaced bytes and permissions")
			}
		})
	}
}
