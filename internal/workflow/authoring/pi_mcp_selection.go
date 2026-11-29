package authoring

import (
	"fmt"

	"github.com/isty2e/daem/internal/declaration"
	declarationcodec "github.com/isty2e/daem/internal/declaration/codec"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
)

func piMCPAuthoringBackend(content []byte, header declaration.ManifestHeader) (desiredmcp.Backend, error) {
	blocks, err := declarationcodec.ScanMCPServerBlocks(content)
	if err != nil {
		return "", err
	}
	var existing desiredmcp.Backend
	var contracts []profile.PiMCPContract
	for _, block := range blocks {
		existingKey, err := mcpServerAuthoringKeyFor(block.Server, header, "existing mcp_server")
		if err != nil {
			return "", err
		}
		if existingKey.target == target.TargetPi {
			backend, err := desiredmcp.ParseBackend(existingKey.target, block.Server.Backend)
			if err != nil {
				return "", err
			}
			contract, err := profile.PiMCPContractForBackend(backend)
			if err != nil {
				return "", err
			}
			contracts = append(contracts, contract)
			existing = backend
		}
	}
	if err := profile.AdmitPiMCPContext(contracts, false); err != nil {
		return "", err
	}
	if existing == "" {
		return desiredmcp.BackendShared, nil
	}
	return existing, nil
}

func planSelectedMCPAuthoring(content []byte, header declaration.ManifestHeader, server declarationcodec.MCPServer, key mcpServerAuthoringKey) (declarationcodec.MCPServer, mcpProviderAuthoringPlan, error) {
	if key.target != target.TargetPi {
		plan, err := planMCPProviderAuthoring(content, header, key.target, key.scope)
		return server, plan, err
	}
	backend, err := piMCPAuthoringBackend(content, header)
	if err != nil {
		return server, mcpProviderAuthoringPlan{}, err
	}
	switch backend {
	case desiredmcp.BackendShared:
		server.Backend = string(backend)
		return server, mcpProviderAuthoringPlan{}, validateCanonicalMCPServerAuthoring(server)
	case desiredmcp.BackendNative:
		authoringProfile, ok := profile.MCPProviderAuthoringProfileForTarget(key.target)
		if !ok {
			return server, mcpProviderAuthoringPlan{}, fmt.Errorf("Pi MCP provider authoring profile is missing")
		}
		providers, err := declaredMCPProviderContributions(content, header, authoringProfile)
		if err != nil {
			return server, mcpProviderAuthoringPlan{}, err
		}
		if len(providers) != 0 {
			return server, mcpProviderAuthoringPlan{}, fmt.Errorf("legacy native Pi MCP declarations cannot coexist with an explicit pi-mcp-adapter provider")
		}
		server.Backend = string(backend)
		if err := validateCanonicalMCPServerAuthoring(server); err != nil {
			return server, mcpProviderAuthoringPlan{}, err
		}
		return server, mcpProviderAuthoringPlan{warnings: []string{
			"Pi MCP records the native backend; enabled servers connect at host startup, and project activation remains subject to Pi trust and builtin selection",
		}}, nil
	case desiredmcp.BackendAdapter:
		plan, err := planMCPProviderAuthoring(content, header, key.target, key.scope)
		return server, plan, err
	default:
		return server, mcpProviderAuthoringPlan{}, fmt.Errorf("unsupported Pi MCP authoring backend %q", backend)
	}
}
