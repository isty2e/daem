package diagnose

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"

	mcphost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/findings"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

// PiMCPReaderChecks reports passive reader evidence for the selected Pi
// declarations. These checks do not qualify a runtime or a file mutation.
func PiMCPReaderChecks(ctx context.Context, workDir string, projectAllowed bool, servers []desiredmcp.Server, selection targetselection.Selection) []findings.Check {
	if !selection.Includes(target.TargetPi) {
		return nil
	}
	var names []string
	scope := target.ScopeProject
	for _, server := range servers {
		for _, binding := range server.Bindings() {
			if binding.Target() == target.TargetPi {
				names = append(names, server.ID().Name())
				if binding.Scope() == target.ScopeGlobal {
					scope = target.ScopeGlobal
				}
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	names = slices.Compact(names)
	agentRoot, err := pihostpath.ResolveAgentRoot(pihostpath.AgentRootInput{WorkDir: workDir})
	if err != nil {
		return []findings.Check{findings.SkippedCheck("pi_mcp_reader_selection", "the selected Pi agent root could not be observed")}
	}

	var checks []findings.Check
	builtin, adapter, err := mcphost.ObservePiMCPSelection(ctx, workDir, agentRoot, projectAllowed)
	if adapter {
		checks = append(checks, findings.WarnCheck("pi_mcp_reader_selection", "Pi settings refer to the Adapter; settings do not show which MCP reader is active; check /mcp in the Pi session"))
	}
	if err != nil {
		name := "pi_mcp_reader_selection"
		if adapter {
			name = "pi_mcp_builtin_selection"
		}
		checks = append(checks, findings.SkippedCheck(name, "selection cannot be determined from the Pi settings"))
	} else {
		enabled, known := builtin.BuiltinEnabled(scope)
		if known && !enabled {
			checks = append(checks, findings.WarnCheck("pi_mcp_builtin_selection", "the Pi settings exclude the builtin MCP reader for this context; check /mcp in the Pi session"))
		} else if !known {
			checks = append(checks, findings.SkippedCheck("pi_mcp_builtin_selection", "builtin MCP selection could not be determined from the Pi settings"))
		}
	}
	if projectAllowed {
		checks = append(checks, piMCPScopeOverlapChecks(ctx, workDir, agentRoot, names)...)
	}
	return checks
}

func piMCPScopeOverlapChecks(ctx context.Context, workDir, agentRoot string, names []string) []findings.Check {
	global, globalKnown := piMCPEntriesForDiagnostics(ctx, filepath.Join(agentRoot, "mcp.json"))
	project, projectKnown := piMCPEntriesForDiagnostics(ctx, filepath.Join(workDir, ".pi", "mcp.json"))
	if !globalKnown || !projectKnown {
		return []findings.Check{findings.SkippedCheck("pi_mcp_scope_overlap", "cannot compare the agent-root and project mcp.json files")}
	}
	var checks []findings.Check
	for _, name := range names {
		if global[name] != nil && project[name] != nil {
			checks = append(checks, findings.WarnCheck("pi_mcp_scope_overlap", fmt.Sprintf("server %q appears in both the agent-root and project mcp.json; the reader and project trust determine which settings are used; check /mcp in the Pi session", name)))
		}
	}
	return checks
}

func piMCPEntriesForDiagnostics(ctx context.Context, path string) (map[string]json.RawMessage, bool) {
	content, exists, err := filesnapshot.ReadRegularFileContext(ctx, path, 1<<20)
	if err != nil || !exists {
		return nil, err == nil
	}
	var document map[string]json.RawMessage
	if jsonstrict.ValidateContext(ctx, content, "Pi MCP config", 64) != nil || json.Unmarshal(content, &document) != nil || document == nil {
		return nil, false
	}
	raw, exists := document["mcpServers"]
	if !exists {
		return nil, true
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil, false
	}
	return entries, true
}
