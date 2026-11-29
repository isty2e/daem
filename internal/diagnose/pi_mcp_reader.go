package diagnose

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	mcphost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	"github.com/isty2e/daem/internal/assurance/observe/pipackage"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/findings"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
	"golang.org/x/mod/semver"
)

// PiMCPReaderChecks reports passive reader evidence for the selected shared
// declarations. These checks do not qualify a runtime or a file mutation.
func PiMCPReaderChecks(ctx context.Context, workDir string, projectAllowed bool, servers []desiredmcp.Server, selection targetselection.Selection) []findings.Check {
	if !selection.Includes(target.TargetPi) {
		return nil
	}
	var names []string
	scope := target.ScopeProject
	for _, server := range servers {
		for _, binding := range server.Bindings() {
			if binding.Target() == target.TargetPi && binding.Backend() == desiredmcp.BackendShared {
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

	checks := []findings.Check{piBuiltinVersionCheck(ctx)}
	builtin, adapter, err := mcphost.ObservePiMCPSelection(ctx, workDir, agentRoot, projectAllowed)
	switch {
	case errors.Is(err, profile.ErrPiNativeAdapterConfigured) || adapter:
		checks = append(checks, findings.WarnCheck("pi_mcp_reader_selection", "Pi settings refer to the Adapter; settings do not show which MCP reader is active"))
	case err != nil:
		checks = append(checks, findings.SkippedCheck("pi_mcp_reader_selection", "selection cannot be determined from the Pi settings"))
	}
	if err == nil {
		enabled, known := builtin.BuiltinEnabled(scope)
		if known && !enabled {
			checks = append(checks, findings.WarnCheck("pi_mcp_builtin_selection", "the Pi settings exclude the builtin MCP reader for this context"))
		} else if !known {
			checks = append(checks, findings.SkippedCheck("pi_mcp_builtin_selection", "builtin MCP selection could not be determined from the Pi settings"))
		}
	}
	checks = append(checks, piAdapterVersionChecks(ctx, workDir, agentRoot, projectAllowed)...)
	if projectAllowed {
		checks = append(checks, piMCPScopeOverlapChecks(ctx, workDir, agentRoot, names)...)
	}
	return checks
}

func piBuiltinVersionCheck(ctx context.Context) findings.Check {
	const check = "pi_mcp_builtin_version"
	version := piExecutablePackageVersion(ctx)
	if version == "" {
		return findings.SkippedCheck(check, "no version was observed in installed package metadata for pi on PATH")
	}
	if !profile.ObservePiMCPVersion(version).NativeCompatible() {
		return findings.WarnCheck(check, fmt.Sprintf("the Pi package on PATH reports %s, outside the legacy builtin qualification range (stable >=1.0.2 and <2.0.0)", version))
	}
	return findings.OKCheck(check, fmt.Sprintf("the Pi package on PATH reports %s; this does not show whether MCP is active", version))
}

func piExecutablePackageVersion(ctx context.Context) string {
	path, err := exec.LookPath("pi")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	executable, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	parent := filepath.Dir(executable)
	for _, root := range []string{parent, filepath.Dir(parent)} {
		content, exists, err := filesnapshot.ReadRegularFileContext(ctx, filepath.Join(root, "package.json"), 1<<20)
		if err != nil || !exists || jsonstrict.ValidateContext(ctx, content, "Pi package metadata", 16) != nil {
			continue
		}
		var metadata struct {
			Name    string            `json:"name"`
			Version string            `json:"version"`
			Bin     map[string]string `json:"bin"`
		}
		if json.Unmarshal(content, &metadata) != nil ||
			(metadata.Name != "@earendil-works/pi-coding-agent" && metadata.Name != "@mariozechner/pi-coding-agent") ||
			metadata.Bin["pi"] == "" || filepath.Join(root, metadata.Bin["pi"]) != executable || !admittedDiagnosticVersion(metadata.Version) {
			continue
		}
		return metadata.Version
	}
	return ""
}

func admittedDiagnosticVersion(version string) bool {
	return len(version) <= 96 && semver.IsValid("v"+version)
}

func piAdapterVersionChecks(ctx context.Context, workDir, agentRoot string, projectAllowed bool) []findings.Check {
	var checks []findings.Check
	for _, scope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
		if scope == target.ScopeProject && !projectAllowed {
			continue
		}
		inventory, err := pipackage.ReadSettings(pipackage.SettingsInput{ConfigRoot: agentRoot, WorkDir: workDir, ProjectRoot: workDir, Scope: scope})
		if err != nil {
			continue
		}
		entries, err := inventory.Entries()
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Source() != "npm:pi-mcp-adapter" && !strings.HasPrefix(entry.Source(), "npm:pi-mcp-adapter@") {
				continue
			}
			checks = append(checks, piAdapterVersionCheck(ctx, inventory, entry.Source()))
			break
		}
	}
	return checks
}

func piAdapterVersionCheck(ctx context.Context, inventory pipackage.Inventory, ref string) findings.Check {
	name := "pi_mcp_adapter_version_" + string(inventory.Scope())
	unobserved := findings.SkippedCheck(name, "no version was observed in the selected Pi package's installation metadata")
	source, err := desiredextension.NewSourceRef(desiredextension.SourceKindHostSource, ref)
	if err != nil {
		return unobserved
	}
	key, err := desiredextension.NewCarrierKey(desiredextension.CarrierPiPackage, target.TargetPi, inventory.Scope(), source)
	if err != nil {
		return unobserved
	}
	carrier, err := extensiontopology.NewCarrier(key)
	if err != nil {
		return unobserved
	}
	observed := pipackage.ObserveNPMVersion(ctx, inventory, carrier)
	if observed.State() != pipackage.VersionExact || !admittedDiagnosticVersion(observed.Version()) {
		return unobserved
	}
	if !profile.PiMCPAdapterVersionVerified(observed.Version()) {
		return findings.WarnCheck(name, fmt.Sprintf("pi-mcp-adapter %s is outside the legacy qualification range (stable >=2.13.0 and <3.0.0)", observed.Version()))
	}
	return findings.OKCheck(name, fmt.Sprintf("installed pi-mcp-adapter metadata reports %s; this does not show whether it is active", observed.Version()))
}

func piMCPScopeOverlapChecks(ctx context.Context, workDir, agentRoot string, names []string) []findings.Check {
	global := piMCPEntriesForDiagnostics(ctx, filepath.Join(agentRoot, "mcp.json"))
	project := piMCPEntriesForDiagnostics(ctx, filepath.Join(workDir, ".pi", "mcp.json"))
	var checks []findings.Check
	for _, name := range names {
		if global[name] != nil && project[name] != nil {
			checks = append(checks, findings.WarnCheck("pi_mcp_scope_overlap", fmt.Sprintf("server %q appears in both the agent-root and project mcp.json; the reader and project trust determine which settings are used", name)))
		}
	}
	return checks
}

func piMCPEntriesForDiagnostics(ctx context.Context, path string) map[string]json.RawMessage {
	content, exists, err := filesnapshot.ReadRegularFileContext(ctx, path, 1<<20)
	if err != nil || !exists || jsonstrict.ValidateContext(ctx, content, "Pi MCP config", 64) != nil {
		return nil
	}
	var document struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(content, &document) != nil {
		return nil
	}
	return document.Servers
}
