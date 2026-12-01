package codexplugin

import (
	"context"
	"errors"
	"fmt"
	"os"

	observeconfig "github.com/isty2e/daem/internal/assurance/observe/config"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// InventoryUnavailable means that Codex inventory could not establish a
// relation fact. It is separate from an enclosing operation's failure.
type InventoryUnavailable struct{ cause error }

func (failure InventoryUnavailable) Error() string { return failure.cause.Error() }
func (failure InventoryUnavailable) Unwrap() error { return failure.cause }

type inventoryPathBudget struct {
	rootedpath.PhysicalTraversalBudget
	refused bool
}

func (budget *inventoryPathBudget) AdmitPathComponents(count int) error {
	err := budget.PhysicalTraversalBudget.AdmitPathComponents(count)
	budget.refused = budget.refused || err != nil
	return err
}

// SelectedConfigObservation ties plugin correlation to the namespace used for
// the config read, without granting authority to install or remove a plugin.
type SelectedConfigObservation struct {
	home   pathauthority.Reference
	config observeconfig.Observation
}

func (observation SelectedConfigObservation) Home() pathauthority.Reference {
	return observation.home
}

func (observation SelectedConfigObservation) ConfigPath() string {
	return (HostPaths{home: observation.home.Locator()}).ConfigPath()
}

func (observation SelectedConfigObservation) Correlate(key relationobserve.CorrelationKey) (relationobserve.CorrelationResult, error) {
	return CorrelateConfig(key, observation.config)
}

func ObserveSelectedConfig(
	ctx context.Context,
	paths daempaths.Paths,
	budget rootedpath.PhysicalTraversalBudget,
	read func(context.Context, string, int64) ([]byte, bool, error),
) (SelectedConfigObservation, error) {
	home, err := ObserveHome(ctx, paths, budget)
	if err != nil {
		return SelectedConfigObservation{}, err
	}
	return home.ObserveConfig(ctx, read)
}

// ObserveConfig reads the plugin configuration at this observed namespace.
func (home HomeObservation) ObserveConfig(
	ctx context.Context,
	read func(context.Context, string, int64) ([]byte, bool, error),
) (SelectedConfigObservation, error) {
	if ctx == nil || home.reference.IsZero() {
		return SelectedConfigObservation{}, fmt.Errorf("Codex config observation requires context and an observed home")
	}
	if err := ctx.Err(); err != nil {
		return SelectedConfigObservation{}, err
	}

	var err error
	result := SelectedConfigObservation{home: home.Reference()}
	if home.Exists() {
		result.config, err = ObserveConfigFileWithReader(ctx, result.ConfigPath(), read)
	} else {
		result.config, err = configObservation(result.ConfigPath(), false, observeconfig.EntrySetNotDeclared, nil)
	}
	if cancellation := ctx.Err(); cancellation != nil {
		return SelectedConfigObservation{}, cancellation
	}
	if err != nil {
		return SelectedConfigObservation{}, InventoryUnavailable{cause: err}
	}
	return result, nil
}

// HomeObservation distinguishes an existing home from a prospective default
// at the same physical location. It is evidence, not a permission to launch.
type HomeObservation struct {
	reference pathauthority.Reference
	exists    bool
}

func (home HomeObservation) Reference() pathauthority.Reference { return home.reference }
func (home HomeObservation) Exists() bool                       { return home.exists }

// ObserveHome resolves the operation's captured home selector without creating it.
func ObserveHome(ctx context.Context, paths daempaths.Paths, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	return observeSelectedHome(ctx, paths, false, budget)
}

// ObserveOrdinaryOutputHome permits a prospective configured namespace for
// ordinary output creation. This does not qualify a Codex invocation.
func ObserveOrdinaryOutputHome(ctx context.Context, paths daempaths.Paths, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	return observeSelectedHome(ctx, paths, true, budget)
}

func observeSelectedHome(ctx context.Context, paths daempaths.Paths, allowMissing bool, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	if ctx == nil {
		return HomeObservation{}, fmt.Errorf("Codex config observation requires context")
	}
	if err := ctx.Err(); err != nil {
		return HomeObservation{}, err
	}
	selected, err := codexhostpath.SelectedHome(paths)
	if err != nil {
		return HomeObservation{}, InventoryUnavailable{cause: err}
	}
	return observeHomeAt(ctx, selected, allowMissing || !selected.Configured(), budget)
}

// ObserveHomeAt qualifies a previously selected locator, including an
// explicitly supplied original home for metadata attachment.
func ObserveHomeAt(ctx context.Context, selected codexhostpath.Home, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	return observeHomeAt(ctx, selected, !selected.Configured(), budget)
}

func observeHomeAt(ctx context.Context, selected codexhostpath.Home, allowMissing bool, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	if ctx == nil || selected.Locator() == "" {
		return HomeObservation{}, fmt.Errorf("Codex home observation requires context and a selected location")
	}
	if err := ctx.Err(); err != nil {
		return HomeObservation{}, err
	}
	if budget == nil {
		return HomeObservation{}, fmt.Errorf("Codex config observation requires a path budget")
	}
	admission := inventoryPathBudget{PhysicalTraversalBudget: budget}
	pathFailure := func(err error) error {
		if admission.refused {
			return err
		}
		return InventoryUnavailable{cause: err}
	}

	const depth = physicalwork.MaximumPhysicalPathDepth
	resolved, err := rootedpath.ResolveRootSelectorBounded(selected.Locator(), depth, &admission)
	if err != nil {
		return HomeObservation{}, pathFailure(fmt.Errorf("resolve %s Codex home: %w", selected.Source(), err))
	}
	observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(resolved, depth, &admission)
	if err != nil {
		return HomeObservation{}, pathFailure(fmt.Errorf("observe Codex home namespace %q: %w", resolved, err))
	}
	home, exact := observed.Reference()
	if !exact {
		if _, provisional := observed.Provisional(); allowMissing && provisional {
			return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("Codex home %q is not yet qualified; create the directory and retry", resolved)}
		}
		return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("Codex home %q has no exact namespace", resolved)}
	}

	info, err := os.Lstat(home.Locator())
	switch {
	case err == nil:
		if !info.IsDir() {
			return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("%s Codex home %q is not a directory", selected.Source(), home.Locator())}
		}
		return HomeObservation{reference: home, exists: true}, ctx.Err()
	case allowMissing && errors.Is(err, os.ErrNotExist):
		return HomeObservation{reference: home}, ctx.Err()
	default:
		return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("inspect %s Codex home: %w", selected.Source(), err)}
	}
}
