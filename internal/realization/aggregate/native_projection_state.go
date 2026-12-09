package aggregate

import (
	"fmt"

	"github.com/isty2e/daem/internal/output"
)

// NewBlockedProjectionState records a native traversal obstruction, even if
// the blocking key is outside the selection. It grants no write to that key.
func NewBlockedProjectionState(contract ProjectionContract, ancestor output.KeyPath) (ProjectionState, error) {
	state := ProjectionState{contract: cloneProjectionContract(contract), parentPresent: true, blockingAncestor: ancestor}
	if ancestor.IsRoot() {
		return ProjectionState{}, fmt.Errorf("blocked native projection requires an ancestor key")
	}
	if err := state.Validate(); err != nil {
		return ProjectionState{}, err
	}
	return state, nil
}

func (state ProjectionState) BlockedBy() (output.KeyPath, bool) {
	return state.blockingAncestor, !state.blockingAncestor.IsRoot()
}

func (state ProjectionState) Absent() bool {
	return !state.present && state.blockingAncestor.IsRoot()
}

func (state ProjectionState) Equal(other ProjectionState) bool {
	return state.parentPresent == other.parentPresent && state.SelectedValueEqual(other)
}

// SameManagedProjection excludes outer-root presence for native keys and Hooks.
// Other codecs retain their managed container's presence as selected state.
func (state ProjectionState) SameManagedProjection(other ProjectionState) bool {
	_, native := AgentConfigSyntaxForCodec(state.contract.codecContractID)
	_, hook := HookPlacementForCodec(state.contract.codecContractID)
	if native || hook {
		return state.SelectedValueEqual(other)
	}
	return state.Equal(other)
}

// SelectedValueEqual compares the selected facts without parent presence.
func (state ProjectionState) SelectedValueEqual(other ProjectionState) bool {
	return state.contract.Equal(other.contract) && state.present == other.present &&
		state.canonicalProjection == other.canonicalProjection && state.blockingAncestor == other.blockingAncestor
}

// ValidateRestorationCoverage requires the observed value of each blocking
// ancestor. Knowing why a key is obstructed is not enough to restore it.
func (snapshot Snapshot) ValidateRestorationCoverage() error {
	return snapshot.validateBlockingAncestors(true)
}

func (snapshot Snapshot) validateBlockingAncestors(requireSelected bool) error {
	blocked := false
	for _, state := range snapshot.states {
		if !state.blockingAncestor.IsRoot() {
			blocked = true
			break
		}
	}
	if !blocked {
		return nil
	}

	byKey := make(map[output.KeyPath]ProjectionState, len(snapshot.states))
	for _, state := range snapshot.states {
		byKey[state.contract.address.KeyPath()] = state
	}
	for _, state := range snapshot.states {
		if state.blockingAncestor.IsRoot() {
			continue
		}
		ancestor, selected := byKey[state.blockingAncestor]
		if selected && !ancestor.present {
			return fmt.Errorf("native projection is blocked by an absent selected ancestor")
		}
		if requireSelected && !selected {
			return fmt.Errorf("restoring a blocked projection requires its observed ancestor")
		}
	}
	return nil
}
