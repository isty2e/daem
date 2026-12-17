package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

const independentOpenCodeServer = `
[[mcp_server]]
name = "independent"
targets = ["opencode"]
scope = "project"
transport = "stdio"
command = "fixture-server"
`

func TestPiMCPStatusSeparatesFileEvidenceFromReaderSettings(t *testing.T) {
	for _, test := range []struct{ name, settings string }{
		{"excluded builtin", `{"extensions":["!builtin:mcp"]}`},
		{"configured Adapter", `{"packages":["npm:pi-mcp-adapter@4.0.0"]}`},
		{"unavailable settings", `{"credential":"private-fixture",`},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newMCPCLIProject(t)
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, "agent"))
			log := installPiVersionFixture(t, p.root, "4.2.0")
			testkit.WriteFile(t, p.root, "daem.toml", piMCPManifest("project")+independentOpenCodeServer)
			testkit.WriteFile(t, p.root, ".pi/settings.json", test.settings)
			runMCPLock(t, p)
			runMCPCLIExpect(t, 0, "publish both files", "apply", "--manifest", p.manifestPath, "--yes")
			for _, broken := range []bool{false, true} {
				if broken {
					testkit.WriteFile(t, p.root, ".pi/mcp.json", `{"private-fixture":`)
				}
				human := runMCPCLIExpect(t, 0, "human status", "status", "--manifest", p.manifestPath)
				if !strings.Contains(human, "context7") || !strings.Contains(human, "independent") || strings.Contains(human, "private-fixture") {
					t.Fatalf("unsafe or incomplete human status: %s", human)
				}
				code := 0
				if broken {
					code = 1
				}
				output := runMCPCLIExpect(t, code, "file check", "status", "--check", "--json", "--manifest", p.manifestPath)
				report := clijson.DecodePlan(t, []byte(output))
				if report.HasErrors != broken || *report.CheckClean == broken || len(report.MCPStatuses) != 2 || strings.Contains(output, "private-fixture") || strings.Contains(output, "current_provider_version") {
					t.Fatalf("wrong file assessment: %s", output)
				}
				assertEveryMCPJSONDimension(t, report, "host_prerequisite", "not_applicable", "")
				assertEveryMCPJSONDimension(t, report, "provider_prerequisite", "not_applicable", "")
				assertEveryMCPJSONDimension(t, report, "effective_shadowing", "unobserved", "EFFECTIVE_OBSERVER_UNSUPPORTED")
				for _, action := range report.Actions {
					if action.Target == "opencode" && action.Kind != "noop" {
						t.Fatalf("unrelated target changed: %+v", action)
					}
				}
			}
			runMCPCLIExpect(t, 0, "independent target is clean", "status", "--manifest", p.manifestPath, "--check", "--target", "opencode")
			runMCPCLIExpect(t, 1, "invalid file still blocks publication", "apply", "--manifest", p.manifestPath, "--yes", "--json")
			testkit.AssertFileContent(t, filepath.Join(p.root, ".pi/settings.json"), test.settings)
			testkit.AssertFileContent(t, filepath.Join(p.root, ".pi/mcp.json"), `{"private-fixture":`)
			testkit.AssertPathMissing(t, log)
		})
	}
}

func TestPiMCPInvalidSelectedEntryIsNotRewritten(t *testing.T) {
	const valid = `{"mcpServers":{"context7":{"command":"node","args":["server.js"],"env":{"TOKEN":"${SOURCE_TOKEN}"}}}}`
	for _, test := range []struct{ name, content string }{
		{"JSONC", "// comment\n" + valid},
		{"alternate map", strings.Replace(valid, "mcpServers", "mcp-servers", 1)},
		{"unsupported field", strings.Replace(valid, `"command"`, `"cwd":"./other","command"`, 1)},
		{"malformed option", strings.Replace(valid, `"command"`, `"disabled":"false","command"`, 1)},
		{"transport", strings.Replace(valid, `"command"`, `"type":"http","command"`, 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newMCPCLIProject(t)
			testkit.WriteFile(t, p.root, "daem.toml", piMCPManifest("project"))
			testkit.WriteFile(t, p.root, ".pi/mcp.json", test.content)
			runMCPLock(t, p)
			runMCPCLIExpect(t, 1, "refuse unsafe adoption", "apply", "--manifest", p.manifestPath, "--manage-existing", "--yes", "--json")
			testkit.AssertFileContent(t, filepath.Join(p.root, ".pi/mcp.json"), test.content)
			testkit.AssertPathMissing(t, filepath.Join(p.root, ".daem/state.json"))
		})
	}
}
