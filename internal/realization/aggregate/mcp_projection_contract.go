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

// MCPNameDomain defines the extra tool-name rule, not server identity. The
// legacy adapter accepts names outside the native grammar.
type MCPNameDomain uint8

const (
	NoNameDomain MCPNameDomain = iota
	PiBuiltinTools
)

func (id CodecContractID) MCPNameDomain() MCPNameDomain {
	switch id {
	case MCPCodecPiNativeStdio, MCPCodecPiStdio:
		return PiBuiltinTools
	default:
		return NoNameDomain
	}
}

// MCPName keeps the exact spelling even for a foreign entry that cannot
// participate in this host's tool namespace.
type MCPName struct {
	spelling string
	token    MCPNameToken
}

type MCPNameToken struct {
	domain MCPNameDomain
	value  string
}

func (domain MCPNameDomain) Name(spelling string) MCPName {
	name := MCPName{spelling: spelling, token: MCPNameToken{domain: domain}}
	if domain == PiBuiltinTools && piMCPServerName.MatchString(spelling) {
		name.token.value = strings.ReplaceAll(spelling, "-", "_")
	}
	return name
}

func (name MCPName) Token() (MCPNameToken, bool) {
	return name.token, name.token.value != ""
}

func (name MCPName) Validate() error {
	switch name.token.domain {
	case NoNameDomain:
		return nil
	case PiBuiltinTools:
		if name.token.value == "" {
			return fmt.Errorf("Pi MCP server name must contain only letters, digits, underscores and hyphens to fit the builtin tool namespace")
		}
		return nil
	default:
		return fmt.Errorf("unsupported MCP name domain %d", name.token.domain)
	}
}

// AdmitMCPNames compares active declarations across scopes. A project
// override with the same exact spelling is not a second server name.
func AdmitMCPNames(names []MCPName) error {
	seen := make(map[MCPNameToken]string)
	for _, name := range names {
		if err := name.Validate(); err != nil {
			return err
		}
		token, applies := name.Token()
		if !applies {
			continue
		}
		if existing, present := seen[token]; present && existing != name.spelling {
			return fmt.Errorf("Pi MCP server names %q and %q collide in the builtin tool namespace after hyphen normalization", existing, name.spelling)
		}
		seen[token] = name.spelling
	}
	return nil
}

// MCPInsertionConflicts checks new keys against the distinct surviving keys
// of one document. Existing conflicts do not prevent unrelated edits.
func MCPInsertionConflicts(final, inserted []MCPName) ([]string, error) {
	counts := make(map[MCPNameToken]int)
	for _, name := range final {
		if token, ok := name.Token(); ok {
			counts[token]++
		}
	}
	var collisions []string
	for _, name := range inserted {
		if err := name.Validate(); err != nil {
			return nil, err
		}
		if token, ok := name.Token(); ok && counts[token] > 1 {
			collisions = append(collisions, name.spelling)
		}
	}
	return collisions, nil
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
