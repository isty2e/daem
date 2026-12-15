package lockfile

import (
	"fmt"

	"github.com/isty2e/daem/internal/encoding/toml"
)

func validateLockedShapes(metadata *tomlsyntax.Metadata) error {
	for _, field := range []string{"skill_group", "excluded_key"} {
		if metadata.IsDefined("locked", "discovery", field) && !metadata.IsArrayTable("locked", "discovery", field) {
			return fmt.Errorf("locked.discovery.%s must use array tables", field)
		}
	}
	if metadata.IsDefined("locked", "subject") &&
		!metadata.IsArrayTable("locked", "subject") {
		return fmt.Errorf("locked.subject must use [[locked.subject]] array tables")
	}
	if metadata.IsDefined("locked", "inactive_skill") &&
		!metadata.IsArrayTable("locked", "inactive_skill") {
		return fmt.Errorf("locked.inactive_skill must use [[locked.inactive_skill]] array tables")
	}
	if metadata.IsDefined("locked", "order_constraint") &&
		!metadata.IsArrayTable("locked", "order_constraint") {
		return fmt.Errorf(
			"locked.order_constraint must use [[locked.order_constraint]] array tables",
		)
	}
	if metadata.IsDefined("locked", "order_constraint", "member") &&
		!metadata.IsArrayTable("locked", "order_constraint", "member") {
		return fmt.Errorf(
			"locked.order_constraint.member must use [[locked.order_constraint.member]] array tables",
		)
	}
	return nil
}
