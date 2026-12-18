package readiness

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
)

// qualifyOrdinaryCodexPlacement narrows a mismatch to the selected ordinary
// Codex cohort. Finding another claim with the same State owner cannot
// qualify that cohort's old placement.
func qualifyOrdinaryCodexPlacement(
	ctx context.Context,
	paths daempaths.Paths,
	state durable.Snapshot,
	observations []observe.OwnershipObservation,
	settings *observe.SettingClaims,
	budget rootedpath.PhysicalTraversalBudget,
) ([]observe.OwnershipObservation, pathauthority.Reference, error) {
	isOrdinary := func(observation observe.OwnershipObservation) bool {
		return observation.Destination().IsOrdinaryCodexOutput()
	}
	if !slices.ContainsFunc(observations, isOrdinary) {
		return observations, pathauthority.Reference{}, ctx.Err()
	}
	if budget == nil {
		budget = physicalwork.NewPathBudget()
	}

	selected, detail, err := assessOrdinaryCodexHome(ctx, paths, state, budget)
	if err != nil {
		return nil, pathauthority.Reference{}, err
	}
	if detail != "" {
		observations = slices.Clone(observations)
		for index, observation := range observations {
			if isOrdinary(observation) {
				observations[index] = observation.WithPlacementFailure(detail)
				settings.BlockPlacement(observation.Destination(), detail)
			}
		}
	}
	return observations, selected, nil
}

func assessOrdinaryCodexHome(ctx context.Context, paths daempaths.Paths, state durable.Snapshot, budget rootedpath.PhysicalTraversalBudget) (pathauthority.Reference, string, error) {
	selection, err := codexhostpath.SelectedHome(paths)
	if err != nil {
		return pathauthority.Reference{}, fmt.Sprintf("cannot select the Codex home for managed output: %v", err), ctx.Err()
	}
	selected, err := physicalhostpath.ObserveCodexOutputHome(ctx, selection, budget)
	if err != nil {
		return ordinaryCodexHomeUnavailable(ctx, "selected", err)
	}
	if !state.HasOrdinaryCodexOutputs() {
		return selected.Reference(), "", nil
	}

	recorded := state.OrdinaryCodexHome()
	description := "recorded"
	if recorded.IsZero() {
		userHome, err := paths.UserHomeDir()
		if err != nil {
			return pathauthority.Reference{}, fmt.Sprintf("cannot qualify the historical default Codex home: %v", err), ctx.Err()
		}
		defaultHome, err := codexhostpath.SelectHome(paths.ManifestRoot, userHome, "")
		if err != nil {
			return pathauthority.Reference{}, fmt.Sprintf("cannot qualify the historical default Codex home: %v", err), ctx.Err()
		}
		legacy, err := physicalhostpath.ObserveCodexOutputHome(ctx, defaultHome, budget)
		if err != nil {
			return ordinaryCodexHomeUnavailable(ctx, "historical default", err)
		}
		recorded, description = legacy.Reference(), "historical default"
	}

	reference := selected.Reference()
	if !reference.Identity().Equal(recorded.Identity()) {
		return pathauthority.Reference{}, fmt.Sprintf(
			"managed Codex outputs use the %s home %q; selected home is %q; changing codex_home or CODEX_HOME does not move managed outputs",
			description, recorded.Locator(), reference.Locator(),
		), nil
	}
	return reference, "", ctx.Err()
}

func ordinaryCodexHomeUnavailable(ctx context.Context, which string, cause error) (pathauthority.Reference, string, error) {
	if err := ctx.Err(); err != nil {
		return pathauthority.Reference{}, "", err
	}
	var unavailable physicalhostpath.CodexHomeUnavailable
	if errors.As(cause, &unavailable) {
		return pathauthority.Reference{}, fmt.Sprintf("cannot qualify the %s Codex home for managed output: %v", which, cause), nil
	}
	return pathauthority.Reference{}, "", cause
}

// ExplainOrdinaryCodexPlacementFailure preserves a strict Native claim
// refusal, while identifying an independently verified wrong-home selection
// if it prevented reconciliation from reporting individual output rows.
func ExplainOrdinaryCodexPlacementFailure(ctx context.Context, input Input, cause error) error {
	if !errors.Is(cause, ownership.ErrClaimMissing) || input.PersistenceEpoch == nil || input.NativeReplacement != nil ||
		!input.Selection.Includes(target.TargetCodex) {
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
	_, detail, err := assessOrdinaryCodexHome(ctx, input.Paths, state, budget)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return cause
	}
	if detail != "" {
		return fmt.Errorf("%w; %s", cause, detail)
	}
	return cause
}
