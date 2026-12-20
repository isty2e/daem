package readiness

import (
	"context"
	"fmt"
	"slices"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe/pipackage"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/extension"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// A release selects a relation, not an installation attempt or a carrier's
// other consumers. Pending work and a claim can describe the same relation.
func (release *PathRelease) includeCarriers(ctx context.Context, input Input, policy desired.UnmanagedSet) error {
	type placement struct {
		name   string
		target target.Target
		scope  target.Scope
	}
	requests := make(map[placement]bool)
	for _, unit := range policy.Units() {
		if unit.Resource().Kind() == entity.KindExtension && input.Selection.Includes(unit.Target()) {
			requests[placement{unit.Resource().Name(), unit.Target(), unit.Scope()}] = true
		}
	}
	if len(requests) == 0 {
		return nil
	}
	key := func(identity durablecarrier.ManagedCarrierIdentity) placement {
		return placement{identity.RelationSubject().Key(), identity.Target(), identity.Scope()}
	}

	var active []durablecarrier.ManagedCarrierIdentity
	for _, contract := range input.Lockfile.Locked.Subjects() {
		if contract.EntityID().Kind() != entity.KindExtension {
			continue
		}
		identity, found, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(contract)
		if err != nil {
			return err
		}
		if found {
			active = append(active, identity)
		}
		if found && requests[key(identity)] {
			return fmt.Errorf("excluded extension %q is still active in the lock; run daem lock", contract.EntityID())
		}
	}

	identities := make(map[placement]durablecarrier.ManagedCarrierIdentity)
	add := func(owner stateauthority.Authority, identity durablecarrier.ManagedCarrierIdentity) error {
		if !requests[key(identity)] {
			return nil
		}
		subject := identity.RelationSubject()
		if !owner.ExactEqual(release.Owner) {
			return fmt.Errorf("cannot release extension %q for another management owner", subject)
		}
		if prior, ok := identities[key(identity)]; ok {
			if !prior.ExactEqual(identity) {
				return fmt.Errorf("conflicting recorded identities for extension %q", subject)
			}
			return nil
		}
		identities[key(identity)] = identity
		release.Carriers = append(release.Carriers, identity)
		return nil
	}

	for _, pending := range release.After.PendingCarrierInstalls() {
		if err := add(pending.Owner(), pending.Identity()); err != nil {
			return err
		}
	}
	for _, pending := range release.After.PendingCarrierRemovals() {
		if err := add(pending.Owner(), pending.Identity()); err != nil {
			return err
		}
	}
	for _, claim := range release.After.ManagedCarrierClaims() {
		if err := add(claim.Owner(), claim.Identity()); err != nil {
			return err
		}
	}
	var claims []durablecarrier.ManagedCarrierClaim
	for _, claim := range input.PersistenceEpoch.OwnedGlobalCarrierClaims() {
		if requests[key(claim.Identity())] {
			if err := add(claim.Owner(), claim.Identity()); err != nil {
				return err
			}
			claims = append(claims, claim)
		}
	}
	if len(identities) == 0 {
		return nil
	}

	retiring, err := carrierLoads(input.Paths.ManifestRoot, release.Carriers, active)
	if err != nil {
		return err
	}
	remainingLoads, err := carrierLoads(input.Paths.ManifestRoot, active, release.Carriers)
	if err != nil {
		return err
	}
	if err := checkCarrierTakeover(retiring, remainingLoads); err != nil {
		return err
	}

	// A surviving recipe is a cross-check, never release authority.
	for _, recipe := range input.Environment.Extensions() {
		identity, present := identities[placement{recipe.ID().Name(), recipe.Target(), recipe.Scope()}]
		if !present {
			continue
		}
		contracts, err := lockrefine.Extensions([]extension.Extension{recipe})
		if err != nil {
			return err
		}
		expected, ok, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(contracts[0])
		if err != nil {
			return err
		}
		if !ok || !identity.ExactEqual(expected) {
			return fmt.Errorf("extension %q conflicts with its recorded management identity", recipe.ID())
		}
	}

	slices.SortFunc(release.Carriers, func(a, b durablecarrier.ManagedCarrierIdentity) int {
		return topology.CompareSubjectID(a.RelationSubject(), b.RelationSubject())
	})
	for _, identity := range release.Carriers {
		if err := ctx.Err(); err != nil {
			return err
		}
		after, _, err := release.After.WithoutCarrierManagement(release.Owner, identity)
		if err != nil {
			return err
		}
		release.After = after
	}
	if len(claims) == 0 {
		return nil
	}

	reduction, err := durablecarrier.NewOwnRelease(release.Owner, claims)
	if err != nil {
		return err
	}
	registry := input.PersistenceEpoch.globalCarrierClaims
	if err := reduction.RequireBefore(registry); err != nil {
		return err
	}
	remaining, _, err := reduction.ApplyAfterCommit(registry)
	if err != nil {
		return err
	}
	release.GlobalClaims = &reduction
	release.remainingClaims = remaining
	return nil
}

// A declaration selects the claim. A host may still load the same package
// through another declaration, spelling or pin in the remaining plan.
type loadDomain struct {
	rule  profile.LoadIdentity
	scope target.Scope
}

type carrierLoad struct {
	domain loadDomain
	ref    string
}

type loadUse struct {
	load    carrierLoad
	subject topology.SubjectID
}

func loadDomainOf(id durablecarrier.ManagedCarrierIdentity) loadDomain {
	return loadDomain{id.Planning().ReleaseLoad, id.Scope()}
}

// Only resolve sources for scopes with both a release and a surviving use.
// A local package in an unrelated scope need not have a resolvable root.
func carrierLoads(root string, ids, peers []durablecarrier.ManagedCarrierIdentity) ([]loadUse, error) {
	domains := make(map[loadDomain]bool)
	for _, peer := range peers {
		domains[loadDomainOf(peer)] = true
	}
	var loads []loadUse
	for _, id := range ids {
		domain := loadDomainOf(id)
		if domain.rule == "" || !domains[domain] {
			continue
		}
		if domain.rule != profile.PackageLoad {
			return nil, fmt.Errorf("no load identity resolver for %q", domain.rule)
		}
		ref, err := pipackage.HostLoadIdentityForInput(id.Carrier().Key().Source().Ref(), root, domain.scope)
		if err != nil {
			return nil, err
		}
		loads = append(loads, loadUse{carrierLoad{domain, ref}, id.RelationSubject()})
	}
	return loads, nil
}

func checkCarrierTakeover(retiring, active []loadUse) error {
	released := make(map[carrierLoad]topology.SubjectID, len(retiring))
	for _, use := range retiring {
		released[use.load] = use.subject
	}
	for _, next := range active {
		if prior, overlaps := released[next.load]; overlaps {
			return fmt.Errorf("cannot release extension %q and manage the same package as %q in one apply; release the old ID separately before adopting the new one", prior.Key(), next.subject.Key())
		}
	}
	return nil
}
