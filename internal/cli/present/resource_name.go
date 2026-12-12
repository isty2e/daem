package clipresent

import (
	"github.com/isty2e/daem/internal/desired/entity"
)

const AgentConfigResourceName = entity.PublicAgentConfigKind

// ResourceKindName uses authoring vocabulary without implying a command route.
func ResourceKindName(kind entity.Kind) string {
	return kind.PublicName()
}

// ResourceReference leaves names literal; callers retain their absence policy.
func ResourceReference(kind entity.Kind, name string) string {
	return ResourceKindName(kind) + "/" + name
}

func authoringResourceKindName(kind AuthoringResourceKind) string {
	if kind == AuthoringResourceSkillGroup {
		return "skill-group"
	}
	return ResourceKindName(entity.Kind(kind))
}
