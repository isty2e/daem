package projection

import (
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

// qualifiedAggregateAbsences distinguishes deletion from edits to an owned
// shared value. Every present occurrence must be explained by prior state.
func qualifiedAggregateAbsences(
	codec aggregate.Codec,
	before aggregate.ProjectionState,
	previous aggregate.ContributionSet,
	desired *aggregate.ContributionSet,
	relocating map[topology.SubjectID]struct{},
) (map[topology.SubjectID]struct{}, error) {
	if desired == nil && len(relocating) == 0 && (before.Absent() || before.EmptyHookContainer()) {
		result := make(map[topology.SubjectID]struct{})
		for _, item := range previous.Contributions() {
			result[item.SubjectID()] = struct{}{}
		}
		return result, nil
	}
	if _, hook := aggregate.HookPlacementForCodec(before.Contract().CodecContractID()); !hook || !before.Present() {
		return nil, nil
	}

	retained := make(map[topology.SubjectID]struct{})
	if desired != nil {
		for _, item := range desired.Contributions() {
			retained[item.SubjectID()] = struct{}{}
		}
	}
	observed, err := codec.ClassifyContributionOccupancy(before, previous)
	if err != nil {
		return nil, err
	}
	var present []aggregate.SubjectContribution
	absent := make(map[topology.SubjectID]struct{})
	for _, item := range previous.Contributions() {
		subject := item.SubjectID()
		occupancy, _ := observed.State(subject)
		switch occupancy {
		case aggregate.ContributionPresent:
			present = append(present, item)
		case aggregate.ContributionAbsent:
			_, stillDesired := retained[subject]
			_, moving := relocating[subject]
			if stillDesired || moving {
				return nil, nil
			}
			absent[subject] = struct{}{}
		default:
			return nil, nil
		}
	}
	if len(absent) == 0 || len(present) == 0 {
		return nil, nil
	}
	presentSet, err := aggregate.NewContributionSet(present)
	if err != nil {
		return nil, err
	}
	explained, err := codec.CanonicalProjection(presentSet)
	if err != nil {
		return nil, err
	}
	if before.DeclaredProjection() != explained {
		return nil, nil
	}
	return absent, nil
}
