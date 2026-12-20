// Package codexhostpath resolves Codex's host-selected physical output root.
package codexhostpath

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// HomeEnvironmentVariable selects a configured Codex home locator.
const HomeEnvironmentVariable = daempaths.CodexHomeEnvironmentVariable

// Home is a selected lookup location. It does not prove a physical identity
// or grant filesystem or plugin authority.
type Home struct {
	locator string
	source  string
}

func (home Home) Locator() string  { return home.locator }
func (home Home) Configured() bool { return home.source != "" }

func (home Home) Source() string {
	if home.Configured() {
		return home.source
	}
	return "default location"
}

// SelectHome uses literal path spelling. In particular, a component followed
// by ".." must survive until the filesystem boundary resolves any symlink.
func SelectHome(workDir, userHome, configured string) (Home, error) {
	if workDir != "" {
		if err := validateWorkDir(workDir); err != nil {
			return Home{}, err
		}
	}

	if configured == "" {
		if !filepath.IsAbs(userHome) || strings.ContainsRune(userHome, '\x00') {
			return Home{}, fmt.Errorf("Codex default home requires an absolute user home without a NUL byte")
		}
		return Home{locator: filepath.Join(userHome, ".codex")}, nil
	}
	if strings.ContainsRune(configured, '\x00') {
		return Home{}, fmt.Errorf("Codex home locator must not contain a NUL byte")
	}
	if !filepath.IsAbs(configured) {
		if err := validateWorkDir(workDir); err != nil {
			return Home{}, err
		}
		configured = workDir + string(filepath.Separator) + configured
	}
	return Home{locator: configured, source: HomeEnvironmentVariable}, nil
}

// SelectOriginalHome interprets an explicit locator independently of the
// operation's usual global home selection.
func SelectOriginalHome(workDir, original string) (Home, error) {
	if original == "" {
		return Home{}, fmt.Errorf("the original Codex home is required")
	}
	home, err := SelectHome(workDir, "", original)
	if err != nil {
		return Home{}, err
	}
	home.source = "explicit original"
	return home, nil
}

// CaptureHome selects the ambient home for standalone host discovery.
func CaptureHome(workDir string) (Home, error) {
	configured := os.Getenv(HomeEnvironmentVariable)
	if configured != "" {
		if workDir == "" && !filepath.IsAbs(configured) {
			var err error
			workDir, err = os.Getwd()
			if err != nil {
				return Home{}, fmt.Errorf("resolve Codex config working directory: %w", err)
			}
		}
		return SelectHome(workDir, "", configured)
	}

	userHome, err := os.UserHomeDir()
	if err != nil {
		return Home{}, fmt.Errorf("resolve Codex config home: %w", err)
	}
	return SelectHome(workDir, userHome, "")
}

// SelectedHome reads only the operation's captured inputs.
func SelectedHome(paths daempaths.Paths) (Home, error) {
	if override := paths.CodexHomeOverride(); override != "" {
		if override == "~" || strings.HasPrefix(override, "~/") {
			userHome, err := paths.UserHomeDir()
			if err != nil {
				return Home{}, err
			}
			if !filepath.IsAbs(userHome) {
				return Home{}, fmt.Errorf("Codex manifest home with ~ requires an absolute user home")
			}
			if override == "~" {
				override = userHome
			} else {
				override = userHome + string(filepath.Separator) + override[2:]
			}
		}
		home, err := SelectHome(paths.ManifestRoot, "", override)
		if err != nil {
			return Home{}, err
		}
		home.source = "manifest codex_home"
		return home, nil
	}
	configured := paths.CodexHomeEnvironment()
	if configured != "" {
		return SelectHome(paths.ManifestRoot, "", configured)
	}

	userHome, err := paths.UserHomeDir()
	if err != nil {
		return Home{}, err
	}
	return SelectHome(paths.ManifestRoot, userHome, "")
}

// ManagedCoordinate returns the forward Codex coordinate of a built-in
// global output. The original destination remains the lock and State key.
func ManagedCoordinate(destination output.Destination) (output.Destination, bool) {
	if destination.OrdinaryHome() != output.RootCodexHome {
		return destination, false
	}
	child := strings.TrimPrefix(destination.RelativePath(), ".codex/")
	coordinate, _ := output.NewDestination(output.RootCodexHome, child)
	return coordinate, true
}

// DestinationOverride maps only Codex-home destinations to Codex's selected
// physical root; other root roles continue through their owning policies.
func DestinationOverride(selectHome func() (Home, error), resolveRoot func(string) (string, error)) hostpath.DestinationOverrideResolver {
	return func(destination output.Destination) (string, bool, error) {
		if destination.RootRole() != output.RootCodexHome {
			return "", false, nil
		}
		home, err := selectHome()
		if err != nil {
			return "", true, fmt.Errorf("%w: %w", hostpath.ErrSelectedRoot, err)
		}
		root := home.Locator()
		for component := range strings.SplitSeq(filepath.ToSlash(root), "/") {
			if component != ".." {
				continue
			}
			if resolveRoot == nil {
				return "", true, fmt.Errorf("Codex home with parent components requires physical root resolution")
			}
			root, err = resolveRoot(root)
			if err != nil {
				return "", true, fmt.Errorf("resolve Codex home before expanding the destination: %w", err)
			}
			break
		}
		return filepath.Join(root, filepath.FromSlash(destination.RelativePath())), true, nil
	}
}

func validateWorkDir(workDir string) error {
	if strings.ContainsRune(workDir, '\x00') {
		return fmt.Errorf("Codex config working directory must not contain a NUL byte")
	}
	if !filepath.IsAbs(workDir) {
		return fmt.Errorf("Codex config working directory must be an absolute path")
	}
	return nil
}
