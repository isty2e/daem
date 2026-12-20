package durable

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
)

func hasOrdinaryCodexOutputs(paths []ManagedPathState, aggregates []ManagedAggregateState) bool {
	for _, state := range paths {
		if state.Scope() == target.ScopeGlobal && state.Destination().OrdinaryHome() == output.RootCodexHome {
			return true
		}
	}
	for _, state := range aggregates {
		contribution := state.Contribution()
		if contribution.Scope() == target.ScopeGlobal && contribution.AggregateRoot().OrdinaryHome() == output.RootCodexHome {
			return true
		}
	}
	return false
}

// HasOrdinaryCodexOutputs reports whether State still manages ordinary global
// Codex outputs, including installations that predate recorded home bindings.
func (snapshot Snapshot) HasOrdinaryCodexOutputs() bool {
	return hasOrdinaryCodexOutputs(snapshot.managedPaths, snapshot.managedAggregates)
}

// OrdinaryCodexHome is the retained physical placement, not a lookup selector.
func (snapshot Snapshot) OrdinaryCodexHome() pathauthority.Reference {
	return snapshot.ordinaryCodexHome
}

// WithOrdinaryCodexHome records a qualified home for an effect on this cohort.
// A surviving record never adopts a new location or locator spelling.
func (snapshot Snapshot) WithOrdinaryCodexHome(before Snapshot, observed pathauthority.Reference) (Snapshot, error) {
	if !snapshot.HasOrdinaryCodexOutputs() {
		return snapshot, nil
	}
	if !observed.IsZero() {
		if err := observed.Validate(); err != nil {
			return Snapshot{}, err
		}
	}
	if retained := before.ordinaryCodexHome; !retained.IsZero() {
		if !observed.IsZero() && !retained.Identity().Equal(observed.Identity()) {
			return Snapshot{}, fmt.Errorf("ordinary Codex outputs are recorded in %q, not %q", retained.Locator(), observed.Locator())
		}
		snapshot.ordinaryCodexHome = retained
	} else {
		snapshot.ordinaryCodexHome = observed
	}
	return snapshot, nil
}
