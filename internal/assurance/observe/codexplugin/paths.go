package codexplugin

import (
	"fmt"
	"os"
	"path/filepath"

	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// HostPaths is the resolved Codex-owned config and plugin-cache boundary.
type HostPaths struct {
	home string
}

// ResolveHostPaths mirrors Codex's CODEX_HOME resolution contract.
func ResolveHostPaths() (HostPaths, error) {
	return ResolveHostPathsForWorkDir("")
}

// ResolveHostPathsForWorkDir binds the ambient selection for standalone discovery.
func ResolveHostPathsForWorkDir(workDir string) (HostPaths, error) {
	home, err := codexhostpath.CaptureHome(workDir)
	if err != nil {
		return HostPaths{}, err
	}
	return qualifyHostPaths(home)
}

// ResolveSelectedHostPaths qualifies the same home as the operation's outputs.
func ResolveSelectedHostPaths(paths daempaths.Paths) (HostPaths, error) {
	home, err := codexhostpath.SelectedHome(paths)
	if err != nil {
		return HostPaths{}, err
	}
	return qualifyHostPaths(home)
}

func qualifyHostPaths(home codexhostpath.Home) (HostPaths, error) {
	root := home.Locator()
	if !home.Configured() {
		return HostPaths{home: root}, nil
	}

	info, err := os.Stat(root)
	if err != nil {
		return HostPaths{}, fmt.Errorf("resolve %s home: %w", home.Source(), err)
	}
	if !info.IsDir() {
		return HostPaths{}, fmt.Errorf("%s home %q is not a directory", home.Source(), root)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return HostPaths{}, fmt.Errorf("canonicalize %s home: %w", home.Source(), err)
	}
	return HostPaths{home: filepath.Clean(resolved)}, nil
}

// ConfigPath returns the selected Codex config file.
func (paths HostPaths) ConfigPath() string {
	if paths.home == "" {
		return ""
	}
	return filepath.Join(paths.home, "config.toml")
}

// PluginCachePath returns the selected versioned plugin bundle cache root.
func (paths HostPaths) PluginCachePath(key desiredextension.CarrierKey) (string, error) {
	if paths.home == "" {
		return "", fmt.Errorf("Codex host paths are unresolved")
	}
	if err := key.Validate(); err != nil {
		return "", fmt.Errorf("Codex plugin cache identity: %w", err)
	}
	if key.Carrier() != desiredextension.CarrierCodexPlugin {
		return "", fmt.Errorf("Codex plugin cache does not support carrier %q", key.Carrier())
	}
	selector, ok := key.Source().MarketplaceSelector()
	if !ok {
		return "", fmt.Errorf("Codex plugin cache requires PLUGIN@MARKETPLACE source")
	}
	return filepath.Join(
		paths.home,
		"plugins",
		"cache",
		selector.Marketplace(),
		selector.Plugin(),
	), nil
}
