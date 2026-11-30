package nativeconfig

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
)

// RequireCodexHome reobserves the operation's selected physical namespace.
// It never derives authority from a Locator string alone.
func RequireCodexHome(ctx context.Context, paths daempaths.Paths, expected pathauthority.Reference) (codexplugin.HomeObservation, error) {
	if err := expected.Validate(); err != nil {
		return codexplugin.HomeObservation{}, fmt.Errorf("recorded Codex home is required: %w", err)
	}
	home, err := codexplugin.ObserveHome(ctx, paths, physicalwork.NewPathBudget())
	if err != nil {
		return codexplugin.HomeObservation{}, err
	}
	if !expected.Identity().Equal(home.Reference().Identity()) {
		return codexplugin.HomeObservation{}, fmt.Errorf("selected Codex home %q does not match the qualified home %q", home.Reference().Locator(), expected.Locator())
	}
	return home, nil
}

// BindCodexHome qualifies the selected home at invocation, overriding only the
// child's environment. A prospective default must remain a host default:
// Codex requires nonempty CODEX_HOME to point to an existing directory.
func BindCodexHome(executor subprocess.CommandExecutor, paths daempaths.Paths, expected pathauthority.Reference) subprocess.CommandExecutor {
	return executor.WithEnvironmentBinding(func(ctx context.Context, env subprocess.ChildEnvironmentSnapshot) (subprocess.ChildEnvironmentSnapshot, error) {
		home, err := RequireCodexHome(ctx, paths, expected)
		if err != nil {
			return subprocess.ChildEnvironmentSnapshot{}, err
		}
		if home.Exists() {
			return env.WithVariable(daempaths.CodexHomeEnvironmentVariable, home.Reference().Locator()), nil
		}
		userHome, err := paths.UserHomeDir()
		if err != nil {
			return subprocess.ChildEnvironmentSnapshot{}, err
		}
		return env.WithoutVariable(daempaths.CodexHomeEnvironmentVariable).WithVariable("HOME", userHome), nil
	})
}
