package applyprogram

import (
	"fmt"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output/ownership"
)

const OwnershipPromotionTrigger = "apply/ownership-promotion-finalization"

type PromotionSchedule struct {
	intentByKey map[ownership.LogicalKey]int
	keys        []ownership.LogicalKey
	scheduled   []bool
	triggered   bool
}

func ClaimTransitionObligation(
	builder *operationplan.EffectStructureBuilder,
	prefix string,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		CheckedStep(
			builder,
			prefix+"/transition-plan",
			operationplan.EffectStepObservation,
		),
		ForwardObligation(builder, prefix, operationplan.EffectStepPersistence),
	)
}

func ForwardObligation(
	builder *operationplan.EffectStructureBuilder,
	id string,
	settlement operationplan.EffectStepKind,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		CheckedStep(builder, id+"/forward", operationplan.EffectStepForwardEffect),
		CheckedStep(builder, id+"/settlement", settlement),
		CheckedStep(builder, id+"/acceptance", operationplan.EffectStepObservation),
	)
}

func CheckedStep(
	builder *operationplan.EffectStructureBuilder,
	id string,
	kind operationplan.EffectStepKind,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		builder.Step(id, kind),
		builder.Choice(
			id+"/outcome",
			builder.Step(id+"/outcome/success", operationplan.EffectStepNoOp),
			builder.Step(id+"/outcome/failure", operationplan.EffectStepTerminal),
		),
	)
}

func JournalRetirementSchedule(
	builder *operationplan.EffectStructureBuilder,
) []operationplan.EffectNode {
	return []operationplan.EffectNode{
		CheckedStep(
			builder,
			"apply/journal-retirement/project-validation",
			operationplan.EffectStepObservation,
		),
		CheckedStep(
			builder,
			"apply/journal-retirement/forward",
			operationplan.EffectStepForwardEffect,
		),
		CheckedStep(
			builder,
			"apply/journal-retirement/reload",
			operationplan.EffectStepObservation,
		),
		CheckedStep(
			builder,
			"apply/journal-retirement/settlement",
			operationplan.EffectStepRetirement,
		),
		CheckedStep(
			builder,
			"apply/journal-retirement/acceptance",
			operationplan.EffectStepObservation,
		),
		CheckedStep(
			builder,
			"apply/journal-retirement/final-project-validation",
			operationplan.EffectStepObservation,
		),
	}
}

func OwnershipPromotionReference(index int) string {
	return fmt.Sprintf("apply/ownership-promotion/%d", index)
}

func NewPromotionSchedule(
	provisional []ownership.ProvisionalAcquireIntent,
	triggered bool,
) (*PromotionSchedule, error) {
	schedule := &PromotionSchedule{
		intentByKey: make(map[ownership.LogicalKey]int, len(provisional)),
		keys:        make([]ownership.LogicalKey, len(provisional)),
		scheduled:   make([]bool, len(provisional)),
		triggered:   triggered,
	}
	for index, intent := range provisional {
		key := ownership.LogicalKey{
			Destination: intent.Destination(),
			Footprint:   intent.Footprint(),
		}
		if _, duplicate := schedule.intentByKey[key]; duplicate {
			return nil, fmt.Errorf(
				"duplicate provisional ownership effect key %q/%s",
				key.Destination,
				key.ScopeLabel(),
			)
		}
		schedule.intentByKey[key] = index
		schedule.keys[index] = key
	}
	return schedule, nil
}

// BindPlan compiles the phase from the same segment the workflow reserves.
func (schedule *PromotionSchedule) BindPlan(
	builder *operationplan.EffectStructureBuilder,
	segment operationplan.EffectNode,
) (Plan, error) {
	if schedule == nil {
		return Plan{}, fmt.Errorf("apply promotion schedule is unavailable")
	}
	for index, scheduled := range schedule.scheduled {
		if !scheduled {
			key := schedule.keys[index]
			return Plan{}, fmt.Errorf("provisional ownership effect %q/%s has no producing apply effect", key.Destination, key.ScopeLabel())
		}
	}
	structure, err := builder.Compile(builder.ForwardPhase("apply-effect/core", segment))
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		segment: segment, structure: structure, promotionIndexes: schedule.intentByKey,
		changed: true, valid: true,
	}, nil
}

func (schedule *PromotionSchedule) ForKeys(
	builder *operationplan.EffectStructureBuilder,
	keys []ownership.LogicalKey,
) []operationplan.EffectNode {
	if schedule == nil || len(keys) == 0 {
		return nil
	}
	result := make([]operationplan.EffectNode, 0)
	for _, key := range keys {
		index, present := schedule.intentByKey[key]
		if !present || schedule.scheduled[index] {
			continue
		}
		schedule.scheduled[index] = true
		result = append(result, schedule.choice(builder, index))
	}
	return result
}

func (schedule *PromotionSchedule) choice(
	builder *operationplan.EffectStructureBuilder,
	index int,
) operationplan.EffectNode {
	prefix := OwnershipPromotionReference(index)
	active := operationplan.EffectSequence(
		ForwardObligation(
			builder,
			prefix+"/journal",
			operationplan.EffectStepPersistence,
		),
		ForwardObligation(
			builder,
			prefix+"/claim",
			operationplan.EffectStepPersistence,
		),
	)
	if schedule.triggered {
		active = builder.Trigger(OwnershipPromotionTrigger, active)
	}
	return operationplan.EffectSequence(
		CheckedStep(builder, prefix+"/observation", operationplan.EffectStepObservation),
		builder.Choice(
			prefix+"/choice",
			builder.Step(prefix+"/noop", operationplan.EffectStepNoOp),
			active,
		),
	)
}
