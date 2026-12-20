package ownership

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
)

// DocumentScope retains qualified comparison namespaces, not filesystem rights.
type DocumentScope struct {
	exact       []pathauthority.Exact
	missing     []pathauthority.Provisional
	initialized bool
}

func NewDocumentScope(exact []pathauthority.Exact, missing []pathauthority.Provisional) (DocumentScope, error) {
	for _, namespace := range exact {
		if err := namespace.Validate(); err != nil {
			return DocumentScope{}, err
		}
	}
	for _, namespace := range missing {
		if err := namespace.Validate(); err != nil {
			return DocumentScope{}, err
		}
	}
	exact = slices.Clone(exact)
	missing = slices.Clone(missing)
	slices.SortFunc(exact, pathauthority.Exact.Compare)
	slices.SortFunc(missing, compareMissingScope)
	return DocumentScope{
		exact: slices.Compact(exact), missing: slices.Compact(missing), initialized: true,
	}, nil
}

// Including adds checked locations without granting a right to write them.
func (scope DocumentScope) Including(placements ...Placement) (DocumentScope, error) {
	if !scope.initialized {
		return DocumentScope{}, fmt.Errorf("qualified document scope is required")
	}
	exact, missing := slices.Clip(scope.exact), slices.Clip(scope.missing)
	for _, placement := range placements {
		if address, ok := placement.ExactAddress(); ok {
			exact = append(exact, address.PathAuthority())
		} else if provisional, ok := placement.Provisional(); ok {
			missing = append(missing, provisional)
		} else {
			return DocumentScope{}, fmt.Errorf("missing physical placement for registry comparison")
		}
	}
	return NewDocumentScope(exact, missing)
}

func compareMissingScope(left, right pathauthority.Provisional) int {
	return cmp.Or(cmp.Compare(left.CandidateKey(), right.CandidateKey()), cmp.Compare(left.CandidateWitness(), right.CandidateWitness()), left.Namespace().Compare(right.Namespace()))
}

func (scope DocumentScope) Equal(other DocumentScope) bool {
	return scope.initialized && other.initialized && slices.Equal(scope.exact, other.exact) && slices.Equal(scope.missing, other.missing)
}

func (scope DocumentScope) contains(physical pathauthority.Exact) bool {
	_, intersects := scope.intersection(physical)
	return intersects
}

// Batch disjointness considers the candidates, not the enclosing protection
// namespace. An unresolved alias still counts as a possible overlap.
func (scope DocumentScope) couldOverlapPath(path pathauthority.Exact) bool {
	for _, exact := range scope.exact {
		if exact.MayOverlap(path) {
			return true
		}
	}
	for _, missing := range scope.missing {
		if missing.CouldOverlap(path) {
			return true
		}
	}
	return false
}

func (scope DocumentScope) couldOverlapDocument(other DocumentScope) bool {
	for _, exact := range other.exact {
		if scope.couldOverlapPath(exact) {
			return true
		}
	}
	for _, missing := range other.missing {
		for _, exact := range scope.exact {
			if missing.CouldOverlap(exact) {
				return true
			}
		}
		for _, candidate := range scope.missing {
			if missing.CouldOverlapProvisional(candidate) {
				return true
			}
		}
	}
	return false
}

// Positive retained-document identity is narrower than the protection envelope.
// Possible ancestor/sibling overlap cannot select metadata for removal.
func (scope DocumentScope) matchesRetainedDocument(physical pathauthority.Exact) bool {
	for _, namespace := range scope.exact {
		if namespace.Equal(physical) {
			return true
		}
	}
	for _, missing := range scope.missing {
		if missing.MatchesMissingExact(physical) {
			return true
		}
	}
	return false
}

// OwnClaims selects positive document identity, not possible protection overlap.
// Reserved facts are retained so a release constructor can refuse them.
func (scope DocumentScope) OwnClaims(registry Registry, owner stateauthority.Authority) ([]Claim, error) {
	if !scope.initialized || !registry.initialized {
		return nil, fmt.Errorf("own claim selection requires a qualified document scope and Registry")
	}
	if err := owner.Validate(); err != nil {
		return nil, err
	}
	var claims []Claim
	for _, claim := range registry.claims {
		if claim.Owner().Equal(owner) && scope.matchesRetainedDocument(claim.Address().PathAuthority()) {
			claims = append(claims, claim)
		}
	}
	return claims, nil
}

func (scope DocumentScope) intersection(physical pathauthority.Exact) (pathauthority.Exact, bool) {
	for _, namespace := range scope.exact {
		if protectionPathsOverlap(namespace, physical) {
			return namespace, true
		}
	}
	for _, namespace := range scope.missing {
		// Missing normalization-sensitive names retain namespace exclusion;
		// their candidate spelling cannot establish disjoint exact authority.
		if protectionPathsOverlap(namespace.Namespace(), physical) {
			return physical, true
		}
	}
	return pathauthority.Exact{}, false
}

// RequireWritable checks entire physical documents, regardless of key or owner.
func (scope DocumentScope) RequireWritable(registry Registry) error {
	if !scope.initialized || !registry.initialized {
		return fmt.Errorf("qualified document scope and Registry are required")
	}
	return scope.RequireProtectionClear(registry.protections)
}

// RequireProtectionClear accepts authenticated safety rows without requiring
// unrelated claim-path qualification. It grants no permission to clear a row.
func (scope DocumentScope) RequireProtectionClear(protections []PendingProtection) error {
	if !scope.initialized {
		return fmt.Errorf("qualified document scope is required")
	}
	for _, protection := range protections {
		if err := protection.Validate(); err != nil {
			return err
		}
		for _, document := range protection.documents {
			if path, intersects := scope.intersection(document.PathAuthority()); intersects {
				return &ProtectionPendingError{Protection: protection, Path: path}
			}
		}
	}
	return nil
}

// DocumentRegistryView contains only facts relevant to a frozen document scope.
// It is never a complete Registry or a publication candidate.
type DocumentRegistryView struct {
	scope       DocumentScope
	claims      []Claim
	bindings    []DocumentBinding
	protections []PendingProtection
}

// RequireProtectionClear queries retained facts, not their freshness. Reuse at
// an effect gate requires the caller's unchanged document-lease coverage and a
// grammar that cannot change this protection basis.
func (view DocumentRegistryView) RequireProtectionClear() error {
	return view.scope.RequireProtectionClear(view.protections)
}

func (registry Registry) Documents(scope DocumentScope) (DocumentRegistryView, error) {
	if !registry.initialized || !scope.initialized {
		return DocumentRegistryView{}, fmt.Errorf("Registry projection requires a qualified document scope")
	}
	return selectDocumentRegistryFacts(scope, registry.claims, registry.bindings, registry.protections), nil
}

// CoversProjection requires the same facts for a subset of the frozen namespaces.
func (view DocumentRegistryView) CoversProjection(other DocumentRegistryView) bool {
	if !view.scope.initialized || !other.scope.initialized ||
		!canonicalScopeIncludes(view.scope.exact, other.scope.exact, pathauthority.Exact.Compare) ||
		!canonicalScopeIncludes(view.scope.missing, other.scope.missing, compareMissingScope) {
		return false
	}
	return selectDocumentRegistryFacts(other.scope, view.claims, view.bindings, view.protections).Equal(other)
}

func canonicalScopeIncludes[T comparable](available, required []T, compare func(T, T) int) bool {
	for _, want := range required {
		for len(available) != 0 && compare(available[0], want) < 0 {
			available = available[1:]
		}
		if len(available) == 0 || available[0] != want {
			return false
		}
		available = available[1:]
	}
	return true
}

func selectDocumentRegistryFacts(scope DocumentScope, claims []Claim, bindings []DocumentBinding, protections []PendingProtection) DocumentRegistryView {
	view := DocumentRegistryView{scope: scope}
	for _, claim := range claims {
		if scope.contains(claim.Address().PathAuthority()) {
			view.claims = append(view.claims, claim)
		}
	}
	for _, binding := range bindings {
		if scope.contains(binding.PathAuthority()) {
			view.bindings = append(view.bindings, binding)
		}
	}
	for _, protection := range protections {
		for _, document := range protection.documents {
			if scope.contains(document.PathAuthority()) {
				view.protections = append(view.protections, protection)
				break
			}
		}
	}
	return view
}

func (view DocumentRegistryView) Equal(other DocumentRegistryView) bool {
	return view.scope.Equal(other.scope) && slices.EqualFunc(view.claims, other.claims, Claim.Equal) &&
		slices.EqualFunc(view.bindings, other.bindings, DocumentBinding.Equal) &&
		slices.EqualFunc(view.protections, other.protections, PendingProtection.Equal)
}

func (scope DocumentScope) Matches(before, current Registry) (bool, error) {
	left, err := before.Documents(scope)
	if err != nil {
		return false, err
	}
	right, err := current.Documents(scope)
	if err != nil {
		return false, err
	}
	return left.Equal(right), nil
}
