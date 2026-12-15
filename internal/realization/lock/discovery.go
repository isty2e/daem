package lock

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
)

// DiscoveryVersion is the staged schema. Public commands still use CurrentVersion.
const DiscoveryVersion = 9

// SkillListing belongs to the original root request, not to a child installation.
type SkillListing struct {
	Declaration skill.SkillSetDeclarationIdentity
	SourceID    artifact.SourceID
	Revision    artifact.ResolvedRef
}

type discovery struct {
	groups     []SkillListing
	exclusions desired.UnmanagedSet
	digest     artifact.ContentHash
}

// NewDiscoveryFile binds one complete expansion to its inputs. The wire reader
// must compare this independently computed digest with the one it received.
func NewDiscoveryFile(section LockedSection, groups []SkillListing, policy desired.UnmanagedSet) (File, error) {
	groups = slices.Clone(groups)
	slices.SortFunc(groups, func(a, b SkillListing) int {
		return cmp.Compare(a.Declaration.String(), b.Declaration.String())
	})
	if err := section.validateListings(groups); err != nil {
		return File{}, err
	}
	exclusions, err := section.keyExclusions(policy)
	if err != nil {
		return File{}, err
	}
	evidence := &discovery{groups: groups, exclusions: exclusions}
	section.discovery = evidence
	evidence.digest, err = section.expansionDigest()
	if err != nil {
		return File{}, err
	}
	return File{Version: DiscoveryVersion, Locked: section}, nil
}

func (section LockedSection) SkillListings() []SkillListing {
	if section.discovery == nil {
		return nil
	}
	return slices.Clone(section.discovery.groups)
}

func (section LockedSection) ExcludedKeys() desired.UnmanagedSet {
	if section.discovery == nil {
		return desired.UnmanagedSet{}
	}
	return section.discovery.exclusions
}

func (section LockedSection) DiscoveryDigest() artifact.ContentHash {
	if section.discovery == nil {
		return ""
	}
	return section.discovery.digest
}

func (section LockedSection) validateListings(groups []SkillListing) error {
	roots := make(map[skill.SkillSetDeclarationIdentity]source.Source, len(groups))
	matched := make(map[skill.SkillSetDeclarationIdentity]bool, len(groups))
	for _, group := range groups {
		if err := group.Declaration.Validate(); err != nil {
			return err
		}
		if _, ok := roots[group.Declaration]; ok {
			return fmt.Errorf("duplicate skill group listing")
		}
		root, err := source.FromID(group.SourceID)
		if err != nil || root.Kind() == source.SourceKindS3 {
			return fmt.Errorf("invalid skill group listing source")
		}
		pinned, err := root.AtRevision(group.SourceID, group.Revision)
		if err != nil {
			return fmt.Errorf("skill group listing: %w", err)
		}
		roots[group.Declaration] = pinned
	}
	for _, row := range section.subjects {
		link, ok := row.SkillSetMemberCorrelation()
		if !ok {
			continue
		}
		root, ok := roots[link.DeclarationIdentity()]
		if !ok {
			return fmt.Errorf("missing listing for skill %q", row.EntityID().Name())
		}
		child, err := root.Child(row.EntityID().Name())
		if err != nil {
			return err
		}
		identity, _ := row.ExactSupply()
		if err := source.ValidateResolutionCorrelation(child, identity.SourceID(), identity.ResolvedRef()); err != nil {
			return fmt.Errorf("skill %q does not match its listing: %w", row.EntityID().Name(), err)
		}
		matched[link.DeclarationIdentity()] = true
	}
	for _, member := range section.inactiveSkills {
		if _, ok := roots[member.Declaration]; !ok {
			return fmt.Errorf("missing listing for inactive skill %q", member.ID.Name())
		}
		matched[member.Declaration] = true
	}
	if len(matched) != len(groups) {
		return fmt.Errorf("skill group listing without any members")
	}
	return nil
}

// CheckKeyExclusions qualifies the recorded expansion against the policy before
// an edit. An additional exclusion must not hide a stale or missing projection.
func (section LockedSection) CheckKeyExclusions(policy desired.UnmanagedSet) error {
	if section.discovery == nil {
		return fmt.Errorf("lock lacks evidence of a complete key set; run daem lock")
	}
	keys, err := section.keyExclusions(policy)
	if err != nil {
		return err
	}
	if !keys.Equal(section.discovery.exclusions) {
		return fmt.Errorf("key exclusions differ from the lock; run daem lock")
	}
	return nil
}

// Only exclusions at an active key source's own placement affect its expansion.
func (section LockedSection) keyExclusions(policy desired.UnmanagedSet) (desired.UnmanagedSet, error) {
	var keys []desired.ManagementUnit
	for _, unit := range policy.Units() {
		if unit.Resource().Kind() != entity.KindAgentConfig {
			continue
		}
		row, _ := section.ExactSupplySubject(unit.Resource())
		placement, ok := row.AgentConfigPlacement()
		if !ok || !placement.UsesKeyOwnership() || placement.Scope() != unit.Scope() || placement.Target() != unit.Target() {
			continue
		}
		if unit.Key().IsRoot() {
			return desired.UnmanagedSet{}, fmt.Errorf("excluded configuration %q still has a key source", unit.Resource())
		}
		keys = append(keys, unit)
	}
	return desired.NewUnmanagedSet(keys)
}

// Hash length-framed canonical facts, not TOML bytes. Empty sources participate
// even when no key or active child follows. Never include an excluded value.
func (section LockedSection) expansionDigest() (artifact.ContentHash, error) {
	h := sha256.New()
	write := func(fields ...string) {
		for _, field := range fields {
			var size [8]byte
			binary.BigEndian.PutUint64(size[:], uint64(len(field)))
			h.Write(size[:])
			h.Write([]byte(field))
		}
	}
	write("daem.discovery.v1")
	for _, group := range section.discovery.groups {
		write("listing", group.Declaration.String(), string(group.SourceID), string(group.Revision))
	}
	for _, row := range section.subjects {
		id := row.EntityID()
		if link, ok := row.SkillSetMemberCorrelation(); ok {
			write("active", link.DeclarationIdentity().String(), id.String())
		}
		if id.Kind() != entity.KindAgentConfig {
			continue
		}
		if placement, ok := row.AgentConfigPlacement(); ok {
			if !placement.UsesKeyOwnership() {
				continue
			}
			pin, _ := row.ExactSupply()
			request, err := source.FromID(pin.SourceID())
			if err != nil {
				return "", err
			}
			if _, err := agentconfig.New(agentconfig.Spec{
				Name: id.Name(), Source: request, Target: placement.Target(), Scope: placement.Scope(),
				Path: placement.NativePath(), Ownership: placement.Ownership(), Syntax: placement.RequestedSyntax(),
			}); err != nil {
				return "", fmt.Errorf("key source %q: %w", id, err)
			}
			if err := source.ValidateResolutionCorrelation(request, pin.SourceID(), pin.ResolvedRef()); err != nil {
				return "", err
			}
			write("source", id.String(), string(placement.Target()), string(placement.Scope()), placement.NativePath(),
				string(placement.RequestedSyntax()), string(placement.Grammar()), string(pin.SourceID()), string(pin.ResolvedRef()), string(pin.ContentHash()))
			continue
		}
		item, ok, err := row.ManagedAggregateContribution()
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		contribution := item.Contribution()
		key := contribution.Address().KeyPath()
		if section.discovery.exclusions.ExcludesKey(id, contribution.Scope(), contribution.Target(), key) {
			return "", fmt.Errorf("excluded key %q is still active for %q", key, id)
		}
		write("key", id.String(), key.String(), string(contribution.CodecContractID()), contribution.CanonicalContribution())
	}
	for _, member := range section.inactiveSkills {
		write("inactive", member.Declaration.String(), member.ID.String())
	}
	for _, unit := range section.discovery.exclusions.Units() {
		write("excluded", unit.Resource().String(), unit.Key().String())
	}
	return artifact.ContentHash(fmt.Sprintf("sha256:%x", h.Sum(nil))), nil
}
