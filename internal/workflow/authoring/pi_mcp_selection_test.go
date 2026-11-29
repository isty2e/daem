package authoring

import (
	"fmt"
	"testing"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
)

func TestPiMCPAuthoringUsesSharedFormWithoutChangingProviderIntent(t *testing.T) {
	for _, source := range []string{"", "npm:pi-mcp-adapter@3.0.0-rc.1"} {
		t.Run(source, func(t *testing.T) {
			original := "version = 1\ntargets = [\"pi\"]\n"
			if source != "" {
				original += "\n" + piProviderExtensionBlock("adapter", "project", source)
			}
			request := AddMCPServerRequest{Name: "context7", Targets: []string{"pi"}, Scope: "project", Command: "node"}
			change, err := BuildAddMCPServerChange(ManifestDocument{Content: []byte(original)}, request)
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := declarationmanifest.Decode(change.Content)
			if err != nil {
				t.Fatal(err)
			}
			if servers := resolved.MCPServers(); len(servers) != 1 || servers[0].Bindings()[0].Backend() != desiredmcp.BackendShared {
				t.Fatalf("unexpected declarations: %s", change.Content)
			}
			extensions := resolved.Extensions()
			if source == "" && len(extensions) != 0 || source != "" && (len(extensions) != 1 || extensions[0].Source().Ref() != source) {
				t.Fatalf("add changed provider intent: %s", change.Content)
			}
			repeat, err := BuildAddMCPServerChange(ManifestDocument{Content: change.Content}, request)
			if err != nil || string(repeat.Content) != string(change.Content) {
				t.Fatalf("repeating shared add changed its declaration: %v", err)
			}
		})
	}
}

func TestPiMCPAuthoringKeepsLegacyCohortAndBoundsAnImplicitProvider(t *testing.T) {
	for _, backend := range []desiredmcp.Backend{desiredmcp.BackendAdapter, desiredmcp.BackendNative} {
		t.Run(string(backend), func(t *testing.T) {
			original := fmt.Sprintf(`version = 1
targets = ["pi"]

[[mcp_server]]
name = "previous"
scope = "project"
transport = "stdio"
backend = %q
command = "node"
`, backend)
			change, err := BuildAddMCPServerChange(ManifestDocument{Content: []byte(original)}, AddMCPServerRequest{
				Name: "context7", Targets: []string{"pi"}, Scope: "project", Command: "node",
			})
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := declarationmanifest.Decode(change.Content)
			if err != nil {
				t.Fatal(err)
			}
			for _, server := range resolved.MCPServers() {
				if server.Bindings()[0].Backend() != backend {
					t.Fatalf("add switched an existing Pi context: %s", change.Content)
				}
			}
			if extensions := resolved.Extensions(); backend == desiredmcp.BackendAdapter && (len(extensions) != 1 || extensions[0].Source().Ref() != "npm:pi-mcp-adapter@^2.13.0") {
				t.Fatalf("legacy Adapter default was not bounded: %s", change.Content)
			} else if backend == desiredmcp.BackendNative && len(extensions) != 0 {
				t.Fatalf("Native add declared a new package: %s", change.Content)
			}
		})
	}
}
