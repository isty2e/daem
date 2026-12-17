package declaration_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/declaration"
	declarationcodec "github.com/isty2e/daem/internal/declaration/codec"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
)

func TestMCPServerRejectsRemovedBackendByPresence(t *testing.T) {
	for _, selected := range []string{"pi", "codex"} {
		recipe := fmt.Sprintf(`version = 1
targets = [%q]
[[mcp_server]]
name = "demo"
transport = "stdio"
command = "node"
`, selected)
		exclusion := fmt.Sprintf(`[[unmanaged]]
resources = ["mcp-server/demo"]
scope = "project"
targets = [%q]
`, selected)
		if _, err := declarationmanifest.Decode([]byte(recipe + exclusion)); err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{`""`, `"adapter"`, `"native"`, `"shared"`, `"sensitive-value"`, `false`, `{ key = "sensitive-value" }`} {
			for _, suffix := range []string{"", exclusion} {
				input := []byte(recipe + `"backend" = ` + value + "\n" + suffix)
				_, manifestErr := declarationmanifest.Decode(input)
				_, headerErr := declaration.DecodeManifestHeader(input)
				_, scanErr := declarationcodec.ScanMCPServerBlocks(input)
				for _, err := range []error{manifestErr, headerErr, scanErr} {
					var key declaration.UnknownManifestKeyError
					if !errors.As(err, &key) || !strings.Contains(err.Error(), "mcp_server.backend") ||
						!strings.Contains(err.Error(), "remove") || !strings.Contains(err.Error(), "daem lock") ||
						strings.Contains(err.Error(), "sensitive-value") {
						t.Fatalf("%s/%s: %v", selected, value, err)
					}
					if line, _, ok := key.Position(); !ok || line != 7 {
						t.Fatalf("removed key position = %d, %v", line, ok)
					}
				}
			}
		}
	}
}
