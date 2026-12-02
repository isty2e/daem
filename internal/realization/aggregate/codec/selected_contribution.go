package aggregatecodec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	"github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
)

// SelectedContributionEvidence supplies consent facts, not display bodies or
// permission to publish a document. Digest is only for enclosing fingerprints.
type SelectedContributionEvidence struct {
	Digest  string
	Absent  bool
	Current bool
}

type SelectedContributionPlan struct {
	actual   string
	evidence SelectedContributionEvidence
	patch    func(aggregate.Document) (aggregate.Document, json.RawMessage, error)
}

func (plan SelectedContributionPlan) Evidence() SelectedContributionEvidence { return plan.evidence }

// ActualValue is unmasked selected content. It must pass disclosure policy before display.
func (plan SelectedContributionPlan) ActualValue() (string, bool) {
	return plan.actual, !plan.evidence.Absent
}

func (plan SelectedContributionPlan) Patch(fresh aggregate.Document) (aggregate.Document, json.RawMessage, error) {
	if plan.patch == nil {
		return aggregate.Document{}, nil, fmt.Errorf("selected contribution plan is uninitialized")
	}
	return plan.patch(fresh)
}

func PlanSelectedContribution(document aggregate.Document, recorded, desired aggregate.ManagedContribution, peers []aggregate.ManagedContribution) (SelectedContributionPlan, error) {
	contract := recorded.Contract()
	var plan SelectedContributionPlan
	var actual string
	if _, hook := aggregate.HookPlacementForCodec(contract.CodecContractID()); hook {
		selected, err := hookcodec.PlanHandlerReplacement(document, recorded, desired, peers)
		if err != nil {
			return plan, err
		}
		comparison := selected.Comparison()
		plan.evidence.Absent, plan.evidence.Current = comparison.Before == hookcodec.HandlerAbsent, comparison.MatchesDesired
		actual = comparison.Actual
		plan.patch = func(fresh aggregate.Document) (aggregate.Document, json.RawMessage, error) {
			return selectedPatch(selected.Patch(fresh))
		}
	} else if _, mcp := mcpcodec.For(contract.CodecContractID()); mcp {
		selected, err := mcpcodec.PlanSelectedBinding(document, recorded, desired)
		if err != nil {
			return plan, err
		}
		actual = selected.Before().Value
		plan.evidence.Absent, plan.evidence.Current = !selected.Before().Present, selected.Current()
		plan.patch = func(fresh aggregate.Document) (aggregate.Document, json.RawMessage, error) {
			return selectedPatch(selected.Patch(fresh))
		}
	} else {
		return plan, fmt.Errorf("codec does not support selected contribution replacement")
	}
	content, err := json.Marshal([]string{string(contract.CodecContractID()), recorded.CanonicalContribution(), actual, desired.CanonicalContribution()})
	if err != nil {
		return SelectedContributionPlan{}, err
	}
	plan.actual = actual
	digest := sha256.Sum256(content)
	plan.evidence.Digest = hex.EncodeToString(digest[:])
	return plan, nil
}

func selectedPatch[T any](document aggregate.Document, proof *T, err error) (aggregate.Document, json.RawMessage, error) {
	if err != nil || proof == nil {
		return document, nil, err
	}
	data, err := json.Marshal(proof)
	return document, data, err
}

func RestoreSelectedContribution(fresh aggregate.Document, recorded, desired aggregate.ManagedContribution, proof json.RawMessage) (aggregate.Document, error) {
	contract := recorded.Contract()
	if !contract.Equal(desired.Contract()) {
		return aggregate.Document{}, fmt.Errorf("selected compensation contribution contract changed")
	}
	if err := jsonstrict.ValidateRecord(proof, "selected contribution compensation", 32); err != nil {
		return aggregate.Document{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(proof))
	decoder.DisallowUnknownFields()
	if _, hook := aggregate.HookPlacementForCodec(contract.CodecContractID()); hook {
		var stored hookcodec.HandlerCompensation
		if err := decoder.Decode(&stored); err != nil {
			return aggregate.Document{}, err
		}
		if stored.Recorded != recorded.CanonicalContribution() || stored.Desired != desired.CanonicalContribution() {
			return aggregate.Document{}, fmt.Errorf("hook compensation differs from its selected contribution")
		}
		return stored.Restore(fresh, contract)
	}
	if _, mcp := mcpcodec.For(contract.CodecContractID()); mcp {
		var stored mcpcodec.BindingCompensation
		if err := decoder.Decode(&stored); err != nil {
			return aggregate.Document{}, err
		}
		return mcpcodec.RestoreSelectedBinding(fresh, recorded, desired, stored)
	}
	return aggregate.Document{}, fmt.Errorf("codec does not support selected contribution recovery")
}
