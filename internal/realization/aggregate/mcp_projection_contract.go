package aggregate

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/isty2e/daem/internal/target"
)

const (
	MCPCodecPiNativeStdio CodecContractID = "pi-native-mcp-stdio-v1"
	MCPCodecPiStdio       CodecContractID = "pi-shared-mcp-stdio-v1"
)

var piMCPServerName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func (id CodecContractID) IsPiMCP() bool {
	return id == MCPCodecPiStdio || id.IsLegacyPiMCP()
}

func (id CodecContractID) IsLegacyPiMCP() bool {
	return id == MCPCodecPiAdapterStdio || id == MCPCodecPiNativeStdio
}

// IsPiMCPUpgrade identifies the sole allowed change of codec at one
// managed entry. It does not attest to file contents or grant write authority.
func IsPiMCPUpgrade(previous, desired ProjectionContract) bool {
	return previous.Address() == desired.Address() &&
		previous.CodecContractID().IsLegacyPiMCP() &&
		desired.CodecContractID() == MCPCodecPiStdio
}

// PiMCPNamespace validates the name and projects its upstream tool namespace.
func PiMCPNamespace(name string) (string, error) {
	if !piMCPServerName.MatchString(name) {
		return "", fmt.Errorf("Pi MCP server name must contain only letters, digits, underscores and hyphens to fit the builtin tool namespace")
	}
	return strings.ReplaceAll(name, "-", "_"), nil
}

// AdmitPiMCPNamespaces rejects distinct names sharing a tool namespace while allowing exact-name overrides.
func AdmitPiMCPNamespaces(names []string) error {
	seen := make(map[string]string, len(names))
	for _, name := range names {
		namespace, err := PiMCPNamespace(name)
		if err != nil {
			return err
		}
		if existing, present := seen[namespace]; present && existing != name {
			return fmt.Errorf("Pi MCP server names %q and %q collide in the builtin tool namespace after hyphen normalization", existing, name)
		}
		seen[namespace] = name
	}
	return nil
}

// ImplementedMCPContracts returns projection variants without duplicating writable physical placements.
func ImplementedMCPContracts() []MCPPlacement {
	contracts := ImplementedMCPPlacements()
	for _, id := range []MCPPlacementID{MCPPlacementPiProject, MCPPlacementPiGlobal} {
		for _, codec := range []CodecContractID{MCPCodecPiNativeStdio, MCPCodecPiAdapterStdio} {
			placement, ok := MCPPlacementForCodec(id, codec)
			if !ok {
				panic("Pi MCP contract has no physical placement")
			}
			contracts = append(contracts, placement)
		}
	}
	return contracts
}

// MCPPlacementForCodec resolves a stored projection contract without changing its physical placement.
func MCPPlacementForCodec(id MCPPlacementID, codec CodecContractID) (MCPPlacement, bool) {
	placement, ok := MCPPlacementForID(id)
	if !ok {
		return MCPPlacement{}, false
	}
	if codec == placement.CodecContractID() {
		return placement, true
	}
	if placement.Target() != target.TargetPi {
		return MCPPlacement{}, false
	}

	switch codec {
	case MCPCodecPiNativeStdio:
		placement.comparedFields = canonicalTokenSet([]string{"command", "args", "env", "enabled", "exposure"})
	case MCPCodecPiAdapterStdio:
		placement.comparedFields = canonicalTokenSet(piAdapterMCPComparedFields)
	default:
		return MCPPlacement{}, false
	}
	placement.codecContractID = codec
	return placement, true
}
