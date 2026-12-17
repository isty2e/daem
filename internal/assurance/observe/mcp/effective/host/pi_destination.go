// Package host checks Pi file locations and observes reader settings for diagnostics.
package host

import (
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/mutation"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	"github.com/isty2e/daem/internal/target"
)

// ValidatePiMCPDestination checks both physical addresses without reading the other file.
func ValidatePiMCPDestination(scope target.Scope, workDir, selectedPath string) error {
	agentRoot, err := pihostpath.ResolveAgentRoot(pihostpath.AgentRootInput{WorkDir: workDir})
	if err != nil {
		return fmt.Errorf("resolve Pi agent root: %w", err)
	}
	global, project := filepath.Join(agentRoot, "mcp.json"), filepath.Join(workDir, ".pi", "mcp.json")
	if !(scope == target.ScopeProject && selectedPath == project || scope == target.ScopeGlobal && selectedPath == global) {
		return fmt.Errorf("managed Pi MCP path differs from its recorded scope's agent/project root")
	}
	globalKey, err := mutation.CanonicalDirectoryEntryKey(global)
	if err != nil {
		return fmt.Errorf("Pi global config address cannot be observed: %w", err)
	}
	projectKey, err := mutation.CanonicalDirectoryEntryKey(project)
	if err != nil {
		return fmt.Errorf("Pi project config address cannot be observed: %w", err)
	}
	if globalKey == projectKey {
		return fmt.Errorf("Pi global and project config paths must be distinct")
	}
	return nil
}
