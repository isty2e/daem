package hostmutation

import (
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/operationplan"
)

func ForwardEffectNodes(builder *operationplan.EffectStructureBuilder, managed ManagedPathSchedule, aggregates []effectpreparation.AggregateEffect, promotions *applyprogram.PromotionSchedule) []operationplan.EffectNode {
	var nodes []operationplan.EffectNode
	appendPath := func(operation ManagedPathOperation) {
		prefix := operation.ScheduleReference()
		if operation.mutatesHost() {
			nodes = append(nodes, applyprogram.ForwardObligation(builder, prefix, operationplan.EffectStepPersistence))
		} else {
			nodes = append(nodes, applyprogram.CheckedStep(builder, prefix+"/record", operationplan.EffectStepObservation))
		}
	}
	for operation := range managed.Operations(ManagedPathPublishPhase) {
		appendPath(operation)
		nodes = append(nodes, promotions.ForKeys(builder, ProvisionalAcquireKeysForManagedPath(operation.Effect(), ManagedPathPublishPhase))...)
	}
	for index, effect := range aggregates {
		prefix := AggregateScheduleReference(index)
		if effect.Kind() == effectpreparation.AggregateEffectRecord {
			nodes = append(nodes, applyprogram.CheckedStep(builder, prefix+"/record", operationplan.EffectStepObservation))
		} else {
			nodes = append(
				nodes,
				applyprogram.CheckedStep(builder, prefix+"/preconditions", operationplan.EffectStepObservation),
				applyprogram.ForwardObligation(builder, prefix, operationplan.EffectStepPersistence),
			)
		}
		nodes = append(nodes, promotions.ForKeys(builder, ProvisionalAcquireKeysForAggregate(effect))...)
	}
	for operation := range managed.Operations(ManagedPathRetirePhase) {
		appendPath(operation)
	}
	return nodes
}
