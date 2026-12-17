package generate

import (
	"sort"

	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/backend/localfs"
)

// ConsumedLocalPaths returns the deterministic local filesystem inputs read by
// Build.
func ConsumedLocalPaths(input Input) ([]string, error) {
	var sources []source.Source
	if discovery := input.Discovery; discovery != nil && discovery.Update != nil {
		if discovery.Previous != nil && discovery.Previous.Version == lock.CurrentVersion {
			return nil, nil
		}
		for _, config := range input.Environment.ManagedAgentConfigs() {
			if config.Ownership() == agentconfig.OwnershipKeys {
				sources = append(sources, config.Source())
			}
		}
	} else {
		sources = input.Environment.EntityArtifactSources()
		for _, set := range input.Environment.SkillSets() {
			sources = append(sources, set.Source())
		}
	}
	return LocalInputPaths(input.Paths.ManifestRoot, sources)
}

// LocalInputPaths maps exactly the sources a build will read to authority paths.
func LocalInputPaths(root string, sources []source.Source) ([]string, error) {
	resolver, err := localfs.NewResolver(root)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]struct{})
	for _, spec := range sources {
		if spec.Kind() != source.SourceKindLocal {
			continue
		}
		path, err := resolver.LocalInputAuthorityPath(spec)
		if err != nil {
			return nil, err
		}
		paths[path] = struct{}{}
	}
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}
	sort.Strings(result)
	return result, nil
}
