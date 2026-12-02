package hookcodec

import (
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/encoding/hookdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// HandlerObservation describes what the recorded contribution identifies, not
// what happens to match the current lock.
type HandlerObservation string

const (
	HandlerExact      HandlerObservation = "exact"
	HandlerAbsent     HandlerObservation = "absent"
	HandlerUnresolved HandlerObservation = "unresolved"
)

var (
	ErrHandlerUnresolved = errors.New("selected Hook handler cannot be independently identified")
	ErrHandlerStale      = errors.New("selected Hook handler differs from the approved observation")
)

// HandlerComparison contains only the selected contribution. Actual is empty
// unless the recorded handler is identified exactly. The strings are unmasked
// codec values, not safe display output or evidence of write authority.
type HandlerComparison struct {
	Before                 HandlerObservation
	Actual, Desired        string
	MatchesDesired         bool
	DesiredMatchesRecorded bool
}

// CompareHandler uses other recorded contributions at this physical placement
// to exclude known peers when checking absence. Desired, unclaimed, or foreign
// entries do not supply identities for the current observation.
func CompareHandler(before aggregate.ProjectionState, recorded, desired aggregate.ManagedContribution, peers []aggregate.ManagedContribution) (HandlerComparison, error) {
	inputs, err := newHandlerInputs(recorded, desired, peers)
	if err != nil {
		return HandlerComparison{}, err
	}
	hooks, err := inputs.projection(before)
	if err != nil {
		return HandlerComparison{}, err
	}
	comparison, _ := inputs.compare(hooks)
	return comparison, nil
}

type handlerKey struct {
	event, matcher string
	handler        hookHandler
}

func contributionKey(value canonicalHookContribution) handlerKey {
	return handlerKey{value.Event, value.Group.Matcher, value.Group.Hooks[0]}
}

type handlerInputs struct {
	contract           aggregate.ProjectionContract
	recorded, desired  handlerKey
	oldValue, newValue string
	peers              map[handlerKey]int
	peerDigests        map[string]int
}

func newHandlerInputs(recorded, desired aggregate.ManagedContribution, peers []aggregate.ManagedContribution) (handlerInputs, error) {
	contract := recorded.Contract()
	if _, err := handlerSelection(contract); err != nil {
		return handlerInputs{}, err
	}
	if err := hookdocument.ValidateCardinality(0, len(peers)+1, len(peers)+1); err != nil {
		return handlerInputs{}, err
	}
	codec := hookJSONCodec{contractID: contract.CodecContractID()}
	parse := func(item aggregate.ManagedContribution) (handlerKey, error) {
		if !item.Contract().Equal(contract) {
			return handlerKey{}, fmt.Errorf("Hook contributions must share the selected placement contract")
		}
		contribution, err := codec.validatedHookContribution(item)
		if err != nil {
			return handlerKey{}, err
		}
		return contributionKey(contribution), nil
	}
	old, err := parse(recorded)
	if err != nil {
		return handlerInputs{}, err
	}
	want, err := parse(desired)
	if err != nil {
		return handlerInputs{}, err
	}
	inputs := handlerInputs{
		contract: contract, recorded: old, desired: want,
		oldValue: recorded.CanonicalContribution(), newValue: desired.CanonicalContribution(),
		peers: make(map[handlerKey]int, len(peers)),
	}
	for _, peer := range peers {
		key, err := parse(peer)
		if err != nil {
			return handlerInputs{}, err
		}
		inputs.peers[key]++
	}
	return inputs, nil
}

func handlerSelection(contract aggregate.ProjectionContract) (aggregate.Selection, error) {
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contract})
	if err != nil {
		return aggregate.Selection{}, err
	}
	codec := hookJSONCodec{contractID: contract.CodecContractID()}
	if _, failure := codec.selectedHookContract(aggregate.AbsentDocument(), selection); failure != nil {
		return aggregate.Selection{}, failure
	}
	return selection, nil
}

func (inputs handlerInputs) projection(state aggregate.ProjectionState) (map[string][]hookGroup, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	if !state.Contract().Equal(inputs.contract) {
		return nil, fmt.Errorf("Hook observation does not match the selected placement contract")
	}
	if state.Absent() {
		return nil, nil
	}
	if !state.Present() {
		return nil, ErrHandlerUnresolved
	}
	return decodeCanonicalHookProjection(state.CanonicalProjection())
}

type handlerPosition struct {
	event          string
	group, handler int
}

func selectedHandler(hooks map[string][]hookGroup, wanted handlerKey) (handlerPosition, int) {
	var found handlerPosition
	count := 0
	for groupIndex, group := range hooks[wanted.event] {
		if group.Matcher != wanted.matcher {
			continue
		}
		for handlerIndex, handler := range group.Hooks {
			if handler == wanted.handler {
				found = handlerPosition{wanted.event, groupIndex, handlerIndex}
				count++
			}
		}
	}
	return found, count
}

func (inputs handlerInputs) peerCount(key handlerKey) int {
	if inputs.peerDigests != nil {
		digest, err := contributionDigest(key)
		if err != nil {
			return 0
		}
		return inputs.peerDigests[digest]
	}
	return inputs.peers[key]
}

func (inputs handlerInputs) compare(hooks map[string][]hookGroup) (HandlerComparison, handlerPosition) {
	result := HandlerComparison{Before: HandlerUnresolved, Desired: inputs.newValue, DesiredMatchesRecorded: inputs.recorded == inputs.desired}
	position, count := selectedHandler(hooks, inputs.recorded)
	switch {
	case count == 1 && inputs.peerCount(inputs.recorded) == 0:
		result.Before, result.Actual = HandlerExact, inputs.oldValue
		result.MatchesDesired = result.DesiredMatchesRecorded
	case count == 0:
		seen := make(map[handlerKey]int)
		for event, groups := range hooks {
			for _, group := range groups {
				for _, handler := range group.Hooks {
					key := handlerKey{event, group.Matcher, handler}
					seen[key]++
					if seen[key] > inputs.peerCount(key) {
						return result, handlerPosition{}
					}
				}
			}
		}
		result.Before = HandlerAbsent
	}
	return result, position
}

func (inputs handlerInputs) read(document aggregate.Document) (map[string][]hookGroup, error) {
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{inputs.contract})
	if err != nil {
		return nil, err
	}
	codec := hookJSONCodec{contractID: inputs.contract.CodecContractID()}
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		return nil, failure
	}
	return inputs.projection(snapshot.States()[0])
}

func (key handlerKey) sameGroup(other handlerKey) bool {
	return key.event == other.event && key.matcher == other.matcher
}
