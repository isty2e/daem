package host

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestPiMCPDestinationRefusesAliasedRoots(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
		for _, present := range []bool{false, true} {
			for _, ancestor := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/present=%t/ancestor=%t", scope, present, ancestor), func(t *testing.T) {
					root := t.TempDir()
					workDir := filepath.Join(root, "project")
					projectRoot := filepath.Join(workDir, ".pi")
					if err := os.MkdirAll(projectRoot, 0o700); err != nil {
						t.Fatal(err)
					}
					link := filepath.Join(root, "alias")
					linkTarget, agentRoot := projectRoot, link
					if ancestor {
						linkTarget, agentRoot = workDir, filepath.Join(link, ".pi")
					}
					if err := os.Symlink(linkTarget, link); err != nil {
						t.Skipf("directory symlinks unavailable: %v", err)
					}
					if present {
						writePiConfig(t, filepath.Join(projectRoot, "mcp.json"), `{"mcpServers":{"context7":{"command":"node"}}}`)
					}
					selected := filepath.Join(agentRoot, "mcp.json")
					if scope == target.ScopeProject {
						selected = filepath.Join(projectRoot, "mcp.json")
					}

					t.Setenv("PI_CODING_AGENT_DIR", agentRoot)
					if err := ValidatePiMCPDestination(scope, workDir, selected); err == nil {
						t.Fatal("one physical entry admitted at both scopes")
					}
				})
			}
		}
	}
}

func TestPiMCPDestinationRetainsDistinctDirectoryEntries(t *testing.T) {
	root := t.TempDir()
	workDir, agentRoot := filepath.Join(root, "project"), filepath.Join(root, "agent")
	t.Setenv("PI_CODING_AGENT_DIR", agentRoot)
	globalPath, projectPath := filepath.Join(agentRoot, "mcp.json"), filepath.Join(workDir, ".pi", "mcp.json")
	for _, scope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
		selected := globalPath
		if scope == target.ScopeProject {
			selected = projectPath
		}
		if err := ValidatePiMCPDestination(scope, workDir, filepath.Join(root, "other")); err == nil {
			t.Fatal("wrong destination accepted")
		}
		if err := ValidatePiMCPDestination(scope, workDir, selected); err != nil {
			t.Fatalf("distinct missing config entries refused: %v", err)
		}
	}

	writePiConfig(t, globalPath, `{"mcpServers":{}}`)
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(globalPath, projectPath); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	if err := ValidatePiMCPDestination(target.ScopeGlobal, workDir, globalPath); err != nil {
		t.Fatalf("different directory entries were conflated by shared file content: %v", err)
	}
}
