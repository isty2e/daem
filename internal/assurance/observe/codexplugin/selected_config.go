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

func (observation SelectedConfigObservation) Correlate(key relationobserve.CorrelationKey) (relationobserve.CorrelationResult, error) {
	result, err := CorrelateConfig(key, observation.config)
	if err != nil {
		return relationobserve.CorrelationResult{}, err
	}
	return result.InNamespace(observation.home)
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
	return home.ReadConfig(ctx, read)
}

// HomeObservation distinguishes an existing home from a prospective default
// at the same physical location. It is evidence, not a permission to launch.
type HomeObservation struct {
	reference pathauthority.Reference
	exists    bool
}

func (home HomeObservation) Reference() pathauthority.Reference { return home.reference }
func (home HomeObservation) Exists() bool                       { return home.exists }

func (home HomeObservation) ConfigPath() string {
	return (HostPaths{home: home.reference.Locator()}).ConfigPath()
}

func (home HomeObservation) ReadConfig(
	ctx context.Context,
	read func(context.Context, string, int64) ([]byte, bool, error),
) (SelectedConfigObservation, error) {
	if ctx == nil || home.Reference().IsZero() {
		return SelectedConfigObservation{}, fmt.Errorf("Codex config requires a context and observed namespace")
	}
	result := SelectedConfigObservation{home: home.Reference()}
	var err error
	if home.Exists() {
		result.config, err = ObserveConfigFileWithReader(ctx, home.ConfigPath(), read)
	} else {
		result.config, err = configObservation(home.ConfigPath(), false, observeconfig.EntrySetNotDeclared, nil)
	}
	if cancellation := ctx.Err(); cancellation != nil {
		return SelectedConfigObservation{}, cancellation
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return SelectedConfigObservation{}, err
		}
		return SelectedConfigObservation{}, InventoryUnavailable{cause: err}
	}
	return result, nil
}

// ObserveHome resolves the operation's captured home selector without creating it.
func ObserveHome(ctx context.Context, paths daempaths.Paths, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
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
	return ObserveHomeAt(ctx, selected, budget)
}

// ObserveHomeAt qualifies a previously selected locator, including an
// explicitly supplied original home for metadata attachment.
func ObserveHomeAt(ctx context.Context, selected codexhostpath.Home, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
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
		return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("Codex home %q has no exact namespace", resolved)}
	}

	info, err := os.Lstat(home.Locator())
	switch {
	case err == nil:
		if !info.IsDir() {
			return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("%s Codex home %q is not a directory", selected.Source(), home.Locator())}
		}
		return HomeObservation{reference: home, exists: true}, ctx.Err()
	case !selected.Configured() && errors.Is(err, os.ErrNotExist):
		return HomeObservation{reference: home}, ctx.Err()
	default:
		return HomeObservation{}, InventoryUnavailable{cause: fmt.Errorf("inspect %s Codex home: %w", selected.Source(), err)}
	}
}
