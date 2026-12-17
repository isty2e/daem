package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestPiConfiguredAdapterRequiresNoHostQueries(t *testing.T) {
	for _, entry := range []string{
		`"npm:pi-mcp-adapter@2.15.0"`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","extensions":[]}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","extensions":["-index.ts"]}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","autoload":false,"extensions":[]}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","autoload":false,"extensions":["-index.ts"]}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","extensions":["**/*.ts"]}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","extensions":null}`,
		`{"source":"npm:pi-mcp-adapter@2.15.0","extensions":[]},"npm:pi-mcp-adapter@2.13.0"`,
		`{"source":"git:git@GiThUb.CoM:nicobailon/pi-mcp-adapter.git","autoload":false,"extensions":[]}`,
	} {
		for _, scope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
			t.Run(entry+"/"+string(scope), func(t *testing.T) {
				workDir, agentRoot := t.TempDir(), t.TempDir()
				log := installPiQueryCanary(t)
				base := agentRoot
				if scope == target.ScopeProject {
					base = filepath.Join(workDir, ".pi")
				}
				writePiConfig(t, filepath.Join(base, "settings.json"), `{"npmCommand":["npm","install"],"packages":[`+entry+`]}`)
				_, adapter, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true)
				if err != nil || !adapter {
					t.Fatalf("configured intent = %v", err)
				}
				assertPiQueryNotCalled(t, log)
			})
		}
	}
}

func installPiQueryCanary(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "queries.txt")
	t.Setenv("PATH", bin)
	t.Setenv("DAEM_PI_QUERY_LOG", log)
	for _, name := range []string{"pi", "npm", "pnpm", "bun"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$DAEM_PI_QUERY_LOG\"\nexit 97\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return log
}

func assertPiQueryNotCalled(t *testing.T, log string) {
	t.Helper()
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("unexpected host package query: %v", err)
	}
}

func writePiConfig(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
