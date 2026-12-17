package nativeoperation

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/effect/execute/claimoperation"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/effect/execute/removaloperation"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/target"
)

type nativeOrdinaryApply struct {
	managedMutations   []journalrecord.ManagedPathMutation
	aggregateMutations []journalrecord.ManagedAggregateMutation
	demands            recovery.RemovalDemandSet
	managedSchedule    hostmutation.ManagedPathSchedule
	ownership          claimoperation.State
}

func nativeOrdinaryApplyFor(input NativeApplyInput, work nativeApplyWork, operationID string) (nativeOrdinaryApply, error) {
	managed, err := effectpreparation.ManagedPathJournalMutations(work.managed)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	aggregates, err := effectpreparation.AggregateJournalMutations(work.ordinaryAggregates)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	demands, err := removaloperation.EffectDemands(work.managed, work.ordinaryAggregates, input.ManagedPathEvidence)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	schedule, err := hostmutation.PlanManagedPaths(work.managed)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	managedOwnership, err := claimoperation.PlanManagedPaths(work.managed, input.Owner, input.Ownership, operationID)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	aggregateOwnership, err := claimoperation.PlanAggregates(work.ordinaryAggregates, input.Owner, input.Ownership, operationID)
	if err != nil {
		return nativeOrdinaryApply{}, err
	}
	return nativeOrdinaryApply{
		managedMutations: managed, aggregateMutations: aggregates, demands: demands,
		managedSchedule: schedule, ownership: claimoperation.NewState(managedOwnership, aggregateOwnership),
	}, nil
}

func bindNativeOrdinaryApply(ctx context.Context, input NativeApplyInput, work nativeApplyWork, authority *operation) error {
	for _, effect := range work.managed {
		if err := authority.bindPhysicalAuthority(effect.Scope(), effect.Destination(), effect.BindingConsumers()); err != nil {
			return err
		}
		if previous, exists := effect.PreviousState(); exists && (previous.Scope() != effect.Scope() || previous.Destination() != effect.Destination()) {
			if err := authority.bindPhysicalAuthority(previous.Scope(), previous.Destination(), effect.PreviousPhysicalTargets()); err != nil {
				return err
			}
		}
		if effect.Kind() == effectpreparation.ManagedPathEffectCreate || effect.Kind() == effectpreparation.ManagedPathEffectReplace {
			if _, err := effectpreparation.ManagedPathPayload(effect, input.Payloads); err != nil {
				return fmt.Errorf("prepare joint managed payload: %w", err)
			}
		}
	}
	for _, effect := range work.ordinaryAggregates {
		for _, document := range effect.BindingDocuments() {
			if err := authority.bindPhysicalAuthority(
				document.Scope(),
				document.AggregateRoot(),
				[]target.Target{document.Target()},
			); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
