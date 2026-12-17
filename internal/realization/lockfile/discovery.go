package lockfile

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/artifact"
)

func discoveryFromSnapshot(section lock.LockedSection) *discoveryDTO {
	if section.DiscoveryDigest() == "" {
		return nil
	}
	dto := &discoveryDTO{Digest: string(section.DiscoveryDigest())}
	for _, group := range section.SkillListings() {
		dto.Groups = append(dto.Groups, skillListingDTO{
			Declaration: group.Declaration.String(), SourceID: string(group.SourceID), Revision: string(group.Revision),
		})
	}
	for _, unit := range section.ExcludedKeys().Units() {
		dto.Excluded = append(dto.Excluded, excludedKeyDTO{EntityID: unit.Resource().String(), Key: unit.Key().String()})
	}
	return dto
}

func snapshotWithDiscovery(section lock.LockedSection, dto *discoveryDTO) (lock.File, error) {
	if dto == nil || dto.Digest == "" {
		return lock.File{}, fmt.Errorf("locked.discovery.digest is required")
	}

	var groups []lock.SkillListing
	for _, row := range dto.Groups {
		declaration, err := skill.ParseSkillSetDeclarationIdentity(row.Declaration)
		if err != nil {
			return lock.File{}, err
		}
		groups = append(groups, lock.SkillListing{
			Declaration: declaration, SourceID: artifact.SourceID(row.SourceID), Revision: artifact.ResolvedRef(row.Revision),
		})
	}

	var excluded []desired.ManagementUnit
	for _, row := range dto.Excluded {
		id, err := entity.Parse(row.EntityID)
		if err != nil {
			return lock.File{}, err
		}
		resource, _ := section.ExactSupplySubject(id)
		placement, ok := resource.AgentConfigPlacement()
		if !ok || !placement.UsesKeyOwnership() {
			return lock.File{}, fmt.Errorf("missing key source for %q", id)
		}
		key, err := keypath.ParseKeyPath(row.Key)
		if err != nil || key.IsRoot() {
			return lock.File{}, fmt.Errorf("invalid excluded key for %q", id)
		}
		unit, err := desired.NewManagementUnit(id, placement.Scope(), placement.Target(), key)
		if err != nil {
			return lock.File{}, err
		}
		excluded = append(excluded, unit)
	}
	policy, err := desired.NewUnmanagedSet(excluded)
	if err != nil {
		return lock.File{}, err
	}

	file, err := lock.NewDiscoveryFile(section, groups, policy)
	if err != nil {
		return lock.File{}, err
	}
	if string(file.Locked.DiscoveryDigest()) != dto.Digest {
		return lock.File{}, fmt.Errorf("lock discovery does not match the recorded expansion")
	}
	return file, nil
}
