package codexplugin

import (
	"context"
	"errors"
	"fmt"

	observeconfig "github.com/isty2e/daem/internal/assurance/observe/config"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// InventoryUnavailable means that Codex inventory could not establish a
// relation fact. It is separate from an enclosing operation's failure.
type InventoryUnavailable struct{ cause error }

func (failure InventoryUnavailable) Error() string { return failure.cause.Error() }
func (failure InventoryUnavailable) Unwrap() error { return failure.cause }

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
type HomeObservation struct{ physicalhostpath.CodexHome }

func (home HomeObservation) ConfigPath() string {
	return (HostPaths{home: home.Reference().Locator()}).ConfigPath()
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

func ObserveHomeAt(ctx context.Context, selected codexhostpath.Home, budget rootedpath.PhysicalTraversalBudget) (HomeObservation, error) {
	home, err := physicalhostpath.ObserveCodexHostHome(ctx, selected, budget)
	var unavailable physicalhostpath.CodexHomeUnavailable
	if errors.As(err, &unavailable) {
		return HomeObservation{}, InventoryUnavailable{cause: err}
	}
	return HomeObservation{home}, err
}
