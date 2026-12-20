package host

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestMCPEntryIdentifiesAliasedRoots(t *testing.T) {
	for _, present := range []bool{false, true} {
		for _, ancestor := range []bool{false, true} {
			t.Run(fmt.Sprintf("present=%t/ancestor=%t", present, ancestor), func(t *testing.T) {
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
				projectPath := filepath.Join(projectRoot, "mcp.json")
				if present {
					writePiConfig(t, projectPath, "{}")
				}
				project := ObserveEntry(projectPath, nil)
				agent := ObserveEntry(filepath.Join(agentRoot, "mcp.json"), nil)
				if project.Key == "" || project.Key != agent.Key {
					t.Fatal("one physical entry must have one address")
				}
			})
		}
	}
}

func TestMCPEntryRetainsDistinctNames(t *testing.T) {
	root := t.TempDir()
	globalPath, projectPath := filepath.Join(root, "agent", "mcp.json"), filepath.Join(root, "project", ".pi", "mcp.json")
	check := func() {
		t.Helper()
		global, project := ObserveEntry(globalPath, nil), ObserveEntry(projectPath, nil)
		if global.Key == "" || project.Key == "" || global.Key == project.Key {
			t.Fatal("distinct directory entries were not identified")
		}
	}
	check()
	writePiConfig(t, globalPath, "{}")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(globalPath, projectPath); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	check()
}
