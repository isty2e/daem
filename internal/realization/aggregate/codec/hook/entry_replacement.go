package hookcodec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
)

// HandlerReplacement freezes the selected observation, not the surrounding
// document. The caller still qualifies placement, locks, ownership and consent.
type HandlerReplacement struct {
	inputs     handlerInputs
	comparison HandlerComparison
}

func (plan HandlerReplacement) Comparison() HandlerComparison { return plan.comparison }

// PlanHandlerReplacement also verifies that the patch can be rendered and read
// back against the preview image, without writing it.
func PlanHandlerReplacement(document aggregate.Document, recorded, desired aggregate.ManagedContribution, peers []aggregate.ManagedContribution) (HandlerReplacement, error) {
	inputs, err := newHandlerInputs(recorded, desired, peers)
	if err != nil {
		return HandlerReplacement{}, err
	}
	doc, err := openHandlerDocument(document, inputs)
	if err != nil {
		return HandlerReplacement{}, err
	}
	comparison, pos := inputs.compare(doc.hooks)
	if comparison.Before == HandlerUnresolved {
		return HandlerReplacement{}, ErrHandlerUnresolved
	}
	plan := HandlerReplacement{inputs, comparison}
	if _, _, err := plan.verifiedPatch(doc, pos); err != nil {
		return HandlerReplacement{}, err
	}
	return plan, nil
}

// Patch operates on fresh bytes. The compensation proof describes these bytes,
// not preview bytes, and must be recorded before publishing the patch. A nil
// proof means no write is needed.
func (plan HandlerReplacement) Patch(fresh aggregate.Document) (aggregate.Document, *HandlerCompensation, error) {
	doc, err := openHandlerDocument(fresh, plan.inputs)
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	comparison, pos := plan.inputs.compare(doc.hooks)
	if comparison != plan.comparison {
		return aggregate.Document{}, nil, ErrHandlerStale
	}
	return plan.verifiedPatch(doc, pos)
}

func (plan HandlerReplacement) verifiedPatch(doc *handlerDocument, pos handlerPosition) (aggregate.Document, *HandlerCompensation, error) {
	result, proof, err := plan.patch(doc, pos)
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	if proof != nil {
		// A move is inadmissible if its displaced slot could not be recovered
		// even immediately after applying this patch.
		restored, err := proof.Restore(result, plan.inputs.contract)
		if err != nil {
			return aggregate.Document{}, nil, err
		}
		if err := plan.inputs.verifyRestored(doc.original, restored); err != nil {
			return aggregate.Document{}, nil, err
		}
	}
	return result, proof, nil
}

func (inputs handlerInputs) verifyRestored(original, restored aggregate.Document) error {
	if original.Exists() != restored.Exists() {
		return fmt.Errorf("Hook compensation did not recover the original document presence")
	}
	before, err := inputs.read(original)
	if err != nil {
		return err
	}
	after, err := inputs.read(restored)
	if err != nil {
		return err
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return err
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return err
	}
	if !bytes.Equal(beforeJSON, afterJSON) {
		return fmt.Errorf("Hook compensation did not recover the original selected slot")
	}
	return nil
}

func (plan HandlerReplacement) patch(doc *handlerDocument, pos handlerPosition) (aggregate.Document, *HandlerCompensation, error) {
	inputs := plan.inputs
	if plan.comparison.MatchesDesired {
		return doc.original, nil, nil
	}
	if _, count := selectedHandler(doc.hooks, inputs.desired); count != 0 || inputs.peers[inputs.desired] != 0 {
		return aggregate.Document{}, nil, ErrHandlerUnresolved
	}
	proof := &HandlerCompensation{Recorded: inputs.oldValue, Desired: inputs.newValue, Before: plan.comparison.Before}
	if plan.comparison.Before == HandlerExact {
		proof.Displaced = doc.rawHandler(pos)
		if inputs.recorded.sameGroup(inputs.desired) {
			literal, err := json.Marshal(inputs.desired.handler)
			if err != nil {
				return aggregate.Document{}, nil, err
			}
			value, err := parseHookNode(string(literal))
			if err != nil {
				return aggregate.Document{}, nil, err
			}
			doc.swap(pos, inputs.desired, value)
			result, err := doc.finish(inputs, false, inputs.desired, 1)
			return result, proof, err
		}
		gap, err := oldHandlerGap(doc.hooks, pos)
		if err != nil {
			return aggregate.Document{}, nil, err
		}
		proof.Gap = &gap
		if gap.Group {
			proof.Displaced = doc.rawGroup(pos)
		}
		doc.remove(pos)
	} else {
		for key, count := range inputs.peers {
			digest, err := contributionDigest(key)
			if err != nil {
				return aggregate.Document{}, nil, err
			}
			for range count {
				proof.PeerDigests = append(proof.PeerDigests, digest)
			}
		}
		slices.Sort(proof.PeerDigests)
	}

	event := inputs.desired.event
	groups, eventExists := doc.hooks[event]
	if eventExists && groups == nil {
		return aggregate.Document{}, nil, fmt.Errorf("Hook destination event does not contain an array")
	}
	proof.CreatedEvent = !eventExists
	proof.CreatedHooks = doc.hooks == nil
	proof.CreatedDocument = !doc.original.Exists()
	group := hookGroup{Matcher: inputs.desired.matcher, Hooks: []hookHandler{inputs.desired.handler}}
	literal, err := json.Marshal(group)
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	value, err := parseHookNode(string(literal))
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	doc.insertGroup(handlerPosition{event: event, group: len(groups)}, inputs.desired, value)
	result, err := doc.finish(inputs, false, inputs.desired, 1)
	return result, proof, err
}
