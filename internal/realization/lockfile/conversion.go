package lockfile

import (
	"fmt"
	"reflect"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
)

func snapshotFromDTO(dto fileDTO) (lock.File, error) {
	if dto.Version != int64(lock.CurrentVersion) && dto.Version != lock.DiscoveryVersion {
		return lock.File{}, UnsupportedVersionError{
			Found:     dto.Version,
			Supported: int64(lock.CurrentVersion),
		}
	}

	subjects, err := subjectsFromDTO(dto.Locked.Subjects)
	if err != nil {
		return lock.File{}, err
	}
	orderConstraints, err := orderConstraintsFromDTO(dto.Locked.OrderConstraints)
	if err != nil {
		return lock.File{}, err
	}
	var inactive []lock.InactiveSkill
	for i, member := range dto.Locked.InactiveSkills {
		id, err := entity.Parse(member.EntityID)
		if err != nil {
			return lock.File{}, fmt.Errorf("locked.inactive_skill[%d].entity_id: %w", i, err)
		}
		declaration, err := skill.ParseSkillSetDeclarationIdentity(member.DeclarationIdentity)
		if err != nil {
			return lock.File{}, fmt.Errorf("locked.inactive_skill[%d].declaration_identity: %w", i, err)
		}
		inactive = append(inactive, lock.InactiveSkill{ID: id, Declaration: declaration})
	}

	locked, err := lock.NewLockedSection(subjects, orderConstraints, inactive...)
	if err != nil {
		return lock.File{}, err
	}
	if dto.Version == lock.DiscoveryVersion {
		return snapshotWithDiscovery(locked, dto.Locked.Discovery)
	}
	if dto.Locked.Discovery != nil {
		return lock.File{}, fmt.Errorf("legacy lock cannot contain discovery evidence")
	}
	return lock.File{
		Version: lock.CurrentVersion,
		Locked:  locked,
	}, nil
}

func dtoFromSnapshot(file lock.File) (fileDTO, error) {
	subjects, err := subjectsToDTO(file.Locked.Subjects())
	if err != nil {
		return fileDTO{}, err
	}
	orderConstraints, err := orderConstraintsToDTO(file.Locked.OrderConstraints())
	if err != nil {
		return fileDTO{}, err
	}
	var inactive []inactiveSkillDTO
	for _, member := range file.Locked.InactiveSkills() {
		inactive = append(inactive, inactiveSkillDTO{
			EntityID: member.ID.String(), DeclarationIdentity: member.Declaration.String(),
		})
	}

	return fileDTO{
		Version: int64(file.Version),
		Locked: lockedSectionDTO{
			Subjects:         subjects,
			OrderConstraints: orderConstraints,
			InactiveSkills:   inactive,
			Discovery:        discoveryFromSnapshot(file.Locked),
		},
	}, nil
}

func validateCanonicalDTO(decoded fileDTO, canonical lock.File) error {
	reencoded, err := dtoFromSnapshot(canonical)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(decoded, reencoded) {
		return fmt.Errorf("lockfile contains non-canonical values")
	}
	return nil
}
