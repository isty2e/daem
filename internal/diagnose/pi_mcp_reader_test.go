package diagnose

import (
	"os"
	"path/filepath"
	"testing"

	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/target"
)

func TestPiMCPReaderChecksOnlyReportSelectedPassiveEvidence(t *testing.T) {
	workDir, agent, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	t.Setenv("PATH", bin)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(bin, "invoked")
	write(filepath.Join(bin, "pi"), "#!/bin/sh\necho called > \""+log+"\"\n")
	write(filepath.Join(bin, "package.json"), `{"name":"@earendil-works/pi-coding-agent","version":"9.0.0","bin":{"pi":"pi"}}`)
	servers := []desiredmcp.Server{prerequisiteMCPServerWith(t, "demo", target.TargetPi, target.ScopeProject, "node", nil, nil)}
	check := func(projectAllowed bool) []findings.Check {
		return PiMCPReaderChecks(t.Context(), workDir, projectAllowed, servers, mustPrerequisiteSelection(t, "pi"))
	}
	if checks := check(true); len(checks) != 0 {
		t.Fatalf("missing settings or version produced checks: %v", checks)
	}
	write(filepath.Join(agent, "settings.json"), `{"packages":["npm:pi-mcp-adapter@3.0.0-alpha"]}`)
	write(filepath.Join(workDir, ".pi", "settings.json"), `{"extensions":["-builtin:mcp"]}`)
	write(filepath.Join(agent, "mcp.json"), `{"mcpServers":{"demo":{}}}`)
	project := filepath.Join(workDir, ".pi", "mcp.json")
	write(project, `{"mcpServers":{"Demo":{}}}`)
	if checks := check(true); len(checks) != 2 {
		t.Fatalf("unexpected checks: %v", checks)
	}
	write(project, `{"mcpServers":{"demo":{}}}`)
	checks := check(true)
	assertPrerequisiteWarnContains(t, checks, "pi_mcp_reader_selection", "Adapter")
	assertPrerequisiteWarnContains(t, checks, "pi_mcp_builtin_selection", "exclude")
	assertPrerequisiteWarnContains(t, checks, "pi_mcp_scope_overlap", "demo")
	if len(checks) != 3 || len(check(false)) != 1 {
		t.Fatalf("unexpected checks: %v", checks)
	}
	if got := PiMCPReaderChecks(t.Context(), workDir, true, servers, mustPrerequisiteSelection(t, "codex")); len(got) != 0 {
		t.Fatalf("unselected Pi checks: %v", got)
	}
	write(project, `{"mcpServers":null}`)
	write(filepath.Join(workDir, ".pi", "settings.json"), `{`)
	checks = check(true)
	assertPrerequisiteWarnContains(t, checks, "pi_mcp_reader_selection", "Adapter")
	if assertPrerequisiteCheck(t, checks, "pi_mcp_scope_overlap").Status != findings.CheckSkipped {
		t.Fatalf("unavailable scope evidence: %v", checks)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("Pi invocation: %v", err)
	}
}
