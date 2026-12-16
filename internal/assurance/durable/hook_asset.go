package durable

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

// HookInputs records verified renderer inputs for one uninterrupted managed command.
// An omitted set leaves older history unknown only at possible input addresses.
type HookInputs struct {
	substitutions []realization.HookAssetAddress
	complete      bool
}

func (inputs HookInputs) Substitutions() []realization.HookAssetAddress {
	return slices.Clone(inputs.substitutions)
}
func (inputs HookInputs) Complete() bool { return inputs.complete }
func (inputs HookInputs) Recorded() bool { return inputs.complete || len(inputs.substitutions) != 0 }

func (inputs HookInputs) Contains(address realization.HookAssetAddress) bool {
	_, found := slices.BinarySearchFunc(inputs.substitutions, address, realization.CompareHookAssetAddress)
	return found
}

func (inputs HookInputs) Equal(other HookInputs) bool {
	return inputs.complete == other.complete && slices.Equal(inputs.substitutions, other.substitutions)
}

// Settle adds acceptances to the previous inputs only for the same command.
// The zero value is the canonical omission when the command has no possible input.
func (inputs HookInputs) Settle(possible, accepted []realization.HookAssetAddress, continuing bool) (HookInputs, error) {
	if !continuing {
		inputs = HookInputs{complete: true}
	}
	confirmed := append(inputs.Substitutions(), accepted...)
	slices.SortFunc(confirmed, realization.CompareHookAssetAddress)
	confirmed = slices.Compact(confirmed)
	for _, address := range confirmed {
		if !slices.Contains(possible, address) {
			return HookInputs{}, fmt.Errorf("hook input %q is not present in the command", address.Destination)
		}
	}
	return HookInputs{substitutions: confirmed, complete: len(possible) > 0 && (inputs.complete || len(confirmed) == len(possible))}, nil
}

func (state ManagedAggregateState) HookInputs() HookInputs { return state.hookInputs }

func (state ManagedAggregateState) WithHookInputs(inputs HookInputs) (ManagedAggregateState, error) {
	if _, ok := aggregate.HookPlacementForCodec(state.contribution.CodecContractID()); !ok {
		return ManagedAggregateState{}, fmt.Errorf("only a hook contribution can record script inputs")
	}
	state.hookInputs = inputs
	return state, nil
}

// HookAssetWork is the outstanding preparation or unattributed historical
// coverage of one installation. Neither list identifies a managed handler.
type HookAssetWork struct {
	prepared, legacy []target.Target
}

func (work HookAssetWork) Prepared() []target.Target { return slices.Clone(work.prepared) }
func (work HookAssetWork) Legacy() []target.Target   { return slices.Clone(work.legacy) }
func (work HookAssetWork) Empty() bool               { return len(work.prepared) == 0 && len(work.legacy) == 0 }

func (work HookAssetWork) Equal(other HookAssetWork) bool {
	return slices.Equal(work.prepared, other.prepared) && slices.Equal(work.legacy, other.legacy)
}

// HookAssetWork returns false for the original consumer_targets encoding.
func (state ManagedPathState) HookAssetWork() (HookAssetWork, bool) {
	if state.hookWork == nil {
		return HookAssetWork{legacy: state.consumerTargets}, false
	}
	return *state.hookWork, true
}

func (state ManagedPathState) WithHookAssetWork(prepared, legacy []target.Target) (ManagedPathState, error) {
	if len(prepared) != 0 && len(legacy) != 0 {
		return ManagedPathState{}, fmt.Errorf("script preparation and legacy coverage cannot coexist")
	}
	for _, list := range [][]target.Target{prepared, legacy} {
		for i, t := range list {
			if _, ok := aggregate.HookPlacementFor(t, state.scope); !ok || i > 0 && list[i-1] >= t {
				return ManagedPathState{}, fmt.Errorf("noncanonical or unsupported script target %q", t)
			}
		}
	}
	state.consumerTargets = nil
	state.hookWork = &HookAssetWork{prepared: slices.Clone(prepared), legacy: slices.Clone(legacy)}
	return state, state.validate()
}

// WithdrawsScriptWorkFrom permits State-only reductions without changing
// any part of the installed baseline or transferring coverage to another tool.
func (state ManagedPathState) WithdrawsScriptWorkFrom(prior ManagedPathState) bool {
	if !prior.IsHookAsset() || state.hookWork == nil {
		return false
	}
	was, _ := prior.HookAssetWork()
	now := *state.hookWork
	subset := func(old, next []target.Target) bool {
		return !slices.ContainsFunc(next, func(t target.Target) bool { return !slices.Contains(old, t) })
	}
	if was.Equal(now) || !subset(was.prepared, now.prepared) || !subset(was.legacy, now.legacy) {
		return false
	}
	reduced, err := prior.WithHookAssetWork(now.prepared, now.legacy)
	return err == nil && state.Equal(reduced)
}

func (snapshot Snapshot) HasHookAssetEvidence() bool {
	return slices.ContainsFunc(snapshot.managedPaths, func(p ManagedPathState) bool { return p.hookWork != nil }) ||
		slices.ContainsFunc(snapshot.managedAggregates, func(a ManagedAggregateState) bool { return a.hookInputs.Recorded() })
}

// PathIdentityTargets derives journal identity from this image, not from demand or live references.
func (snapshot Snapshot) PathIdentityTargets(path ManagedPathState) []target.Target {
	if path.hookWork == nil {
		return path.ConsumerTargets()
	}
	address := realization.HookAssetAddress{Subject: path.subject, Destination: path.destination}
	var targets []target.Target
	for _, row := range snapshot.managedAggregates {
		if row.hookInputs.Contains(address) {
			targets = append(targets, row.contribution.Target())
		}
	}
	slices.Sort(targets)
	return slices.Compact(targets)
}
