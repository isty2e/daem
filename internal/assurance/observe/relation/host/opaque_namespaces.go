package relationhost

import (
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/observe/antigravityplugin"
	"github.com/isty2e/daem/internal/assurance/observe/claudeplugin"
	"github.com/isty2e/daem/internal/assurance/observe/opencodeplugin"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	daempaths "github.com/isty2e/daem/internal/paths"
	routeprofile "github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
)

func (profile NativeSettingsProfile) ExclusionPaths(paths daempaths.Paths) ([]relationobserve.AuthorityPath, error) {
	selected, scope := profile.key.Target(), profile.key.Scope()
	var result []relationobserve.AuthorityPath
	add := func(path string, scope target.Scope) error {
		value, err := relationobserve.NewAuthorityPath(path, selected, scope)
		if err != nil {
			return err
		}
		result = append(result, value)
		return nil
	}
	switch profile.write {
	case routeprofile.PluginCandidateFiles:
		candidates, err := opencodeplugin.OrderAuthorityPaths(opencodeplugin.InventoryInput{ManifestRoot: paths.ManifestRoot, Scope: scope})
		if err != nil {
			return nil, err
		}
		for _, path := range candidates {
			if err := add(path, scope); err != nil {
				return nil, err
			}
		}
	case routeprofile.InstalledPluginRoots:
		roots, err := claudeplugin.InstalledPluginRoots(claudeplugin.InstalledInventoryInput{WorkDir: paths.ManifestRoot, ProjectRoot: paths.ManifestRoot})
		if err != nil {
			return nil, err
		}
		for _, root := range roots {
			if err := add(root, target.ScopeGlobal); err != nil {
				return nil, err
			}
		}
		if scope == target.ScopeProject {
			if err := add(filepath.Join(paths.ManifestRoot, ".claude"), scope); err != nil {
				return nil, err
			}
		}
	case routeprofile.ImportedPluginStore:
		if scope != target.ScopeGlobal {
			return nil, fmt.Errorf("Antigravity plugin namespace requires global scope")
		}
		config, err := antigravityplugin.ResolveHostPaths()
		if err != nil {
			return nil, err
		}
		if err := add(filepath.Dir(config.ImportManifestPath()), scope); err != nil {
			return nil, err
		}
		if err := add(config.PluginStorePath(), scope); err != nil {
			return nil, err
		}
	case routeprofile.PluginRegistration, routeprofile.MarketplaceRegistration, routeprofile.PackageInSelectedScope, routeprofile.PackagesInBothScopes:
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown settings write contract")
	}
	return result, nil
}
