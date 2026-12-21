package recoverygate

import (
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/operationplan"
)

// ReserveForwardEffectStructure admits the full counter budget before any
// effects. Each physical charge is monotone in the corresponding step counts.
func (authority EffectAuthority) ReserveForwardEffectStructure(
	structure operationplan.EffectStructure,
	statePath string,
) (*ForwardEffectAuthority, error) {
	counts, err := structure.StatefileDemand(statePath)
	if err != nil {
		return nil, err
	}
	if err := authority.requireInitialized(); err != nil {
		return nil, err
	}
	reserved, err := authority.lowerForwardPlan(counts)
	if err != nil {
		return nil, err
	}
	return authority.reserveLoweredPlan(counts, reserved)
}

func (authority EffectAuthority) lowerForwardPlan(
	plan operationplan.Demand,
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
		plan.DescendantPath(),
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
