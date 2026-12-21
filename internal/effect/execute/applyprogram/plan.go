// Package applyprogram checks forward Apply steps, visibility and the handoff
// from a failed step to recovery. It grants no mutation authority.
package applyprogram

import (
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output/ownership"
)

type Plan struct {
	segment          operationplan.EffectNode
	structure        operationplan.EffectStructure
	promotionIndexes map[ownership.LogicalKey]int
	changed          bool
	valid            bool
}

func NoOpPlan() (Plan, error) {
	var builder operationplan.EffectStructureBuilder
	segment := operationplan.EffectSequence()
	structure, err := builder.Compile(segment)
	if err != nil {
		return Plan{}, err
	}
	return Plan{segment: segment, structure: structure, valid: true}, nil
}

func (plan Plan) Changed() bool { return plan.changed }

func (plan Plan) Segment() operationplan.EffectNode { return plan.segment }

// ReservationDemand returns the capacity needed for this whole Apply phase.
func (plan Plan) ReservationDemand() (operationplan.Demand, error) {
	return plan.structure.ReservationDemand()
}

func (plan Plan) SameStructure(other Plan) bool {
	return plan.structure.Equal(other.structure)
}
