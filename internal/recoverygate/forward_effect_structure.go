package recoverygate

import (
	"fmt"

	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/operationplan"
)

// ReserveForwardEffectStructure reserves conservative counters for Apply.
// Unlike a cursor, independent counters cannot enforce mutually exclusive branches.
func (authority EffectAuthority) ReserveForwardEffectStructure(
	structure operationplan.EffectStructure,
	statePath string,
) (*ForwardEffectAuthority, error) {
	counts, err := structure.StatefileDemand(statePath)
	if err != nil {
		return nil, err
	}
	reachable, err := authority.reachableForwardWork(structure, counts.DescendantPath(), &counts)
	if err != nil {
		return nil, err
	}
	reserved, err := authority.lowerForwardPlan(counts, counts.DescendantPath())
	if err != nil {
		return nil, err
	}
	if !reserved.stateWork.dominates(reachable.stateWork) ||
		!reserved.totalWork.dominates(reachable.totalWork) ||
		reserved.descendantWork < reachable.descendantWork {
		return nil, fmt.Errorf("forward reservation does not cover reachable physical work")
	}
	return authority.reserveLoweredPlan(counts, reserved)
}

// A cursor can reserve each maximum separately: only one alternative can run.
// When Apply instead consumes counters, each alternative must also fit those counts.
func (authority EffectAuthority) reachableForwardWork(
	structure operationplan.EffectStructure,
	descendantPath string,
	counts *operationplan.Demand,
) (plannedStateDirOperation, error) {
	if err := authority.requireInitialized(); err != nil {
		return plannedStateDirOperation{}, err
	}
	alternatives, err := structure.DemandAlternatives()
	if err != nil {
		return plannedStateDirOperation{}, fmt.Errorf("lower forward effect structure: %w", err)
	}
	var maximum plannedStateDirOperation
	for _, alternative := range alternatives {
		if alternative.DescendantBindings() > 1 {
			return plannedStateDirOperation{}, fmt.Errorf(
				"forward effect structure requires %d descendant bindings; at most one is supported",
				alternative.DescendantBindings(),
			)
		}
		if counts != nil && !counts.Covers(alternative) {
			return plannedStateDirOperation{}, fmt.Errorf("forward reservation does not cover reachable demand")
		}
		path := ""
		if alternative.DescendantBindings() != 0 || alternative.DescendantValidations() != 0 || alternative.DescendantFileCommits() != 0 {
			if descendantPath == "" {
				return plannedStateDirOperation{}, fmt.Errorf("forward effect structure requires a descendant path binding")
			}
			path = descendantPath
		}
		planned, err := authority.lowerForwardPlan(alternative, path)
		if err != nil {
			return plannedStateDirOperation{}, err
		}
		if planned.hasDescendant {
			if maximum.hasDescendant && maximum.relative != planned.relative {
				return plannedStateDirOperation{}, fmt.Errorf("forward effect structure has inconsistent descendant bindings")
			}
			maximum.relative = planned.relative
			maximum.hasDescendant = true
		}
		maximum.stateWork = maximum.stateWork.maximum(planned.stateWork)
		maximum.totalWork = maximum.totalWork.maximum(planned.totalWork)
		maximum.descendantWork = max(maximum.descendantWork, planned.descendantWork)
	}
	if !maximum.hasDescendant && descendantPath != "" {
		return plannedStateDirOperation{}, fmt.Errorf("forward effect descendant path is set without descendant demand")
	}
	return maximum, nil
}

func (authority EffectAuthority) lowerForwardPlan(
	plan operationplan.Demand,
	descendantPath string,
) (plannedStateDirOperation, error) {
	stateValidations, createIfAbsent, err := forwardStateDirValidationPlan(
		authority.stateDir.PresentAtCapture(),
		plan,
	)
	if err != nil {
		return plannedStateDirOperation{}, err
	}
	fileSetCensuses, err := checkedForwardCount(plan.EnsureCalls(), 2)
	if err != nil {
		return plannedStateDirOperation{}, err
	}
	fileSetCensuses, err = checkedForwardAdd(fileSetCensuses, plan.BarrierValidationCalls())
	if err != nil {
		return plannedStateDirOperation{}, err
	}
	planned, err := authority.stateDir.planOperation(
		stateValidations,
		fileSetCensuses,
		createIfAbsent,
		descendantPath,
		plan.DescendantValidations(),
		plan.DescendantFileCommits(),
	)
	if err != nil {
		return plannedStateDirOperation{}, err
	}
	if fileSetCensuses != 0 {
		census, err := fileset.MaximumFenceCensusWork(authority.globalMetadataRoot, defaultStateDirMaximumPhysicalDepth)
		if err != nil {
			return plannedStateDirOperation{}, err
		}
		globalWork, err := (stateDirPhysicalWork{
			pathComponents: census.PathComponents, entries: census.Entries, bytes: census.Bytes,
		}).multiply(fileSetCensuses)
		if err != nil {
			return plannedStateDirOperation{}, err
		}
		planned.stateWork, err = planned.stateWork.add(globalWork)
		if err != nil {
			return plannedStateDirOperation{}, err
		}
		planned.totalWork, err = planned.totalWork.add(globalWork)
		if err != nil {
			return plannedStateDirOperation{}, err
		}
	}
	return planned, nil
}
