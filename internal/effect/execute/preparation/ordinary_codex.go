package preparation

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
)

// RecordOrdinaryCodexHome ties placement to selected output effects. An
// unrelated change or a no-op does not bind a legacy installation.
func RecordOrdinaryCodexHome(
	before, after durable.Snapshot,
	selected pathauthority.Reference,
	paths []ManagedPathEffect,
	aggregates []AggregateEffect,
) (durable.Snapshot, error) {
	if !slices.ContainsFunc(paths, affectsOrdinaryCodexPath) &&
		!slices.ContainsFunc(aggregates, affectsOrdinaryCodexAggregate) {
		return after.WithOrdinaryCodexHome(before, pathauthority.Reference{})
	}
	if selected.IsZero() {
		return durable.Snapshot{}, fmt.Errorf("ordinary Codex output effects require a qualified home")
	}
	return after.WithOrdinaryCodexHome(before, selected)
}

func affectsOrdinaryCodexPath(effect ManagedPathEffect) bool {
	if effect.Scope() == target.ScopeGlobal && effect.Destination().OrdinaryHome() == output.RootCodexHome {
		return true
	}
	previous, present := effect.PreviousState()
	return present && previous.Scope() == target.ScopeGlobal && previous.Destination().OrdinaryHome() == output.RootCodexHome
}

func affectsOrdinaryCodexAggregate(effect AggregateEffect) bool {
	return effect.Scope() == target.ScopeGlobal && effect.Destination().OrdinaryHome() == output.RootCodexHome
}
