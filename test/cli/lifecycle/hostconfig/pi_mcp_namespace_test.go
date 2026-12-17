package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestPiMCPInsertionDependsOnTheFinalNamespace(t *testing.T) {
	for _, scenario := range []struct {
		name         string
		rename, late bool
	}{
		{"unmanaged", false, false},
		{"late unmanaged", false, true},
		{"deferred removal", true, false},
		{"late deferred removal", true, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			p := newMCPCLIProject(t)
			manifest := func(name string) string { return strings.Replace(piMCPManifest("project"), "context7", name, 1) }
			write := func(body string) {
				t.Helper()
				testkit.WriteFile(t, p.root, "daem.toml", body)
				runMCPLock(t, p)
			}
			run := func(args ...string) string {
				t.Helper()
				return runMCPCLIExpect(t, 0, "Pi MCP namespace", append(args, "--manifest", p.manifestPath, "--json")...)
			}
			path := filepath.Join(p.root, ".pi/mcp.json")
			var prior string
			if scenario.rename {
				write(manifest("a_b"))
				run("apply", "--yes")
				prior = string(testkit.ReadFile(t, path))
			}
			write(manifest("a-b") + independentOpenCodeServer)
			const local = `{"mcpServers":{"a_b":{"command":"manual"}}}`
			if !scenario.late {
				testkit.WriteFile(t, p.root, ".pi/mcp.json", local)
				status := clijson.DecodePlan(t, []byte(run("status")))
				independent := false
				for _, action := range status.Actions {
					if action.Target == "opencode" && action.Kind == "create" {
						independent = true
					}
				}
				if !status.HasErrors || !independent {
					t.Fatalf("missing conflict or independent action: %+v", status)
				}
			}
			plan, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: p.manifestPath, ConflictPolicy: applyworkflow.IgnoreConflicts})
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			if scenario.late {
				testkit.WriteFile(t, p.root, ".pi/mcp.json", local)
			}
			result, err := applyworkflow.ExecuteWithOptions(t.Context(), plan, applyworkflow.ExecuteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if scenario.rename {
				want++
			}
			if result.ActionCount != 1 || len(result.DeferredOutputs) != want {
				t.Fatalf("expected only independent publication, got %d actions and %+v", result.ActionCount, result.DeferredOutputs)
			}
			for _, row := range result.DeferredOutputs {
				if row.Late != scenario.late {
					t.Fatalf("unexpected timing: %+v", row)
				}
			}
			testkit.AssertFileContent(t, path, local)
			testkit.ReadFile(t, filepath.Join(p.root, "opencode.json"))

			// On retry the namespace is free only if the removal actually succeeds.
			restored := `{"mcpServers":{"other_a":{"command":"one"},"other-a":{"command":"two"}}}`
			if scenario.rename {
				restored = strings.Replace(prior, `"a_b":`, `"other_a":{"command":"one"},"other-a":{"command":"two"},"a_b":`, 1)
			}
			testkit.WriteFile(t, p.root, ".pi/mcp.json", restored)
			run("apply", "--yes")
			var config struct {
				Servers map[string]json.RawMessage `json:"mcpServers"`
			}
			if err := json.Unmarshal(testkit.ReadFile(t, path), &config); err != nil || len(config.Servers) != 3 || config.Servers["a-b"] == nil || config.Servers["other_a"] == nil || config.Servers["other-a"] == nil {
				t.Fatalf("bad final namespace: %+v, %v", config, err)
			}
			run("status", "--check")
		})
	}
}

func TestPiMCPMissingEntryNeedsRetirementBeforeReentry(t *testing.T) {
	p := newMCPCLIProject(t)
	path := filepath.Join(p.root, ".pi/mcp.json")
	write := func(body string) {
		t.Helper()
		testkit.WriteFile(t, p.root, "daem.toml", body)
		runMCPLock(t, p)
	}
	apply := func(code int) {
		t.Helper()
		runMCPCLIExpect(t, code, "Pi MCP entry", "apply", "--yes", "--manifest", p.manifestPath, "--json")
	}
	write(piMCPManifest("project"))
	apply(0)
	const empty = `{"mcpServers":{}}`
	testkit.WriteFile(t, p.root, ".pi/mcp.json", empty)
	apply(1)
	testkit.AssertFileContent(t, path, empty)
	write("version=1\ntargets=['pi']\n")
	apply(0)
	testkit.AssertFileContent(t, path, empty)
	write(piMCPManifest("project"))
	apply(0)
	runMCPCLIExpect(t, 0, "reentered Pi MCP", "status", "--check", "--manifest", p.manifestPath)
}
