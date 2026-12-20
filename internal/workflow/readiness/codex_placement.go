package readiness

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/output"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

// A failed selection prevents location reads during inspection. A mismatch
// at a known home still supplies live addresses for interference checks.
type ordinaryHomeCheck struct {
	qualified pathauthority.Reference
	failure   string
	unlocated bool
}

func (check ordinaryHomeCheck) apply(facts *observe.ControlFacts) {
	if check.failure == "" {
		return
	}
	for _, member := range catalog.Product().OrdinaryHomeMembers(output.RootCodexHome) {
		facts.BlockPlacement(member.Destination, check.failure)
	}
}

func inspectOrdinaryHome(ctx context.Context, paths daempaths.Paths, state durable.Snapshot, budget rootedpath.PhysicalTraversalBudget,
	reads *pathObservations, aggregates managedAggregatePlanningInputs, selection targetselection.Selection, inspect bool,
) (ordinaryHomeCheck, output.RootRole, error) {
	usesHome := func(request liveobserve.ManagedPathRequest) bool {
		return request.Destination.OrdinaryHome() == output.RootCodexHome
	}
	required := slices.ContainsFunc(reads.ordinary, usesHome)
	if !required {
		for projection := range aggregates.placements() {
			doc := projection.Document()
			if selection.Includes(doc.Target()) && doc.AggregateRoot().OrdinaryHome() == output.RootCodexHome {
				required = true
				break
			}
		}
	}
	if !required {
		return ordinaryHomeCheck{}, "", ctx.Err()
	}
	check, err := assessOrdinaryCodexHome(ctx, paths, state, budget)
	if err != nil {
		return ordinaryHomeCheck{}, "", err
	}
	if inspect && check.unlocated {
		reads.ordinary = slices.DeleteFunc(reads.ordinary, usesHome)
		return check, output.RootCodexHome, nil
	}
	return check, "", nil
}

func assessOrdinaryCodexHome(ctx context.Context, paths daempaths.Paths, state durable.Snapshot, budget rootedpath.PhysicalTraversalBudget) (ordinaryHomeCheck, error) {
	if budget == nil {
		budget = physicalwork.NewPathBudget()
	}
	selection, err := codexhostpath.SelectedHome(paths)
	if err != nil {
		return ordinaryHomeCheck{failure: fmt.Sprintf("cannot select the Codex home for managed output: %v", err), unlocated: true}, ctx.Err()
	}
	selected, err := physicalhostpath.ObserveCodexOutputHome(ctx, selection, budget)
	if err != nil {
		return ordinaryCodexHomeUnavailable(ctx, "selected", true, err)
	}
	if !state.HasOrdinaryCodexOutputs() {
		return ordinaryHomeCheck{qualified: selected.Reference()}, ctx.Err()
	}

	recorded := state.OrdinaryCodexHome()
	description := "recorded"
	if recorded.IsZero() {
		userHome, err := paths.UserHomeDir()
		if err != nil {
			return ordinaryHomeCheck{failure: fmt.Sprintf("cannot qualify the historical default Codex home: %v", err)}, ctx.Err()
		}
		defaultHome, err := codexhostpath.SelectHome(paths.ManifestRoot, userHome, "")
		if err != nil {
			return ordinaryHomeCheck{failure: fmt.Sprintf("cannot qualify the historical default Codex home: %v", err)}, ctx.Err()
		}
		legacy, err := physicalhostpath.ObserveCodexOutputHome(ctx, defaultHome, budget)
		if err != nil {
			return ordinaryCodexHomeUnavailable(ctx, "historical default", false, err)
		}
		recorded, description = legacy.Reference(), "historical default"
	}

	return compareOrdinaryHomes(selected.Reference(), recorded, description), ctx.Err()
}

func compareOrdinaryHomes(reference, recorded pathauthority.Reference, description string) ordinaryHomeCheck {
	if !reference.Identity().Equal(recorded.Identity()) {
		return ordinaryHomeCheck{failure: fmt.Sprintf(
			"managed Codex outputs use the %s home %q; selected home is %q; changing codex_home or CODEX_HOME does not move managed outputs",
			description, recorded.Locator(), reference.Locator(),
		)}
	}
	return ordinaryHomeCheck{qualified: reference}
}

func ordinaryCodexHomeUnavailable(ctx context.Context, which string, unlocated bool, cause error) (ordinaryHomeCheck, error) {
	if err := ctx.Err(); err != nil {
		return ordinaryHomeCheck{}, err
	}
	if _, ok := cause.(physicalhostpath.CodexHomeUnavailable); ok {
		return ordinaryHomeCheck{failure: fmt.Sprintf("cannot qualify the %s Codex home for managed output: %v", which, cause), unlocated: unlocated}, nil
	}
	return ordinaryHomeCheck{}, cause
}

// ExplainOrdinaryCodexPlacementFailure preserves a strict Native claim
// refusal, while identifying an independently verified wrong-home selection
// if it prevented reconciliation from reporting individual output rows.
func ExplainOrdinaryCodexPlacementFailure(ctx context.Context, input Input, cause error) error {
	if !errors.Is(cause, ownership.ErrClaimMissing) || input.PersistenceEpoch == nil || input.NativeReplacement != nil ||
		!slices.ContainsFunc(catalog.Product().OrdinaryHomeMembers(output.RootCodexHome), func(m catalog.HomeMember) bool { return input.Selection.Includes(m.Target) }) {
		return cause
	}
	state, err := input.PersistenceEpoch.Snapshot()
	if err != nil || !state.HasOrdinaryCodexOutputs() {
		return cause
	}
	budget, budgetErr := input.PersistenceEpoch.PhysicalBudget()
	if budgetErr != nil {
		return cause
	}
	check, err := assessOrdinaryCodexHome(ctx, input.Paths, state, budget)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return cause
	}
	if check.failure != "" {
		return fmt.Errorf("%w; %s", cause, check.failure)
	}
	return cause
}
