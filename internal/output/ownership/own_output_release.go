package ownership

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
)

// OwnOutputRelease combines exact unbound claims and already qualified document
// reductions for one owner. It records no output to create or to change.
type OwnOutputRelease struct {
	owner     stateauthority.Authority
	claims    []Claim
	documents []OwnDocumentRelease
}

func NewOwnOutputRelease(owner stateauthority.Authority, claims []Claim, documents []OwnDocumentRelease) (OwnOutputRelease, error) {
	if err := owner.Validate(); err != nil {
		return OwnOutputRelease{}, err
	}
	if len(claims) == 0 && len(documents) == 0 {
		return OwnOutputRelease{}, fmt.Errorf("output release requires selected old management")
	}
	selected, err := NewRegistry(claims)
	if err != nil {
		return OwnOutputRelease{}, err
	}
	for _, claim := range selected.claims {
		if !claim.OwnedBy(owner) || claim.State() != ClaimActive {
			return OwnOutputRelease{}, fmt.Errorf("output release requires own active claims")
		}
	}

	destinations := make(map[output.Destination]struct{}, len(documents))
	var namespaces []pathauthority.Exact
	for _, document := range documents {
		if err := document.Validate(); err != nil {
			return OwnOutputRelease{}, err
		}
		if !document.owner.Equal(owner) || len(document.removed) == 0 && document.beforeBinding.Equal(document.afterBinding) {
			return OwnOutputRelease{}, fmt.Errorf("output release requires a reduction in each selected own document")
		}
		if _, duplicate := destinations[document.destination]; duplicate {
			return OwnOutputRelease{}, fmt.Errorf("output release repeats a document binding destination")
		}
		destinations[document.destination] = struct{}{}
		for _, claim := range selected.claims {
			if document.scope.contains(claim.Address().PathAuthority()) {
				return OwnOutputRelease{}, fmt.Errorf("output release claim overlaps a selected document")
			}
		}
		for _, namespace := range namespaces {
			if document.scope.contains(namespace) {
				return OwnOutputRelease{}, fmt.Errorf("output release contains overlapping document scopes")
			}
		}
		namespaces = append(namespaces, document.scope.exact...)
		for _, missing := range document.scope.missing {
			namespaces = append(namespaces, missing.Namespace())
		}
	}
	documents = slices.Clone(documents)
	slices.SortFunc(documents, func(left, right OwnDocumentRelease) int {
		return cmp.Compare(left.destination.String(), right.destination.String())
	})
	return OwnOutputRelease{owner: owner, claims: selected.claims, documents: documents}, nil
}

func (release OwnOutputRelease) Owner() stateauthority.Authority { return release.owner }
func (release OwnOutputRelease) UnboundClaims() []Claim          { return slices.Clone(release.claims) }

func (release OwnOutputRelease) Documents() []OwnDocumentRelease {
	return slices.Clone(release.documents)
}

func (release OwnOutputRelease) Validate() error {
	if len(release.claims)+len(release.documents) == 0 {
		return fmt.Errorf("output release is not initialized")
	}
	return nil
}

func (release OwnOutputRelease) RequireBefore(registry Registry) error {
	if _, err := release.matchUnboundClaims(registry, true); err != nil {
		return err
	}
	for _, document := range release.documents {
		if err := document.RequireBefore(registry); err != nil {
			return err
		}
	}
	return nil
}

// ApplyAfterCommit checks every component before returning a successor.
// Registry reads and publication remain the caller's responsibility.
func (release OwnOutputRelease) ApplyAfterCommit(registry Registry) (Registry, bool, error) {
	matched, err := release.matchUnboundClaims(registry, false)
	if err != nil {
		return Registry{}, false, err
	}
	next, changed := registry, len(matched) != 0
	if changed {
		claims := make([]Claim, 0, len(registry.claims)-len(matched))
		for _, claim := range registry.claims {
			if _, remove := matched[claim.Address()]; !remove {
				claims = append(claims, claim)
			}
		}
		next, err = registry.withFacts(claims, registry.bindings)
		if err != nil {
			return Registry{}, false, err
		}
	}
	for _, document := range release.documents {
		var documentChanged bool
		next, documentChanged, err = document.ApplyAfterCommit(next)
		if err != nil {
			return Registry{}, false, err
		}
		changed = changed || documentChanged
	}
	return next, changed, nil
}

func (release OwnOutputRelease) matchUnboundClaims(registry Registry, requireAll bool) (map[ManagedAddress]struct{}, error) {
	if !registry.initialized || release.Validate() != nil {
		return nil, fmt.Errorf("output release requires a registry and selected management")
	}
	matched := make(map[ManagedAddress]struct{}, len(release.claims))
	for _, selected := range release.claims {
		address := selected.Address()
		if err := registry.RequireWritable(address.PathAuthority()); err != nil {
			return nil, err
		}
		for _, binding := range registry.bindings {
			if binding.Owner().Equal(release.owner) && binding.PathAuthority().MayOverlap(address.PathAuthority()) {
				return nil, fmt.Errorf("bound document requires a document release")
			}
		}
		overlaps, err := registry.Overlapping(address)
		if err != nil {
			return nil, err
		}
		for _, current := range overlaps {
			if !current.OwnedBy(release.owner) {
				continue
			}
			if !selected.Equal(current) {
				return nil, fmt.Errorf("output release conflicts with a retained own claim")
			}
			matched[address] = struct{}{}
		}
		if _, found := matched[address]; requireAll && !found {
			return nil, fmt.Errorf("output release is missing a selected old claim")
		}
	}
	return matched, nil
}
