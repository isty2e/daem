package qualification

import (
	"context"
	"fmt"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
)

func LoadNamespaces(journal journalrecord.Native, ctx context.Context, options ReadOptions, roots journalnamespace.Roots) ([]journalnamespace.DocumentNamespace, error) {
	documents, err := journal.Documents()
	if err != nil {
		return nil, err
	}
	indexes := make([]int, len(documents))
	for index := range indexes {
		indexes[index] = index
	}
	return loadDemandedNamespaces(journal, ctx, options, roots, RecoveryRootDemand{count: len(documents), live: indexes, valid: true})
}

func loadDemandedNamespaces(journal journalrecord.Native, ctx context.Context, options ReadOptions, roots journalnamespace.Roots, demand RecoveryRootDemand) ([]journalnamespace.DocumentNamespace, error) {
	if ctx == nil || options.Filesystem == nil || options.Budget == nil {
		return nil, fmt.Errorf("qualified document read context, filesystem and shared budget are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	expected, err := options.Rules.index()
	if err != nil {
		return nil, err
	}
	grants, err := roots.Qualify(ctx, options.Budget)
	if err != nil {
		return nil, err
	}
	manifest, present := grants.Manifest()
	manifestReference, err := journal.ManifestRootReference()
	if err != nil {
		return nil, err
	}
	if !present || manifest.RootReference() != manifestReference || !journal.MatchesManifestRoot(manifest.Provenance()) {
		return nil, fmt.Errorf("native journal manifest root does not match the selected live root")
	}
	namespaces := make([]journalnamespace.DocumentNamespace, 0, len(demand.live))
	for _, index := range demand.live {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := journal.DocumentAt(index)
		if err != nil {
			return nil, err
		}
		recordedAliases := demand.aliases(record)
		if len(recordedAliases) == 0 {
			return nil, fmt.Errorf("live document requires a current selector witness")
		}
		aliases := make([]journaldocument.AliasRoute, 0, len(recordedAliases))
		for _, alias := range recordedAliases {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			address, err := alias.Address()
			if err != nil {
				return nil, err
			}
			binding, _ := alias.Binding()
			route, err := journaldocument.NewAliasRoute(address, binding)
			if err != nil {
				return nil, err
			}
			aliases = append(aliases, route)
		}
		pin, err := record.WriterPin()
		if err != nil {
			return nil, err
		}
		if reference, bound := pin.RootReference(); demand.afterOnly && bound && configuration.NativeRootIsOwnedPoint(reference) {
			for _, alias := range recordedAliases {
				binding, bound := alias.Binding()
				if !bound || configuration.NativeRootIsOwnedPoint(binding.RootReference()) {
					continue
				}
				pin, err = alias.WriterPin()
				if err != nil {
					return nil, err
				}
				break
			}
		}
		namespace, err := journalnamespace.Reobserve(ctx, aliases, roots, options.Protection, options.Filesystem, options.Budget, pin)
		if err != nil {
			return nil, err
		}
		writerPath, err := namespace.WriterPath()
		if err != nil {
			return nil, err
		}
		if err := record.RequireWriterSpelling(writerPath); err != nil {
			return nil, err
		}
		if err := record.RequireCapturedNamespace(namespace.Observation()); err != nil {
			return nil, err
		}
		if err := record.RequireRetainedNamespace(ctx, namespace.Observation()); err != nil {
			return nil, err
		}
		currentAliases := make(map[journaldocument.AliasRoute]journalnamespace.Alias, len(aliases))
		for _, alias := range namespace.Aliases() {
			currentAliases[alias.Route()] = alias
		}
		for i, alias := range recordedAliases {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			current, present := currentAliases[aliases[i]]
			if !present || !alias.MatchesRoot(current.Root().Provenance()) {
				return nil, fmt.Errorf("native document alias root incarnation changed")
			}
			if err := alias.RequireObservations(current.Observation()); err != nil {
				return nil, err
			}
		}
		removal, present, err := record.Removal()
		if err != nil {
			return nil, err
		}
		if present {
			observed, err := namespace.ObserveRemovalNamespace(ctx, removal.Namespace(), options.Budget)
			if err != nil {
				return nil, err
			}
			if observed.Status() != recovery.RemovalNamespaceMatched {
				return nil, fmt.Errorf("native document removal namespace no longer matches its writer")
			}
		}
		if options.Rules.mode == forwardNamespaceRules {
			original, present := expected[aliases[0].Address()]
			if !present {
				return nil, fmt.Errorf("native forward document has no original rule observation")
			}
			compare := namespace.RequirePhysicalRules
			if record.RemovesFile() {
				compare = namespace.RequireRemovedDocumentRules
			}
			if err := compare(original); err != nil {
				return nil, err
			}
		}
		namespaces = append(namespaces, namespace)
	}
	protected := []pathauthority.Exact{journal.Owner().StatefileAuthority()}
	if options.Artifacts != nil {
		artifacts, err := options.Artifacts.AuthorityBounded(options.Budget)
		if err != nil {
			return nil, err
		}
		observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(artifacts.PhysicalRoot(), physicalwork.MaximumPhysicalPathDepth, options.Budget)
		if err != nil {
			return nil, err
		}
		exact, present := observed.Exact()
		if !present {
			return nil, fmt.Errorf("native recovery artifacts require exact path authority")
		}
		protected = append(protected, exact)
	}
	entries, err := journal.RecordedEntries()
	if err != nil {
		return nil, err
	}
	if err := QualifyWriterPartition(ctx, entries, namespaces, manifest, options.OrdinaryCapabilities, options.Budget, protected); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return namespaces, nil
}
