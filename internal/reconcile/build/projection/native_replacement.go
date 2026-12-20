package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// KeyReplacement binds the selected keys to their read requirements before
// acquisition. Assessment cannot expand the selection or substitute a new one.
type KeyReplacement struct {
	documents setting.Documents
	selection topologyprojection.AgentConfigKeySelection
}

func (r KeyReplacement) Reads() []aggregate.Selection {
	return r.documents.Reads()
}

func (r KeyReplacement) Assess(evidence DocumentEvidence) ([]reconcile.AggregateDecision, error) {
	if err := r.selection.Validate(); err != nil {
		return nil, err
	}
	return evidence.assess(r.documents, false, nil, &r.selection)
}

func BindKeyReplacement(input DocumentBinding, selection topologyprojection.AgentConfigKeySelection) (KeyReplacement, error) {
	if err := selection.Validate(); err != nil {
		return KeyReplacement{}, err
	}
	if len(input.Expected) == 0 || len(input.Expected) != len(input.Desired) {
		return KeyReplacement{}, fmt.Errorf("replacement requires a nonempty, exactly covered desired key set")
	}
	selected := make(map[topology.SubjectID]struct{}, len(input.Expected))
	for _, contract := range input.Expected {
		id, key, native := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID())
		if !native || id != selection.Declaration() || !selection.Includes(key) {
			return KeyReplacement{}, fmt.Errorf("replacement contains a subject outside its selected native declaration")
		}
		selected[contract.SubjectID()] = struct{}{}
	}
	for _, desired := range input.Desired {
		if _, present := selected[desired.SubjectID()]; !present {
			return KeyReplacement{}, fmt.Errorf("replacement desired key is not selected")
		}
	}
	for _, previous := range input.States {
		if _, present := selected[previous.Subject()]; !present {
			return KeyReplacement{}, fmt.Errorf("replacement cannot retire unselected ownership")
		}
	}
	var locked []lock.LockedSubjectContract
	for subject := range selected {
		if contract, present := input.Locked.Subject(subject); present {
			locked = append(locked, contract)
		}
	}
	for _, contract := range input.Locked.Subjects() {
		if _, supplied := contract.ExactSupply(); supplied && contract.EntityID() == selection.Declaration() {
			locked = append(locked, contract)
		}
	}
	section, err := lock.NewLockedSection(locked, nil)
	if err != nil {
		return KeyReplacement{}, err
	}
	input.Locked = section
	documents, err := input.Bind()
	if err != nil {
		return KeyReplacement{}, err
	}
	return KeyReplacement{documents: documents, selection: selection}, nil
}
