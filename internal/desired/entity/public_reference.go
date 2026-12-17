package entity

import (
	"fmt"
	"strings"
)

// PublicAgentConfigKind is the public resource spelling for agent configuration.
const PublicAgentConfigKind = "agent-config"

// PublicName returns a kind's resource spelling in manifests and CLI references.
func (kind Kind) PublicName() string {
	switch kind {
	case KindInstructions:
		return "instruction"
	case KindMCPServer:
		return "mcp-server"
	case KindAgentConfig:
		return PublicAgentConfigKind
	default:
		return string(kind)
	}
}

// ParsePublicKind admits resource names, not the spelling of persisted IDs.
func ParsePublicKind(name string) (Kind, error) {
	switch name {
	case "instruction":
		return KindInstructions, nil
	case "mcp-server":
		return KindMCPServer, nil
	case PublicAgentConfigKind:
		return KindAgentConfig, nil
	case string(KindSkill), string(KindHook), string(KindHookAsset), string(KindExtension):
		return Kind(name), nil
	default:
		return "", fmt.Errorf("unknown public resource kind %q", name)
	}
}

// ParsePublicReference admits kind/name with a literal resource name.
func ParsePublicReference(reference string) (ID, error) {
	kindName, name, ok := strings.Cut(reference, "/")
	if !ok {
		return ID{}, fmt.Errorf("resource reference must use kind/name form")
	}

	kind, err := ParsePublicKind(kindName)
	if err != nil {
		return ID{}, err
	}
	return New(kind, name)
}
