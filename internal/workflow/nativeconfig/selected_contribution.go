package nativeconfig

import (
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	nativehostpath "github.com/isty2e/daem/internal/output/hostpath/native"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
)

// ResolveSelectedContributionRoot selects one directory root. Claude Hook
// settings use installed state (or the historical literal-home selector),
// never a path supplied by a journal or a changed CLAUDE_CONFIG_DIR.
func ResolveSelectedContributionRoot(paths daempaths.Paths, installed durable.Snapshot, reference output.RootReference) (string, error) {
	locations, err := nativehostpath.CaptureLocationsForPaths(paths)
	if err != nil {
		return "", err
	}
	return resolveSelectedContributionRoot(paths, installed, reference, locations)
}

func resolveSelectedContributionRoot(paths daempaths.Paths, installed durable.Snapshot, reference output.RootReference, locations nativehostpath.Locations) (string, error) {
	if err := configuration.AdmitNativeAliasRootReference(reference); err != nil {
		return "", err
	}
	if reference.LocatorPolicy() == "claude-preferences-location-v1" {
		settings, err := InstalledClaudeHookSettings(paths, installed)
		if err != nil {
			return "", err
		}
		if settings.Path() != "" {
			return filepath.Dir(settings.Path()), nil
		}
	}
	location, err := locations.Resolve(reference)
	return location.Path(), err
}
