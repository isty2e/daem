package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestPiLinkedLocalSourceRetainsBothMetadataContexts(t *testing.T) {
	for _, test := range []struct {
		name, link, configuredMetadata, targetMetadata string
		adapter, unavailable                           bool
	}{
		{"target Adapter", "file", `{}`, `{"name":"pi-mcp-adapter"}`, true, false},
		{"configured Adapter", "file", `{"name":"pi-mcp-adapter"}`, `{"name":"unrelated"}`, true, false},
		{"malformed target", "file", `{}`, `{"name":`, false, true},
		{"malformed configured", "file", `{"name":`, `{"name":"unrelated"}`, false, true},
		{"relative target", "relative", `{}`, `{"name":"pi-mcp-adapter"}`, true, false},
		{"chained file", "chain", `{}`, `{"name":"pi-mcp-adapter"}`, true, false},
		{"directory link", "directory", `{}`, `{"name":"pi-mcp-adapter"}`, true, false},
		{"unrelated names", "file", `{"name":"unrelated"}`, `{"name":"another"}`, false, false},
		{"absent metadata", "file", "", "", false, false},
		{"name-free target", "file", `{}`, `{}`, false, false},
		{"dangling file", "missing", `{}`, `{"name":"pi-mcp-adapter"}`, false, false},
	} {
		for _, field := range []string{"packages", "extensions"} {
			for _, settingsScope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
				t.Run(test.name+"/"+field+"/"+string(settingsScope), func(t *testing.T) {
					workDir, agentRoot, targetRoot := t.TempDir(), t.TempDir(), t.TempDir()
					base := agentRoot
					if settingsScope == target.ScopeProject {
						base = filepath.Join(workDir, ".pi")
					}
					configuredRoot := filepath.Join(base, "links")
					if err := os.MkdirAll(configuredRoot, 0o755); err != nil {
						t.Fatal(err)
					}
					if test.configuredMetadata != "" {
						writePiConfig(t, filepath.Join(configuredRoot, "package.json"), test.configuredMetadata)
					}
					if test.targetMetadata != "" {
						writePiConfig(t, filepath.Join(targetRoot, "package.json"), test.targetMetadata)
					}
					entry := filepath.Join(targetRoot, "index.ts")
					if test.link != "missing" {
						writePiConfig(t, entry, "export {};\n")
					}
					link := filepath.Join(configuredRoot, "link.ts")
					switch test.link {
					case "directory":
						entry = targetRoot
					case "relative":
						var err error
						entry, err = filepath.Rel(configuredRoot, entry)
						if err != nil {
							t.Fatal(err)
						}
					case "chain":
						hop := filepath.Join(configuredRoot, "hop.ts")
						if err := os.Symlink(entry, hop); err != nil {
							t.Skipf("file symlink unavailable: %v", err)
						}
						entry = hop
					}
					if err := os.Symlink(entry, link); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
					wire, err := json.Marshal(map[string][]string{field: {link}})
					if err != nil {
						t.Fatal(err)
					}
					writePiConfig(t, filepath.Join(base, "settings.json"), string(wire))

					_, adapter, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true)
					if adapter != test.adapter || (err != nil) != test.unavailable {
						t.Fatalf("Adapter=%t, err=%v; want Adapter=%t unavailable=%t", adapter, err, test.adapter, test.unavailable)
					}
				})
			}
		}
	}
}

func TestPiPackageLocalSpellingsDoNotBecomeGitCarriers(t *testing.T) {
	for _, source := range []string{
		"builtin:fixture/index.ts", "http:fixture/index.ts", "https:fixture/index.ts", "ssh:fixture/index.ts",
		"github:nicobailon/pi-mcp-adapter", "git+https://github.com/nicobailon/pi-mcp-adapter.git",
	} {
		t.Run(source, func(t *testing.T) {
			if filepath.Separator == '\\' {
				t.Skip("colon is not a native Windows filename")
			}
			workDir, agentRoot := t.TempDir(), t.TempDir()
			local := filepath.Join(agentRoot, source)
			writePiConfig(t, local, "export {};\n")
			writePiConfig(t, filepath.Join(filepath.Dir(local), "package.json"), `{"name":"pi-mcp-adapter"}`)
			wire, err := json.Marshal(map[string][]string{"packages": {source}})
			if err != nil {
				t.Fatal(err)
			}
			writePiConfig(t, filepath.Join(agentRoot, "settings.json"), string(wire))

			if _, adapter, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true); err != nil || !adapter {
				t.Fatal("host-local package spelling bypassed Adapter metadata")
			}
		})
	}
}
