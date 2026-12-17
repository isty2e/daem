package host

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestPiSettingsIdentifyGitAdapterSources(t *testing.T) {
	for _, source := range []string{
		"git:github.com/nicobailon/pi-mcp-adapter",
		"git:github.com/nicobailon/pi-mcp-adapter@v2.13.0",
		"git:github:nicobailon/pi-mcp-adapter@main",
		"https://github.com/nicobailon/pi-mcp-adapter.git",
		"https://GITHUB.COM/nicobailon/pi-mcp-adapter.git",
		"http://GitHub.Com/nicobailon/pi-mcp-adapter.git",
		"ssh://git@GiThUb.CoM/nicobailon/pi-mcp-adapter.git@main",
		"git:GITHUB.COM/nicobailon/pi-mcp-adapter@main",
		"git://github.com/nicobailon/pi-mcp-adapter.git",
		"git://GITHUB.COM/nicobailon/pi-mcp-adapter.git",
		"git:ssh://git@github.com/nicobailon/pi-mcp-adapter.git@main",
		"git:git@github.com:nicobailon/pi-mcp-adapter.git",
		"git:git@GiThUb.CoM:nicobailon/pi-mcp-adapter.git",
	} {
		for _, filtered := range []bool{false, true} {
			for _, packageScope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
				t.Run(fmt.Sprintf("%s/%s/filtered=%t", source, packageScope, filtered), func(t *testing.T) {
					workDir, agentRoot := t.TempDir(), t.TempDir()
					log := installPiQueryCanary(t)
					base := agentRoot
					if packageScope == target.ScopeProject {
						base = filepath.Join(workDir, ".pi")
					}
					var entry any = source
					if filtered {
						entry = map[string]any{"source": source, "extensions": []string{}}
					}
					wire, err := json.Marshal(map[string]any{"packages": []any{entry}})
					if err != nil {
						t.Fatal(err)
					}
					writePiConfig(t, filepath.Join(base, "settings.json"), string(wire))

					_, adapter, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true)
					if err != nil || !adapter {
						t.Fatalf("known Git Adapter observation = %v", err)
					}
					assertPiQueryNotCalled(t, log)
				})
			}
		}
	}
}

func TestPiSettingsDistinguishUnobservableGitAdapterSource(t *testing.T) {
	workDir, agentRoot := t.TempDir(), t.TempDir()
	for _, source := range []string{"git:nicobailon/pi-mcp-adapter", "http://localhost/adapter"} {
		writePiConfig(t, filepath.Join(agentRoot, "settings.json"), `{"packages":["`+source+`"]}`)
		_, adapter, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true)
		if err == nil || adapter {
			t.Fatalf("unobservable Git source %s: Adapter=%t, err=%v", source, adapter, err)
		}
	}
}

func TestPiLocalAdapterIntentUsesMetadataAndSettingsBase(t *testing.T) {
	for _, test := range []struct {
		name, spelling, metadata string
		adapter, unavailable     bool
	}{
		{"renamed absolute checkout", "absolute", `{"name":"pi-mcp-adapter","pi":{"extensions":["index.ts"]}}`, true, false},
		{"relative checkout", "relative", `{"name":"pi-mcp-adapter"}`, true, false},
		{"file URL checkout", "url", `{"name":"pi-mcp-adapter"}`, true, false},
		{"tilde checkout", "tilde", `{"name":"pi-mcp-adapter"}`, true, false},
		{"direct file bypasses empty filter", "file", `{"name":"pi-mcp-adapter"}`, true, false},
		{"basename is not package intent", "basename", `{"name":"unrelated-extension"}`, false, false},
		{"malformed present metadata", "absolute", `{"name":`, false, true},
		{"ambiguous metadata", "absolute", `{"name":"pi-mcp-adapter","name":"unrelated-extension"}`, false, true},
		{"unlabelled custom extension", "file", `{}`, false, false},
		{"missing package", "missing", "", false, false},
	} {
		for _, packageScope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
			t.Run(test.name+"/"+string(packageScope), func(t *testing.T) {
				workDir, agentRoot, home := t.TempDir(), t.TempDir(), t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				base := agentRoot
				if packageScope == target.ScopeProject {
					base = filepath.Join(workDir, ".pi")
				}
				packageRoot := filepath.Join(base, "renamed checkout")
				if test.spelling == "basename" {
					packageRoot = filepath.Join(base, "pi-mcp-adapter")
				} else if test.spelling == "tilde" {
					packageRoot = filepath.Join(home, "renamed checkout")
				}
				if test.metadata != "" {
					writePiConfig(t, filepath.Join(packageRoot, "package.json"), test.metadata)
					writePiConfig(t, filepath.Join(packageRoot, "index.ts"), "export {};\n")
				}
				source := packageRoot
				switch test.spelling {
				case "relative":
					source = "./renamed checkout"
				case "url":
					urlPath := filepath.ToSlash(packageRoot)
					if filepath.VolumeName(packageRoot) != "" {
						urlPath = "/" + urlPath
					}
					source = (&url.URL{Scheme: "file", Path: urlPath}).String()
				case "tilde":
					source = "~/renamed checkout"
				case "file":
					source = filepath.Join(packageRoot, "index.ts")
				}
				entry := map[string]any{"source": source, "extensions": []string{}}
				wire, err := json.Marshal(map[string]any{"packages": []any{entry}})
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
