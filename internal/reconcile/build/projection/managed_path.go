package projection

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathInput contains locked desired facts, fresh evidence, and durable
// managed authority. It performs no observation or mutation.
type ManagedPathInput struct {
	Context                reconcile.OperationContext
	Locked                 lock.LockedSection
	Expectations           []ManagedPathExpectation
	Constraints            ManagedPathConstraints
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	SupplyObservations     []observe.ExactSupplyObservation
	States                 []durable.ManagedPathState
	Evidence               []observe.ManagedPathEvidence
	ManageUnmanagedMatches bool
	Settings               setting.Control
	InstalledHookUses      reconcile.HookAssetUses
	Scripts                reconcile.ScriptPhase
	ExcludedScripts        map[topology.SubjectID]bool
}

// ManagedPathInventoryInput contains only the static lock, durable state, live
// occupancy, and ownership facts needed to classify output inventory. It does
// not claim source freshness and cannot opt into unmanaged adoption.
type ManagedPathInventoryInput struct {
	Locked            lock.LockedSection
	Expectations      []ManagedPathExpectation
	Constraints       ManagedPathConstraints
	SelectedTargets   reconcile.SelectedTargets
	States            []durable.ManagedPathState
	Evidence          []observe.ManagedPathEvidence
	Settings          setting.Control
	InstalledHookUses reconcile.HookAssetUses
}

type managedPathDecisionPurpose uint8

const (
	managedPathExecutionPurpose managedPathDecisionPurpose = iota
	managedPathInventoryPurpose
)

func (purpose managedPathDecisionPurpose) listsRecordedAssetSeparately(subject topology.SubjectID, uses reconcile.HookAssetUses) bool {
	_, recorded := uses[subject]
	return purpose == managedPathInventoryPurpose && recorded
}

// BuildManagedPathDecisions reconciles every selected entity-backed path
// projection and every selected managed path state row.
func BuildManagedPathDecisions(input ManagedPathInput) ([]reconcile.ManagedPathDecision, error) {
	return buildManagedPathDecisions(input, managedPathExecutionPurpose, nil)
}

// BuildSelectedFileReplacementDecisions admits only copies belonging to the
// named declaration. Unselected destinations still participate in collision
// checks, but cannot contribute an effect to the returned plan.
func BuildSelectedFileReplacementDecisions(input ManagedPathInput, selection topologyprojection.FileReplacementSelection) ([]reconcile.ManagedPathDecision, error) {
	if err := selection.Validate(); err != nil {
		return nil, err
	}
	if input.ManageUnmanagedMatches {
		return nil, fmt.Errorf("file replacement cannot adopt unmanaged destinations")
	}
	return buildManagedPathDecisions(input, managedPathExecutionPurpose, &selection)
}

// BuildManagedPathInventoryDecisions classifies selected path occupancy and
// ownership from the persisted lock without asserting that its source is fresh.
// The result is suitable for read-only inventory projection, not execution.
func BuildManagedPathInventoryDecisions(
	input ManagedPathInventoryInput,
) ([]reconcile.ManagedPathDecision, error) {
	return buildManagedPathDecisions(ManagedPathInput{
		Locked:            input.Locked,
		Expectations:      input.Expectations,
		Constraints:       input.Constraints,
		SelectedTargets:   input.SelectedTargets,
		States:            input.States,
		Evidence:          input.Evidence,
		Settings:          input.Settings,
		InstalledHookUses: input.InstalledHookUses,
	}, managedPathInventoryPurpose, nil)
}

func buildManagedPathDecisions(
	input ManagedPathInput,
	purpose managedPathDecisionPurpose,
	replace *topologyprojection.FileReplacementSelection,
) ([]reconcile.ManagedPathDecision, error) {
	ordinary, files, err := bindPaths(input, purpose, replace)
	if err != nil {
		return nil, err
	}
	requests, err := files.fileRequests()
	if err != nil {
		return nil, err
	}
	settings, err := input.Settings.Files(requests)
	if err != nil {
		return nil, err
	}
	decisions, err := ordinary.ordinaryDecisions(input.Context == reconcile.ContextInspect, input.Settings.Physical, input.InstalledHookUses, input.Scripts, input.ExcludedScripts)
	if err != nil {
		return nil, err
	}
	decisions = append(decisions, settings...)
	slices.SortFunc(decisions, compareManagedPathDecisions)
	if replace != nil && len(decisions) == 0 {
		return nil, fmt.Errorf("no declared file placement for %s on the selected targets", replace.Declaration())
	}
	return canonicalManagedPathDecisions(decisions)
}
