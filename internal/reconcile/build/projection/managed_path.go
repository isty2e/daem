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
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	SupplyObservations     []observe.ExactSupplyObservation
	States                 []durable.ManagedPathState
	Evidence               []observe.ManagedPathEvidence
	ManageUnmanagedMatches bool
	Settings               setting.Control
	purpose                managedPathDecisionPurpose
	replace                *topologyprojection.FileReplacementSelection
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

// BoundPaths settles configuration files before key selection. Ordinary
// installations still need live reads and the remaining script users.
type BoundPaths struct {
	Settings setting.Control
	ordinary pathInput
	files    []reconcile.ManagedPathDecisionInput
	inspect  bool
}

// Bind uses the retained file observations to decide which keys can leave
// ordinary planning. Derive modes and expectations from the same selection.
func (input ManagedPathInput) Bind(modes setting.ModePlan) (BoundPaths, error) {
	ordinary, files, err := bindPaths(input)
	if err != nil {
		return BoundPaths{}, err
	}
	requests, err := files.fileRequests()
	if err != nil {
		return BoundPaths{}, err
	}
	settings, decisions, err := input.Settings.Files(requests, modes)
	if err != nil {
		return BoundPaths{}, err
	}
	return BoundPaths{Settings: settings, ordinary: ordinary, files: decisions, inspect: input.Context == reconcile.ContextInspect}, nil
}

// BuildManagedPathDecisions handles a complete observation without mode changes or scripts.
func BuildManagedPathDecisions(input ManagedPathInput) ([]reconcile.ManagedPathDecision, error) {
	paths, err := input.Bind(setting.ModePlan{})
	if err != nil {
		return nil, err
	}
	return paths.Decisions(nil, ManagedPathConstraints{}, reconcile.ScriptPhase{}, nil)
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
	input.replace = &selection
	return BuildManagedPathDecisions(input)
}

// BuildManagedPathInventoryDecisions classifies selected path occupancy and
// ownership from the persisted lock without asserting that its source is fresh.
// The result is suitable for read-only inventory projection, not execution.
func BuildManagedPathInventoryDecisions(
	input ManagedPathInventoryInput,
) ([]reconcile.ManagedPathDecision, error) {
	paths, err := (ManagedPathInput{
		Locked: input.Locked, Expectations: input.Expectations, SelectedTargets: input.SelectedTargets,
		States: input.States, Evidence: input.Evidence, Settings: input.Settings, purpose: managedPathInventoryPurpose,
	}).Bind(setting.ModePlan{})
	if err != nil {
		return nil, err
	}
	return paths.Decisions(nil, input.Constraints, reconcile.ScriptPhase{Installed: input.InstalledHookUses}, nil)
}

// Decisions completes ordinary installations. Pass nil evidence to reuse a
// complete observation supplied to Bind, as in inventory and replacement.
func (paths BoundPaths) Decisions(evidence []observe.ManagedPathEvidence, constraints ManagedPathConstraints, scripts reconcile.ScriptPhase, excludedScripts map[topology.SubjectID]bool) ([]reconcile.ManagedPathDecision, error) {
	ordinary := paths.ordinary
	if evidence != nil {
		index, err := managedPathEvidenceIndex(evidence)
		if err != nil {
			return nil, err
		}
		ordinary.evidence = index
	}
	ordinary.constraints = constraints
	decisions, err := ordinary.ordinaryDecisions(paths.inspect, paths.Settings.Physical, scripts, excludedScripts)
	if err != nil {
		return nil, err
	}
	decisions = append(decisions, paths.files...)
	slices.SortFunc(decisions, compareManagedPathDecisions)
	if replace := ordinary.replace; replace != nil && len(decisions) == 0 {
		return nil, fmt.Errorf("no declared file placement for %s on the selected targets", replace.Declaration())
	}
	return canonicalManagedPathDecisions(decisions)
}
