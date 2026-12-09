package preparation

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// SameMutation compares logical actors, not unselected codec validation context.
func (effect AggregateEffect) SameMutation(other AggregateEffect) bool {
	if effect.documentAddress != other.documentAddress || effect.codecContractID != other.codecContractID {
		return false
	}
	return slices.EqualFunc(journaledAggregateActors(effect), journaledAggregateActors(other), sameAggregateActor)
}

func journaledAggregateActors(effect AggregateEffect) []AggregateProjectionEffect {
	return slices.DeleteFunc(slices.Clone(effect.projections), func(projection AggregateProjectionEffect) bool {
		return !projection.IsJournaled()
	})
}

func sameAggregateActor(a, b AggregateProjectionEffect) bool {
	if a.kind != b.kind || !a.contract.Equal(b.contract) ||
		!a.before.SelectedValueEqual(b.before) || !a.expected.SelectedValueEqual(b.expected) ||
		!slices.EqualFunc(a.previous, b.previous, durable.ManagedAggregateState.Equal) ||
		!slices.EqualFunc(a.subjects, b.subjects, func(a, b AggregateSubjectEffect) bool {
			return a.kind == b.kind && a.subject == b.subject && a.contract.Equal(b.contract) && a.retiresAbsent == b.retiresAbsent
		}) {
		return false
	}
	if a.desired == nil || b.desired == nil {
		return a.desired == nil && b.desired == nil
	}
	return a.desired.Equal(*b.desired)
}

// SelectedAggregateMutationsMatch compares the admitted actors that remain
// after deferral with a freshly composed program. A codec actor is indivisible.
func SelectedAggregateMutationsMatch(approved, current []AggregateEffect, selected reconcile.SelectedProjections) bool {
	for _, effect := range approved {
		var retained []AggregateProjectionEffect
		for _, projection := range effect.projections {
			if !projection.IsJournaled() {
				continue
			}
			keep, deferMember := false, false
			classify := func(subject topology.SubjectID) {
				if selected.Excludes(subject) {
					deferMember = true
				} else {
					keep = true
				}
			}
			for _, subject := range projection.subjects {
				classify(subject.subject)
			}
			for _, state := range projection.previous {
				classify(state.Subject())
			}
			if projection.desired != nil {
				for _, contribution := range projection.desired.Contributions() {
					classify(contribution.SubjectID())
				}
			}
			if keep && deferMember {
				return false
			}
			if keep {
				retained = append(retained, projection)
			}
		}
		if len(retained) == 0 {
			continue
		}
		if len(current) == 0 || effect.documentAddress != current[0].documentAddress ||
			effect.codecContractID != current[0].codecContractID ||
			!slices.EqualFunc(retained, journaledAggregateActors(current[0]), sameAggregateActor) {
			return false
		}
		current = current[1:]
	}
	return len(current) == 0
}
