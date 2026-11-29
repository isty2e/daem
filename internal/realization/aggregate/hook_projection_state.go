package aggregate

import "fmt"

// WithEmptyHookContainer retains the codec's observation that this present
// container has no handler groups. It is not vacant for adoption.
func (state ProjectionState) WithEmptyHookContainer() (ProjectionState, error) {
	if _, hook := HookPlacementForCodec(state.contract.CodecContractID()); !hook || !state.Present() {
		return ProjectionState{}, fmt.Errorf("empty Hooks container evidence requires a present Hook projection")
	}
	state.emptyHookContainer = true
	return state, nil
}

func (state ProjectionState) EmptyHookContainer() bool {
	return state.emptyHookContainer
}
