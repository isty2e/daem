package hookcodec

import (
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/topology"
)

func handlerCounts(hooks map[string][]hookGroup) map[handlerKey]int {
	counts := make(map[handlerKey]int)
	for event, groups := range hooks {
		for _, group := range groups {
			for _, handler := range group.Hooks {
				counts[handlerKey{event, group.Matcher, handler}]++
			}
		}
	}
	return counts
}

// ValidateManagedHandlers checks the recorded subsequence within each event.
// Neighboring handlers are free to change, but a repeated managed key, a
// missing occurrence or a different execution order changes the baseline.
func (codec hookJSONCodec) ValidateManagedHandlers(state aggregate.ProjectionState, set aggregate.ContributionSet) error {
	_, _, err := codec.managedHandlers(state, set)
	return err
}

func (codec hookJSONCodec) managedHandlers(state aggregate.ProjectionState, set aggregate.ContributionSet) (map[string][]hookGroup, map[handlerKey]topology.SubjectID, error) {
	if !state.Present() || !set.Contract().Equal(state.Contract()) {
		return nil, nil, ErrHandlerUnresolved
	}
	hooks, err := decodeCanonicalHookProjection(state.CanonicalProjection())
	if err != nil {
		return nil, nil, err
	}
	recorded, err := codec.validatedHookContributions(set)
	if err != nil {
		return nil, nil, err
	}

	owners := make(map[handlerKey]topology.SubjectID)
	remaining := make(map[string][]handlerKey)
	for i, item := range set.Contributions() {
		key := contributionKey(recorded[i])
		owners[key] = item.SubjectID()
		remaining[key.event] = append(remaining[key.event], key)
	}
	for event, groups := range hooks {
		for _, group := range groups {
			for _, handler := range group.Hooks {
				key := handlerKey{event, group.Matcher, handler}
				if _, managed := owners[key]; !managed {
					continue
				}
				next := remaining[event]
				if len(next) == 0 || next[0] != key {
					return nil, nil, ErrHandlerUnresolved
				}
				remaining[event] = next[1:]
			}
		}
	}
	for _, missing := range remaining {
		if len(missing) != 0 {
			return nil, nil, ErrHandlerUnresolved
		}
	}
	return hooks, owners, nil
}

// MergeHandlers establishes continuity by value before using the subject
// to place a changed handler. An occupied addition needs exact adoption of
// the entire aggregate, so leave the original intent intact in that case.
func (codec hookJSONCodec) MergeHandlers(intent aggregate.ProjectionIntent, previous aggregate.ContributionSet) (aggregate.ProjectionIntent, *aggregate.ContributionSet, error) {
	before := intent.Before()
	hooks, old, err := codec.managedHandlers(before, previous)
	if err != nil {
		return intent, nil, err
	}
	desired, present := intent.Desired()
	if present && previous.Equal(desired) {
		same, err := intent.WithMergedHooks(before.CanonicalProjection())
		return same, nil, err
	}
	if len(old) != len(previous.Contributions()) {
		return intent, nil, ErrHandlerUnresolved
	}

	var occupied []aggregate.SubjectContribution
	byEvent := make(map[string][]hookGroup)
	anchors := make(map[handlerKey]int)
	if present {
		wanted, err := codec.validatedHookContributions(desired)
		if err != nil {
			return intent, nil, err
		}
		observed := handlerCounts(hooks)
		priorKeys := make(map[topology.SubjectID]handlerKey)
		for key, subject := range old {
			priorKeys[subject] = key
		}
		items := desired.Contributions()
		predecessors := commandhook.HandlerPredecessors(previous.Contributions(), items)
		for i, item := range items {
			key := contributionKey(wanted[i])
			next := len(byEvent[key.event])
			byEvent[key.event] = append(byEvent[key.event], wanted[i].Group)
			prior, matched := predecessors[item.SubjectID()]
			if owner, managed := old[key]; managed {
				if !matched || prior != owner {
					return intent, nil, ErrHandlerUnresolved
				}
				anchors[key] = next
			} else if observed[key] > 0 {
				occupied = append(occupied, item)
			} else if matched && priorKeys[prior].sameGroup(key) {
				anchors[priorKeys[prior]] = next
			}
		}
	}
	if len(occupied) > 0 {
		matches, err := aggregate.NewContributionSet(occupied)
		return intent, &matches, err
	}

	for event, groups := range hooks {
		merged := mergeEvent(event, groups, byEvent[event], old, anchors)
		if len(merged) == 0 && len(groups) != 0 {
			delete(hooks, event)
		} else {
			hooks[event] = merged
		}
		delete(byEvent, event)
	}
	for event, groups := range byEvent {
		hooks[event] = groups
	}
	if !present && len(handlerCounts(hooks)) == 0 {
		return intent, nil, nil
	}
	content, err := canonicalJSON(hooks)
	if err != nil {
		return intent, nil, err
	}
	merged, err := intent.WithMergedHooks(string(content))
	return merged, nil, err
}

// Insert newly ordered contributions before their next surviving neighbor.
// Split a group only where a new group must go between its handlers.
func mergeEvent(event string, groups, wanted []hookGroup, old map[handlerKey]topology.SubjectID, anchors map[handlerKey]int) []hookGroup {
	output := make([]hookGroup, 0, len(groups))
	next := 0
	for _, group := range groups {
		var kept []hookHandler
		for _, handler := range group.Hooks {
			key := handlerKey{event, group.Matcher, handler}
			if _, managed := old[key]; managed {
				position, ok := anchors[key]
				if !ok || position < next {
					continue
				}
				if position > next {
					if len(kept) > 0 {
						output = append(output, hookGroup{Matcher: group.Matcher, Hooks: kept})
						kept = nil
					}
					output = append(output, wanted[next:position]...)
				}
				handler = wanted[position].Hooks[0]
				next = position + 1
			}
			kept = append(kept, handler)
		}
		if len(kept) > 0 {
			output = append(output, hookGroup{Matcher: group.Matcher, Hooks: kept})
		}
	}
	return append(output, wanted[next:]...)
}
