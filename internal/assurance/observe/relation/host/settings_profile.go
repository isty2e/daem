package relationhost

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/assurance/observe/pipackage"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	routeprofile "github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

type NativeSettingsProfile struct {
	key       desiredextension.CarrierKey
	write     routeprofile.SettingsWrite
	actuation lock.ActuationKind
}

func NativeSettingsProfileFor(key desiredextension.CarrierKey, operation lock.OperationKind) (NativeSettingsProfile, error) {
	write, actuation, err := lock.DelegatedSettings(key, operation)
	if err != nil {
		return NativeSettingsProfile{}, err
	}
	return NativeSettingsProfile{key: key, write: write, actuation: actuation}, nil
}

func (profile NativeSettingsProfile) RequireActuation(actual lock.ActuationKind) error {
	if profile.actuation == "" || profile.actuation != actual {
		return fmt.Errorf("native settings profile does not admit the actual operation actuation")
	}
	return nil
}

// SettingsBinding pins the private namespaces and each permitted rewrite
// to the same resolved files used for the lease and the refresh fence.
type SettingsBinding struct {
	actuation  lock.ActuationKind
	private    []relationobserve.AuthorityPath
	candidates []rewriteCandidate
}

type rewriteCandidate struct {
	address       aggregate.DocumentAddress
	path          relationobserve.AuthorityPath
	perAlias      bool
	comparisonErr error
	preserve      func(context.Context, configdocument.Document, configdocument.Document) (bool, error)
}

func (b SettingsBinding) PrivatePaths() []relationobserve.AuthorityPath {
	return slices.Clone(b.private)
}

func (b SettingsBinding) RewritePaths() []relationobserve.AuthorityPath {
	var paths []relationobserve.AuthorityPath
	for _, row := range b.candidates {
		paths = append(paths, row.path)
	}
	return paths
}

func (b SettingsBinding) FencePaths() []relationobserve.AuthorityPath {
	return slices.Concat(b.private, b.RewritePaths())
}

func (profile NativeSettingsProfile) Resolve(paths daempaths.Paths, budget rootedpath.PhysicalTraversalBudget) (SettingsBinding, error) {
	private, err := profile.ExclusionPaths(paths)
	if err != nil {
		return SettingsBinding{}, err
	}
	bound := SettingsBinding{actuation: profile.actuation, private: private}
	resolve := func(address aggregate.DocumentAddress) (relationobserve.AuthorityPath, error) {
		path, err := physicalhostpath.NewResolver(paths).Resolve(address.AggregateRoot(), budget)
		if err != nil {
			return relationobserve.AuthorityPath{}, err
		}
		return relationobserve.NewAuthorityPath(path, address.Target(), address.Scope())
	}
	key := profile.key
	switch profile.write {
	case routeprofile.PackageInSelectedScope, routeprofile.PackagesInBothScopes:
		// The registry fence also covers refresh without managed settings.
		// Only comparing a selected package file needs a local source base.
		home, sourceErr := paths.UserHomeDir()
		var source string
		if sourceErr == nil {
			source, sourceErr = packageSource(key, paths.ManifestRoot, home)
		}
		scopes := []target.Scope{key.Scope()}
		both := profile.write == routeprofile.PackagesInBothScopes
		if both {
			scopes = []target.Scope{target.ScopeProject, target.ScopeGlobal}
		}
		for _, scope := range scopes {
			address, err := pipackage.SettingsDocumentAddress(scope)
			if err != nil {
				return SettingsBinding{}, err
			}
			path, err := resolve(address)
			if err != nil {
				return SettingsBinding{}, err
			}
			row := rewriteCandidate{address: address, path: path, perAlias: both, comparisonErr: sourceErr}
			if sourceErr == nil {
				base, err := extensiontopology.NewLocalSourceContext(filepath.Dir(path.Path()), home)
				row.comparisonErr = err
				row.preserve = func(ctx context.Context, before, after configdocument.Document) (bool, error) {
					return pipackage.PreservesOutsidePackageRewrite(ctx, before, after, source, scope, base)
				}
			}
			bound.candidates = append(bound.candidates, row)
		}
	case routeprofile.PluginRegistration, routeprofile.MarketplaceRegistration:
		address, err := codexplugin.ConfigDocumentAddress()
		if err != nil {
			return SettingsBinding{}, err
		}
		path, err := resolve(address)
		if err != nil {
			return SettingsBinding{}, err
		}
		compare := codexplugin.PreservesOutsidePluginRewrite
		if profile.write == routeprofile.MarketplaceRegistration {
			compare = codexplugin.PreservesOutsideMarketplaceRewrite
		}
		preserve := func(ctx context.Context, before, after configdocument.Document) (bool, error) {
			return compare(ctx, before, after, key.Source())
		}
		bound.candidates = append(bound.candidates, rewriteCandidate{address: address, path: path, preserve: preserve})
	}
	return bound, nil
}

func packageSource(key desiredextension.CarrierKey, root, home string) (string, error) {
	source, err := extensiontopology.InterpretCarrierSource(key)
	if err != nil {
		return "", err
	}
	if source.Class() != extensiontopology.CarrierSourceLocal {
		return key.Source().Ref(), nil
	}
	base, err := extensiontopology.NewLocalSourceContext(root, home)
	if err != nil {
		return "", err
	}
	absolute, err := source.ResolveLocal(base)
	if err != nil {
		return "", err
	}
	return absolute.Path(), nil
}

type settingsRewrite struct {
	aliases  []aggregate.DocumentAddress
	preserve func(context.Context, configdocument.Document, configdocument.Document) (bool, error)
}

// NativeSettingsRewrites carries only host-selected exceptions. Its zero value
// preserves the complete document; it does not admit an invocation.
type NativeSettingsRewrites struct{ rows []settingsRewrite }

func (rewrites NativeSettingsRewrites) PreservesOutside(ctx context.Context, address aggregate.DocumentAddress, before, after configdocument.Document) (bool, error) {
	for _, row := range rewrites.rows {
		if slices.Contains(row.aliases, address) {
			return row.preserve(ctx, before, after)
		}
	}
	return before.PreservesOutside(ctx, after, nil, nil)
}

// BindInvocationRewrites joins this observation's aliases, not the alias
// groups from a previous assessment. When each scope can be rewritten, its
// relative package sources must be interpreted against its own settings file.
func (b SettingsBinding) BindInvocationRewrites(groups [][]aggregate.DocumentAddress) (NativeSettingsRewrites, error) {
	if b.actuation != lock.ActuationDelegatedHostRoute {
		return NativeSettingsRewrites{}, fmt.Errorf("settings binding does not admit a host command")
	}
	var result NativeSettingsRewrites
	for _, candidate := range b.candidates {
		for _, aliases := range groups {
			if !slices.Contains(aliases, candidate.address) {
				continue
			}
			if candidate.comparisonErr != nil {
				return NativeSettingsRewrites{}, candidate.comparisonErr
			}
			if candidate.perAlias {
				aliases = []aggregate.DocumentAddress{candidate.address}
			}
			result.rows = append(result.rows, settingsRewrite{aliases: slices.Clone(aliases), preserve: candidate.preserve})
			break
		}
	}
	return result, nil
}
