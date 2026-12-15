package lock

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
)

// AgentConfigOnly narrows a validated plan to the complete declaration
// used for replacement, including its own key exclusions.
func (file File) AgentConfigOnly(id entity.ID) (File, error) {
	if err := id.Validate(); err != nil || id.Kind() != entity.KindAgentConfig {
		return File{}, fmt.Errorf("lock selection requires an agent_config entity identity")
	}
	if err := Validate(file); err != nil {
		return File{}, err
	}
	var selected []LockedSubjectContract
	for _, row := range file.Locked.subjects {
		if row.EntityID() == id {
			selected = append(selected, row)
		}
	}
	section, err := NewLockedSection(selected, nil)
	if err != nil {
		return File{}, err
	}
	if file.Version == CurrentVersion {
		return NewDiscoveryFile(section, nil, file.Locked.ExcludedKeys())
	}
	return File{Version: file.Version, Locked: section}, nil
}

// WithoutAgentConfig removes one declaration's source and every locked output
// together. Preserve unrelated subjects, order constraints and membership.
func (file File) WithoutAgentConfig(id entity.ID) (File, bool, error) {
	if err := id.Validate(); err != nil || id.Kind() != entity.KindAgentConfig {
		return File{}, false, fmt.Errorf("lock release requires an agent_config entity identity")
	}
	if err := Validate(file); err != nil {
		return File{}, false, err
	}
	var retained []LockedSubjectContract
	removed := false
	for _, contract := range file.Locked.subjects {
		if contract.EntityID() == id {
			removed = true
		} else {
			retained = append(retained, contract)
		}
	}
	if !removed {
		return file, false, nil
	}
	locked, err := NewLockedSection(retained, file.Locked.orderConstraints, file.Locked.inactiveSkills...)
	if err != nil {
		return File{}, false, err
	}
	if file.Version == CurrentVersion {
		next, err := NewDiscoveryFile(locked, file.Locked.SkillListings(), file.Locked.ExcludedKeys())
		if err != nil {
			return File{}, false, err
		}
		return next, true, nil
	}
	return File{Version: file.Version, Locked: locked}, true, nil
}
