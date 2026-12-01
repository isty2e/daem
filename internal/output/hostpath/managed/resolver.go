// Package managed composes host-specific physical-root policies into the
// generic managed-output destination resolver.
package managed

import (
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// Resolver returns the operation's managed-output destination resolver.
func Resolver(paths daempaths.Paths, resolveRoot func(string) (string, error)) hostpath.Resolver {
	piOverride := pihostpath.DestinationOverride(paths.ManifestRoot)
	codexOverride := codexhostpath.DestinationOverride(func() (codexhostpath.Home, error) {
		return codexhostpath.SelectedHome(paths)
	}, resolveRoot)
	return hostpath.NewResolverWithManagedDataRoot(
		paths.ManifestRoot,
		paths.DataDir,
	).WithDestinationOverride(func(destination output.Destination) (string, bool, error) {
		if settings := paths.ClaudeHookSettings; settings != "" && destination.String() == aggregate.ClaudeGlobalHookConfigPath {
			return settings, true, nil
		}
		path, matched, err := piOverride(destination)
		if err != nil || matched {
			return path, matched, err
		}
		if !paths.UsesLegacyCodexOutputs() {
			destination, _ = codexhostpath.ManagedCoordinate(destination)
		}
		return codexOverride(destination)
	})
}
