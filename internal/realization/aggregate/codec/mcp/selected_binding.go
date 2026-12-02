package mcpcodec

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
)

// BindingEvidence is the selected contribution, excluding Pi's host-local
// options. It is private input to consent, not an unmasked display value.
type BindingEvidence struct {
	Present bool   `json:"present"`
	Value   string `json:"value"`
}

type BindingCompensation struct {
	Before          BindingEvidence `json:"before"`
	After           BindingEvidence `json:"after"`
	CreatedFull     string          `json:"created_full,omitempty"`
	ParentExisted   bool            `json:"parent_existed"`
	DocumentExisted bool            `json:"document_existed"`
}

type SelectedBinding struct {
	codec     mcpProjectionCodec
	selection aggregate.Selection
	before    BindingEvidence
	desired   string
}

func PlanSelectedBinding(document aggregate.Document, recorded, desired aggregate.ManagedContribution) (SelectedBinding, error) {
	plan, err := selectedBinding(recorded, desired)
	if err != nil {
		return SelectedBinding{}, err
	}
	state, err := plan.read(document)
	if err != nil {
		return SelectedBinding{}, err
	}
	plan.before = bindingEvidence(state)
	if _, _, err := plan.Patch(document); err != nil {
		return SelectedBinding{}, err
	}
	return plan, nil
}

func selectedBinding(recorded, desired aggregate.ManagedContribution) (SelectedBinding, error) {
	contract := recorded.Contract()
	if err := recorded.Validate(); err != nil {
		return SelectedBinding{}, err
	}
	if err := desired.Validate(); err != nil || !contract.Equal(desired.Contract()) {
		return SelectedBinding{}, fmt.Errorf("MCP selected contribution differs from its recorded placement")
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contract})
	if err != nil {
		return SelectedBinding{}, err
	}
	codec := mcpProjectionCodec{contractID: contract.CodecContractID()}
	operations, selected, failure := codec.selectedProjections(aggregate.AbsentDocument(), selection)
	if failure != nil {
		return SelectedBinding{}, failure
	}
	for _, contribution := range []aggregate.ManagedContribution{recorded, desired} {
		if _, err := operations.compareCanonicalEntry(nil, selected[0].serverID, []byte(contribution.CanonicalContribution())); err != nil {
			return SelectedBinding{}, err
		}
	}
	return SelectedBinding{codec: codec, selection: selection, desired: desired.CanonicalContribution()}, nil
}

func (plan SelectedBinding) Before() BindingEvidence { return plan.before }
func (plan SelectedBinding) Current() bool {
	return plan.before.Present && plan.before.Value == plan.desired
}

func (plan SelectedBinding) read(document aggregate.Document) (aggregate.ProjectionState, error) {
	snapshot, failure := plan.codec.Read(document, plan.selection)
	if failure != nil {
		return aggregate.ProjectionState{}, failure
	}
	return snapshot.States()[0], nil
}

func bindingEvidence(state aggregate.ProjectionState) BindingEvidence {
	return BindingEvidence{Present: state.Present(), Value: state.DeclaredProjection()}
}

func (plan SelectedBinding) Patch(fresh aggregate.Document) (aggregate.Document, *BindingCompensation, error) {
	before, err := plan.read(fresh)
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	if bindingEvidence(before) != plan.before {
		return aggregate.Document{}, nil, fmt.Errorf("selected MCP binding differs from the approved observation")
	}
	if plan.Current() {
		return fresh, nil, nil
	}
	wanted := BindingEvidence{Present: true, Value: plan.desired}
	result, after, err := plan.edit(fresh, wanted, before.Present(), false, false)
	if err != nil {
		return aggregate.Document{}, nil, err
	}
	proof := &BindingCompensation{Before: plan.before, After: wanted, ParentExisted: before.ParentPresent(), DocumentExisted: fresh.Exists()}
	if !before.Present() {
		proof.CreatedFull = after.CanonicalProjection()
	}
	if _, err := plan.restore(result, *proof); err != nil {
		return aggregate.Document{}, nil, err
	}
	return result, proof, nil
}

func RestoreSelectedBinding(fresh aggregate.Document, recorded, desired aggregate.ManagedContribution, proof BindingCompensation) (aggregate.Document, error) {
	plan, err := selectedBinding(recorded, desired)
	if err != nil {
		return aggregate.Document{}, err
	}
	return plan.restore(fresh, proof)
}

func (plan SelectedBinding) restore(fresh aggregate.Document, proof BindingCompensation) (aggregate.Document, error) {
	if proof.After != (BindingEvidence{Present: true, Value: plan.desired}) || proof.Before == proof.After ||
		proof.Before.Present != (proof.Before.Value != "") || proof.Before.Present == (proof.CreatedFull != "") ||
		proof.Before.Present && !proof.ParentExisted || proof.ParentExisted && !proof.DocumentExisted {
		return aggregate.Document{}, fmt.Errorf("invalid selected MCP compensation proof")
	}
	state, err := plan.read(fresh)
	if err != nil {
		return aggregate.Document{}, err
	}
	actual := bindingEvidence(state)
	if actual == proof.Before {
		return fresh, nil
	}
	if actual != proof.After || !proof.Before.Present && proof.CreatedFull != state.CanonicalProjection() {
		return aggregate.Document{}, fmt.Errorf("selected MCP binding is neither its displaced nor its published state")
	}
	result, _, err := plan.edit(fresh, proof.Before, true, proof.ParentExisted, proof.DocumentExisted)
	return result, err
}

func (plan SelectedBinding) edit(document aggregate.Document, result BindingEvidence, present, parentBefore, documentBefore bool) (aggregate.Document, aggregate.ProjectionState, error) {
	operations, selected, failure := plan.codec.selectedProjections(document, plan.selection)
	if failure != nil {
		return aggregate.Document{}, aggregate.ProjectionState{}, failure
	}
	name := selected[0].serverID
	var change MCPProjectionMutation
	var content []byte
	var err error
	keepDocument := true
	if result.Present {
		if present {
			change, err = NewMCPProjectionUpsert(name, []byte(result.Value))
		} else {
			change, err = NewMCPProjectionInsert(name, []byte(result.Value))
		}
		if err == nil {
			content, err = operations.FoldMutations(document.Content(), []MCPProjectionMutation{change})
		}
	} else {
		change, err = NewMCPProjectionRemoval(name)
		if err == nil {
			content, keepDocument, err = operations.RestoreMutations(document.Content(), []MCPProjectionMutation{change}, parentBefore)
		}
	}
	if err != nil {
		return aggregate.Document{}, aggregate.ProjectionState{}, err
	}
	if err := operations.VerifyMutations(content, []MCPProjectionMutation{change}); err != nil {
		return aggregate.Document{}, aggregate.ProjectionState{}, err
	}
	candidate := aggregate.ExistingDocument(content)
	if !keepDocument && !documentBefore {
		candidate = aggregate.AbsentDocument()
	}
	state, err := plan.read(candidate)
	if err != nil {
		return aggregate.Document{}, aggregate.ProjectionState{}, err
	}
	if bindingEvidence(state) != result {
		return aggregate.Document{}, aggregate.ProjectionState{}, fmt.Errorf("MCP patch did not read back as its expected selected contribution")
	}
	return candidate, state, nil
}
