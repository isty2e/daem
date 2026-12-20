package execute

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
)

type applyStateTransition struct {
	nextState                durable.Snapshot
	retiredProjectClaimCount int
	adoptedProjectClaimCount int
	changed                  bool
}

func deriveApplyStateTransition(input ApplyInput) (applyStateTransition, error) {
	if err := rejectUnsupportedNativeInput(input); err != nil {
		return applyStateTransition{}, err
	}

	nextState, err := effectpreparation.AfterManagedPaths(input.CurrentState, input.ManagedPathEffects)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState, err = effectpreparation.AfterAggregates(nextState, input.AggregateEffects)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState, err = nextState.WithClaudeHookPlacement(input.CurrentState, input.Paths.ClaudeHookSettings)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState, err = effectpreparation.RecordOrdinaryCodexHome(input.CurrentState, nextState, input.OrdinaryCodexHome, input.ManagedPathEffects, input.AggregateEffects)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState, globalCarrierStateChanged, err := effectpreparation.ConvergeCommittedGlobalCarrierInstalls(
		nextState,
		input.GlobalCarrierClaims,
		input.ConfirmedRelationActions,
	)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState, retiredProjectClaimCount, err := effectpreparation.AfterRetiredProjectCarrierClaims(
		nextState,
		input.RetiredProjectCarrierClaims,
	)
	if err != nil {
		return applyStateTransition{}, err
	}
	completion, err := effectpreparation.CompleteProjectCarrierInstalls(
		nextState,
		input.ConfirmedRelationActions,
	)
	if err != nil {
		return applyStateTransition{}, err
	}
	nextState = completion.AfterState()
	projectClaimCountBeforeAdoption := len(nextState.ManagedCarrierClaims())
	nextState, adoptionStateChanged, err := nextState.WithAdoptedCarrierClaims(
		input.AdoptedProjectCarrierClaims,
	)
	if err != nil {
		return applyStateTransition{}, err
	}
	adoptedProjectClaimCount := len(nextState.ManagedCarrierClaims()) - projectClaimCountBeforeAdoption
	changed := len(input.ManagedPathEffects) != 0 ||
		len(input.AggregateEffects) != 0 ||
		globalCarrierStateChanged ||
		retiredProjectClaimCount != 0 ||
		completion.Changed() ||
		adoptionStateChanged
	return applyStateTransition{
		nextState:                nextState,
		retiredProjectClaimCount: retiredProjectClaimCount,
		adoptedProjectClaimCount: adoptedProjectClaimCount,
		changed:                  changed,
	}, nil
}
