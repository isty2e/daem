package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// SkillRepairPlacement retains state and observed content, not an executable
// whole-directory decision. Member planning owns the effects at this address.
type SkillRepairPlacement struct {
	Installed, Desired durable.ManagedPathState
	Observed           observe.ManagedPathEvidence
}

func selectedPathKind(selection topologyprojection.ReplacementSelection) realization.PathProjectionContentKind {
	if _, skill := selection.(topologyprojection.SkillReplacementSelection); skill {
		return realization.PathProjectionDirectory
	}
	return realization.PathProjectionFile
}

func SelectSkillRepairPlacements(input ManagedPathInput, selection topologyprojection.SkillReplacementSelection) ([]SkillRepairPlacement, error) {
	if err := selection.Validate(); err != nil {
		return nil, err
	}
	if input.ManageUnmanagedMatches {
		return nil, fmt.Errorf("skill replacement cannot adopt an unmanaged output")
	}
	rows, err := buildManagedPathDecisions(input, managedPathExecutionPurpose, selection)
	if err != nil {
		return nil, err
	}
	evidence, err := managedPathEvidenceIndex(input.Evidence)
	if err != nil {
		return nil, err
	}
	placements := make([]SkillRepairPlacement, 0, len(rows))
	for _, row := range rows {
		if row.IsBlocked() {
			return nil, fmt.Errorf("skill repair at %s is blocked: %s: %s", row.Destination(), row.Reason(), row.Detail())
		}
		installed, ok := row.PreviousState()
		if !ok || !installed.TreeMembers().Known() || !row.DesiredMembers().Known() {
			return nil, fmt.Errorf("installed or locked skill membership is unavailable at %s", row.Destination())
		}
		desired, err := durable.NewManagedPathState(row.Subject(), row.ConsumerTargets(), row.Scope(), row.Destination(), row.DesiredHash(), row.ContentKind(), row.PermissionPolicy(), 0)
		if err != nil {
			return nil, err
		}
		desired, err = desired.WithTreeMembers(row.DesiredMembers())
		if err != nil {
			return nil, err
		}
		live, ok := evidence[managedPathEvidenceKey{subject: row.Subject(), destination: row.Destination()}]
		if !ok {
			return nil, fmt.Errorf("missing observed skill placement")
		}
		placements = append(placements, SkillRepairPlacement{Installed: installed, Desired: desired, Observed: live})
	}
	return placements, nil
}
