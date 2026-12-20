package nativeconfig

import (
	"context"
	"errors"
	"fmt"

	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

// HostDocuments includes all documents that can conflict with a host
// operation, even when an unreadable one cannot be a publication target.
type HostDocuments struct {
	all, whole []mutation.DirectoryEntryAuthorityObservation
	groups     [][]aggregate.DocumentAddress
}

func ProtectedDocuments(preservation setting.Preservation, evidence []journalobservation.ApprovalEvidence, unavailable []*journalnamespace.UnavailableDocument) HostDocuments {
	var protected HostDocuments
	for _, group := range evidence {
		protected.groups = append(protected.groups, group.Aliases)
		protected.all = append(protected.all, group.Authority)
		if preservation.Whole(group.Aliases) {
			protected.whole = append(protected.whole, group.Authority)
		}
	}
	for _, document := range unavailable {
		protected.all = append(protected.all, document.Observation())
	}
	return protected
}

var ErrWholeRewriteOverlap = errors.New("host rewrite overlaps a whole-file obligation")

func (d HostDocuments) RequireSeparate(ctx context.Context, paths []relationobserve.AuthorityPath, budget rootedpath.PhysicalTraversalBudget) error {
	if len(d.all) == 0 || len(paths) == 0 {
		return nil
	}
	return RequireDisjointOpaqueNamespaces(ctx, d.all, paths, budget)
}

func (d HostDocuments) CheckHost(ctx context.Context, binding relationhost.SettingsBinding, budget rootedpath.PhysicalTraversalBudget) error {
	if err := d.RequireSeparate(ctx, binding.PrivatePaths(), budget); err != nil {
		return err
	}
	rewrite := binding.RewritePaths()
	if len(d.whole) == 0 || len(rewrite) == 0 {
		return nil
	}
	err := RequireDisjointOpaqueNamespaces(ctx, d.whole, rewrite, budget)
	if errors.Is(err, ErrOpaqueNamespaceOverlap) {
		return errors.Join(ErrWholeRewriteOverlap, err)
	}
	return err
}

func (d HostDocuments) BindRewrites(binding relationhost.SettingsBinding) (relationhost.NativeSettingsRewrites, error) {
	return binding.BindInvocationRewrites(d.groups)
}

var ErrOpaqueNamespaceOverlap = errors.New("opaque plugin namespace overlaps selected settings without an admitted rewrite contract")

// RequireDisjointOpaqueNamespaces rejects unresolved cross-owner rewrites before
// effects. It retains provisional exclusion and supplies no write authority.
func RequireDisjointOpaqueNamespaces(ctx context.Context, native []mutation.DirectoryEntryAuthorityObservation, paths []relationobserve.AuthorityPath, budget rootedpath.PhysicalTraversalBudget) error {
	if ctx == nil || budget == nil {
		return fmt.Errorf("opaque namespace comparison requires context and allocation")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, observed := range native {
		if err := observed.Validate(); err != nil {
			return err
		}
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		layout, err := rootedpath.CaptureReferentLayoutBounded(path.Path(), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return err
		}
		observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(layout.CanonicalPath(), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return err
		}
		host := opaqueComparisonNamespace(observed)
		for _, observed := range native {
			selected := opaqueComparisonNamespace(observed)
			if host.Contains(selected) || selected.Contains(host) {
				return ErrOpaqueNamespaceOverlap
			}
		}
	}
	return nil
}

func opaqueComparisonNamespace(observed mutation.DirectoryEntryAuthorityObservation) pathauthority.Exact {
	if exact, present := observed.Exact(); present {
		return exact
	}
	provisional, _ := observed.Provisional()
	return provisional.Namespace()
}
