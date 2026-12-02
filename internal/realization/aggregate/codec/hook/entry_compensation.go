package hookcodec

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/encoding/hookdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// HandlerCompensation is subject-local journal evidence. It never includes a
// document or event image. Displaced is the actual handler literal, or the
// actual singleton group when a move removed the entire group.
type HandlerCompensation struct {
	Recorded        string             `json:"recorded"`
	Desired         string             `json:"desired"`
	Before          HandlerObservation `json:"before"`
	Displaced       string             `json:"displaced,omitempty"`
	Gap             *HandlerGap        `json:"gap,omitempty"`
	PeerDigests     []string           `json:"peer_digests,omitempty"`
	CreatedEvent    bool               `json:"created_event,omitempty"`
	CreatedHooks    bool               `json:"created_hooks,omitempty"`
	CreatedDocument bool               `json:"created_document,omitempty"`
}

// HandlerGap binds insertion for a moved handler to surviving neighbors, not
// to stale indexes. An empty side means there was no peer on that side.
type HandlerGap struct {
	Group bool   `json:"group,omitempty"`
	Left  string `json:"left,omitempty"`
	Right string `json:"right,omitempty"`
}

func (proof HandlerCompensation) Validate(contract aggregate.ProjectionContract) error {
	_, err := proof.inputs(contract)
	return err
}

func (proof HandlerCompensation) inputs(contract aggregate.ProjectionContract) (handlerInputs, error) {
	if _, err := handlerSelection(contract); err != nil {
		return handlerInputs{}, err
	}
	bad := fmt.Errorf("invalid Hook handler compensation evidence")
	old, err := decodeCanonicalHookContribution(proof.Recorded)
	if err != nil {
		return handlerInputs{}, err
	}
	newValue, err := decodeCanonicalHookContribution(proof.Desired)
	if err != nil {
		return handlerInputs{}, err
	}
	inputs := handlerInputs{contract: contract, recorded: contributionKey(old), desired: contributionKey(newValue), oldValue: proof.Recorded, newValue: proof.Desired}
	if proof.CreatedDocument && !proof.CreatedHooks || proof.CreatedHooks && !proof.CreatedEvent {
		return handlerInputs{}, bad
	}
	switch proof.Before {
	case HandlerAbsent:
		if proof.Displaced != "" || proof.Gap != nil {
			return handlerInputs{}, bad
		}
		if err := hookdocument.ValidateCardinality(0, len(proof.PeerDigests)+1, len(proof.PeerDigests)+1); err != nil {
			return handlerInputs{}, err
		}
		if !slices.IsSorted(proof.PeerDigests) {
			return handlerInputs{}, bad
		}
		inputs.peerDigests = make(map[string]int, len(proof.PeerDigests))
		for _, digest := range proof.PeerDigests {
			if !validHookDigest(digest) {
				return handlerInputs{}, bad
			}
			inputs.peerDigests[digest]++
		}
		if inputs.peerCount(inputs.desired) != 0 {
			return handlerInputs{}, bad
		}
	case HandlerExact:
		if inputs.recorded == inputs.desired || proof.Displaced == "" || int64(len(proof.Displaced)) > hookdocument.MaximumBytes ||
			len(proof.PeerDigests) != 0 || proof.CreatedDocument || proof.CreatedHooks ||
			(inputs.recorded.sameGroup(inputs.desired) != (proof.Gap == nil)) ||
			(proof.CreatedEvent && inputs.recorded.event == inputs.desired.event) {
			return handlerInputs{}, bad
		}
		if !json.Valid([]byte(proof.Displaced)) {
			return handlerInputs{}, bad
		}
		// Qualify the raw displaced value with the same strict projection parser
		// used for host observations, including field and duplicate-key rules.
		groupLiteral := proof.Displaced
		if proof.Gap == nil || !proof.Gap.Group {
			matcher, err := json.Marshal(inputs.recorded.matcher)
			if err != nil {
				return handlerInputs{}, err
			}
			groupLiteral = `{"matcher":` + string(matcher) + `,"hooks":[` + proof.Displaced + `]}`
		}
		event, err := json.Marshal(inputs.recorded.event)
		if err != nil {
			return handlerInputs{}, err
		}
		projection, _, err := parseHookProjection([]byte(`{` + string(event) + `:[` + groupLiteral + `]}`))
		groups := projection[inputs.recorded.event]
		if err != nil || len(projection) != 1 || len(groups) != 1 || groups[0].Matcher != inputs.recorded.matcher ||
			len(groups[0].Hooks) != 1 || groups[0].Hooks[0] != inputs.recorded.handler {
			return handlerInputs{}, bad
		}
		if proof.Gap != nil {
			if !proof.Gap.Group && proof.Gap.Left == "" && proof.Gap.Right == "" {
				return handlerInputs{}, bad
			}
			for _, anchor := range []string{proof.Gap.Left, proof.Gap.Right} {
				if anchor == "" {
					continue
				}
				if !validHookDigest(anchor) {
					return handlerInputs{}, bad
				}
			}
		}
	default:
		return handlerInputs{}, bad
	}
	return inputs, nil
}

// Restore returns the fresh document unchanged if the selected pre-state is
// established. Otherwise it removes or swaps only the uniquely exact selected
// post-state, rejecting an unknown third state without changing the document.
func (proof HandlerCompensation) Restore(fresh aggregate.Document, contract aggregate.ProjectionContract) (aggregate.Document, error) {
	inputs, err := proof.inputs(contract)
	if err != nil {
		return aggregate.Document{}, err
	}
	doc, err := openHandlerDocument(fresh, inputs)
	if err != nil {
		return aggregate.Document{}, err
	}
	oldPos, oldCount := selectedHandler(doc.hooks, inputs.recorded)
	newPos, newCount := selectedHandler(doc.hooks, inputs.desired)
	if proof.Before == HandlerAbsent {
		if newCount == 0 {
			if comparison, _ := inputs.compare(doc.hooks); comparison.Before == HandlerAbsent {
				return fresh, nil
			}
			return aggregate.Document{}, ErrHandlerUnresolved
		}
		if newCount != 1 || inputs.recorded != inputs.desired && oldCount != 0 {
			return aggregate.Document{}, ErrHandlerUnresolved
		}
	} else {
		if newCount == 0 && oldCount == 1 {
			literal := doc.rawHandler(oldPos)
			if proof.Gap != nil && proof.Gap.Group {
				literal = doc.rawGroup(oldPos)
			}
			if literal == proof.Displaced {
				return fresh, nil
			}
		}
		if newCount != 1 || oldCount != 0 {
			return aggregate.Document{}, ErrHandlerUnresolved
		}
	}

	if proof.Gap == nil && proof.Before == HandlerExact {
		value, err := parseHookNode(proof.Displaced)
		if err != nil {
			return aggregate.Document{}, err
		}
		doc.swap(newPos, inputs.recorded, value)
		return doc.finish(inputs, false, inputs.recorded, 1)
	}

	doc.remove(newPos)
	if proof.Gap != nil {
		position, err := proof.Gap.locate(doc.hooks, inputs.recorded)
		if err != nil {
			return aggregate.Document{}, err
		}
		value, err := parseHookNode(proof.Displaced)
		if err != nil {
			return aggregate.Document{}, err
		}
		if proof.Gap.Group {
			doc.insertGroup(position, inputs.recorded, value)
		} else {
			doc.insertHandler(position, inputs.recorded, value)
		}
	}
	if proof.CreatedEvent && len(doc.hooks[inputs.desired.event]) == 0 {
		removeHookMember(doc.hooksObject(false), inputs.desired.event)
		delete(doc.hooks, inputs.desired.event)
	}
	if proof.CreatedHooks && len(doc.hooks) == 0 {
		removeHookMember(doc.rootObject(), "hooks")
		doc.hooks = nil
	}
	if proof.Before == HandlerAbsent {
		return doc.finish(inputs, proof.CreatedDocument, inputs.desired, 0)
	}
	return doc.finish(inputs, false, inputs.recorded, 1)
}

func oldHandlerGap(hooks map[string][]hookGroup, pos handlerPosition) (HandlerGap, error) {
	groups := hooks[pos.event]
	if len(groups[pos.group].Hooks) == 1 {
		left, right, err := gapAnchors(groups, pos.group)
		return HandlerGap{Group: true, Left: left, Right: right}, err
	}
	left, right, err := gapAnchors(groups[pos.group].Hooks, pos.handler)
	return HandlerGap{Left: left, Right: right}, err
}

func validHookDigest(digest string) bool {
	if len(digest) != 2*sha256.Size {
		return false
	}
	decoded, err := hex.DecodeString(digest)
	return err == nil && hex.EncodeToString(decoded) == digest
}

func contributionDigest(key handlerKey) (string, error) {
	return hookAnchor(canonicalHookContribution{Event: key.event, Group: hookGroup{Matcher: key.matcher, Hooks: []hookHandler{key.handler}}})
}

func hookAnchor(value any) (string, error) {
	content, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:]), nil
}

func gapAnchors[T any](items []T, index int) (left, right string, err error) {
	if index > 0 {
		left, err = hookAnchor(items[index-1])
		if err != nil {
			return "", "", err
		}
	}
	if index+1 < len(items) {
		right, err = hookAnchor(items[index+1])
	}
	return left, right, err
}

func (gap HandlerGap) locate(hooks map[string][]hookGroup, key handlerKey) (handlerPosition, error) {
	groups, present := hooks[key.event]
	if !present || groups == nil {
		return handlerPosition{}, ErrHandlerUnresolved
	}
	if gap.Group && gap.Left == "" && gap.Right == "" {
		return handlerPosition{event: key.event, group: len(groups)}, nil
	}
	var anchored, candidates []handlerPosition
	if gap.Group {
		indexes, exact, err := gapIndexes(gap, groups)
		if err != nil {
			return handlerPosition{}, err
		}
		for _, index := range indexes {
			candidates = append(candidates, handlerPosition{event: key.event, group: index})
		}
		for _, index := range exact {
			anchored = append(anchored, handlerPosition{event: key.event, group: index})
		}
	} else {
		for groupIndex, group := range groups {
			if group.Matcher != key.matcher {
				continue
			}
			indexes, exact, err := gapIndexes(gap, group.Hooks)
			if err != nil {
				return handlerPosition{}, err
			}
			for _, index := range indexes {
				candidates = append(candidates, handlerPosition{key.event, groupIndex, index})
			}
			for _, index := range exact {
				anchored = append(anchored, handlerPosition{key.event, groupIndex, index})
			}
		}
	}
	if len(anchored) == 1 {
		return anchored[0], nil
	}
	if len(anchored) == 0 && len(candidates) == 1 {
		return candidates[0], nil
	}
	return handlerPosition{}, ErrHandlerUnresolved
}

func gapIndexes[T any](gap HandlerGap, items []T) (partial, exact []int, err error) {
	anchors := make([]string, len(items))
	for i, item := range items {
		anchors[i], err = hookAnchor(item)
		if err != nil {
			return nil, nil, err
		}
	}
	for i := 0; i <= len(anchors); i++ {
		left := i > 0 && anchors[i-1] == gap.Left
		right := i < len(anchors) && anchors[i] == gap.Right
		if left || right {
			partial = append(partial, i)
		}
		if (left || i == 0 && gap.Left == "") && (right || i == len(anchors) && gap.Right == "") {
			exact = append(exact, i)
		}
	}
	return partial, exact, nil
}
