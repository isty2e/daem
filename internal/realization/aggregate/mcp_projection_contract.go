package aggregate

import (
	"fmt"
	"regexp"
	"strings"

	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/target"
)

const (
	MCPCodecPiNativeStdio CodecContractID = "pi-native-mcp-stdio-v1"
	MCPCodecPiSharedStdio CodecContractID = "pi-shared-mcp-stdio-v1"
)

var piNativeServerName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// PiMCPProjectionCodec projects recorded backend intent into its file contract.
func PiMCPProjectionCodec(backend desiredmcp.Backend) CodecContractID {
	switch backend {
	case desiredmcp.BackendNative:
		return MCPCodecPiNativeStdio
	case desiredmcp.BackendAdapter:
		return MCPCodecPiAdapterStdio
	case desiredmcp.BackendShared:
		return MCPCodecPiSharedStdio
	default:
		return ""
	}
}

// IsPiMCPSharedTransition identifies the sole allowed change of codec at one
// managed entry. It does not attest to file contents or grant write authority.
func IsPiMCPSharedTransition(previous, desired ProjectionContract) bool {
	return previous.Address() == desired.Address() &&
		(previous.CodecContractID() == MCPCodecPiNativeStdio || previous.CodecContractID() == MCPCodecPiAdapterStdio) &&
		desired.CodecContractID() == MCPCodecPiSharedStdio
}

// PiNativeMCPNamespace validates the name and projects its upstream tool namespace.
func PiNativeMCPNamespace(name string) (string, error) {
	if !piNativeServerName.MatchString(name) {
		return "", fmt.Errorf("Pi MCP server name must contain only letters, digits, underscores and hyphens to fit the builtin tool namespace")
	}
	return strings.ReplaceAll(name, "-", "_"), nil
}

// AdmitPiNativeMCPNamespaces rejects distinct names sharing a tool namespace while allowing exact-name overrides.
func AdmitPiNativeMCPNamespaces(names []string) error {
	seen := make(map[string]string, len(names))
	for _, name := range names {
		namespace, err := PiNativeMCPNamespace(name)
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
		for _, codec := range []CodecContractID{MCPCodecPiNativeStdio, MCPCodecPiSharedStdio} {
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
	case MCPCodecPiSharedStdio:
		placement.comparedFields = canonicalTokenSet([]string{"command", "args", "env"})
	default:
		return MCPPlacement{}, false
	}
	placement.codecContractID = codec
	return placement, true
}
