package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/test/testkit/doctorenv"
)

func TestPiMCPAddJSONDisclosesOneDeclaration(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeApplyConfirmationFile(t, root, "daem.toml", "version=1\ntargets=['pi']\n")
	manifest := filepath.Join(root, "daem.toml")
	code, output, diagnostic := runMCPEnvAdd(manifest, "--target", "pi", "--scope", "project", "--json")
	var result struct {
		SchemaVersion int `json:"schema_version"`
		Changes       []struct {
			Block string `json:"manifest_block"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil || code != 0 || result.SchemaVersion != contractversion.ManifestAuthoringJSON || len(result.Changes) != 1 {
		t.Fatalf("add code=%d output=%s stderr=%s: %v", code, output, diagnostic, err)
	}
	block := result.Changes[0].Block
	content := mcpEnvMetadata(t, manifest)
	if !strings.Contains(block, "[[mcp_server]]") || strings.Contains(block, "backend") || !bytes.Contains(content[0], []byte(block)) || bytes.Contains(content[0], []byte("[[extension]]")) {
		t.Fatalf("unexpected declaration: %s", block)
	}
}

func TestPiMCPFileStatusAndDoctorUseIndependentEvidence(t *testing.T) {
	root, agent := t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	t.Setenv("PATH", t.TempDir())
	bin := doctorenv.WithFakeGit(t, "git version 2.48.0")
	writeApplyConfirmationFile(t, root, "daem.toml", `version=1
targets=["pi","claude-code"]

[[mcp_server]]
name="demo"
targets=["pi"]
scope="project"
transport="stdio"
command="node"

[[mcp_server]]
name="other"
targets=["claude-code"]
scope="project"
transport="stdio"
command="node"
`)
	manifest := filepath.Join(root, "daem.toml")
	run := func(exit int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := runWithoutTerminal(append(args, "--manifest", manifest), &stdout, &stderr); code != exit {
			t.Fatalf("%v exit=%d want %d: %s %s", args, code, exit, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	version := func(data string, expected int) {
		t.Helper()
		var payload struct {
			Version int `json:"schema_version"`
		}
		if err := json.Unmarshal([]byte(data), &payload); err != nil || payload.Version != expected {
			t.Fatalf("want JSON family v%d: %v %s", expected, err, data)
		}
	}
	lock := run(0, "lock", "--dry-run", "--json")
	version(lock, contractversion.LockComparisonJSON)
	if !strings.Contains(lock, "pi-shared-mcp-stdio-v1") || strings.Contains(lock, "pi-mcp-adapter") {
		t.Fatalf("unexpected placement: %s", lock)
	}
	run(0, "lock")
	version(run(1, "status", "--check", "--json"), contractversion.ReconciliationPlanJSON)
	attempts := 0
	applied, diagnostic, code := runCLIEdge(t, []string{"apply", "--yes", "--json", "--manifest", manifest}, testMCPApplyOptions(&attempts))
	if code != 0 || attempts != 1 {
		t.Fatalf("independent delegate attempts=%d code=%d: %s %s", attempts, code, applied, diagnostic)
	}
	version(applied, contractversion.ApplyResultJSON)
	if _, err := os.Stat(filepath.Join(root, ".pi", "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("standalone publication touched settings: %v", err)
	}
	// A reader appearing later must not qualify the file or become a new command.
	log := filepath.Join(bin, "invoked")
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\necho pi >> \""+log+"\"\nexit 99\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeApplyConfirmationFile(t, agent, "settings.json", `{"packages":["npm:pi-mcp-adapter@3.0.0-beta"],"extensions":["-builtin:mcp"]}`)
	writeApplyConfirmationFile(t, agent, "mcp.json", `{"mcpServers":{"demo":{"command":"other"}}}`)
	check := func() {
		t.Helper()
		status := run(0, "status", "--check", "--json")
		version(status, contractversion.ReconciliationPlanJSON)
		var result struct {
			Clean    bool `json:"check_clean"`
			Statuses []struct {
				Target   string                                      `json:"target"`
				Contract string                                      `json:"adapter_contract_version"`
				Host     []struct{ Dimension, State, Reason string } `json:"host_dimensions"`
			} `json:"mcp_statuses"`
		}
		if err := json.Unmarshal([]byte(status), &result); err != nil || !result.Clean || len(result.Statuses) != 2 || strings.Contains(status, "current_provider_version") {
			t.Fatalf("file status: %v %s", err, status)
		}
		var pi, other bool
		for _, row := range result.Statuses {
			if row.Target == "claude-code" {
				other = true
				continue
			}
			if row.Target != "pi" || row.Contract != "pi-shared-mcp-stdio-v1" {
				t.Fatalf("unexpected status: %+v", row)
			}
			pi = true
			facts := map[string]string{}
			for _, fact := range row.Host {
				facts[fact.Dimension] = fact.State
				if fact.Dimension == "effective_shadowing" && fact.Reason != "EFFECTIVE_OBSERVER_UNSUPPORTED" {
					t.Fatalf("unexpected effective evidence: %+v", fact)
				}
			}
			if facts["host_prerequisite"] != "not_applicable" || facts["provider_prerequisite"] != "not_applicable" || facts["effective_shadowing"] != "unobserved" {
				t.Fatalf("unexpected file facts: %v", facts)
			}
		}
		if !pi || !other {
			t.Fatalf("missing independent result: %s", status)
		}
		verbose := run(0, "status", "--check", "--verbose")
		for _, want := range []string{"provider_prerequisite: not_applicable", "host_prerequisite: not_applicable", "effective_shadowing: unobserved reason=EFFECTIVE_OBSERVER_UNSUPPORTED"} {
			if !strings.Contains(verbose, want) {
				t.Fatalf("missing %s in %s", want, verbose)
			}
		}
	}
	check()
	doctor := run(0, "doctor", "--target", "pi", "--json")
	version(doctor, contractversion.DoctorJSON)
	for _, want := range []string{"pi_mcp_reader_selection", "pi_mcp_builtin_selection", "pi_mcp_scope_overlap"} {
		if !strings.Contains(doctor, want) {
			t.Fatalf("missing %s in %s", want, doctor)
		}
	}
	if strings.Contains(doctor, "pi_mcp_builtin_version") || strings.Contains(doctor, "pi_mcp_adapter_version") {
		t.Fatalf("unexpected qualification: %s", doctor)
	}
	writeApplyConfirmationFile(t, agent, "settings.json", "{")
	check()
	run(0, "remove", "mcp-server", "demo", "--target", "pi", "--scope", "project")
	preview := run(0, "apply", "--dry-run", "--target", "pi")
	for _, want := range []string{"demo", "Pi mcp.json entry", "another definition may take effect", "/mcp"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("missing %s in removal preview %s", want, preview)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("Pi invoked: %v", err)
	}
}

func TestPiMCPStatusDisclosesRecordedUpgradeWithoutQualifyingReader(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	writeApplyConfirmationFile(t, root, "daem.toml", `version=1
targets=["pi"]
[[mcp_server]]
name="demo"
scope="project"
transport="stdio"
command="node"
`)
	manifest := filepath.Join(root, "daem.toml")
	assertCLIExitCode(t, []string{"lock", "--manifest", manifest}, RunOptions{}, 0)
	assertCLIExitCode(t, []string{"apply", "--manifest", manifest, "--yes"}, RunOptions{}, 0)
	statePath := filepath.Join(root, ".daem", "state.json")
	state, err := statefile.LoadOptional(t.Context(), statePath)
	if err != nil || len(state.ManagedAggregates()) != 1 {
		t.Fatalf("initial state: %v", err)
	}
	// Keep the real owner and address, but use the recorded Native baseline,
	// not a declaration that requests a discontinued reader.
	const prior = `{
  "command": "node",
  "args": [],
  "env": {},
  "enabled": true,
  "exposure": "codemode"
}
`
	placement, ok := aggregate.MCPPlacementForCodec(aggregate.MCPPlacementPiProject, aggregate.MCPCodecPiNativeStdio)
	if !ok {
		t.Fatal("recorded Native codec unavailable")
	}
	contribution, err := placement.Contribution("demo", prior)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := durable.NewManagedAggregateState(state.ManagedAggregates()[0].Subject(), contribution)
	if err != nil {
		t.Fatal(err)
	}
	state, err = state.WithManagedAggregates([]durable.ManagedAggregateState{recorded})
	if err != nil {
		t.Fatal(err)
	}
	writeApplyConfirmationStatefile(t, statePath, state)
	config := `{"mcpServers":{"demo":` + prior + `}}`
	writeApplyConfirmationFile(t, root, ".pi/mcp.json", config)
	writeApplyConfirmationFile(t, root, ".pi/settings.json", `{"extensions":["-builtin:mcp"]}`)
	human, diagnostic, code := runCLIEdge(t, []string{"status", "--check", "--manifest", manifest}, RunOptions{})
	if code != 1 || !strings.Contains(human, "upgrade management record (entry unchanged)") {
		t.Fatalf("upgrade check: %d %s %s", code, human, diagnostic)
	}
	data, diagnostic, code := runCLIEdge(t, []string{"status", "--check", "--json", "--manifest", manifest}, RunOptions{})
	var result struct {
		Version int                               `json:"schema_version"`
		Clean   *bool                             `json:"check_clean"`
		Actions []struct{ Reason, Detail string } `json:"actions"`
	}
	if err := json.Unmarshal([]byte(data), &result); err != nil || code != 1 || result.Version != contractversion.ReconciliationPlanJSON || result.Clean == nil || *result.Clean || len(result.Actions) != 1 || result.Actions[0].Reason != "state_stale" || result.Actions[0].Detail == "" || !strings.Contains(data, "pi-shared-mcp-stdio-v1") {
		t.Fatalf("JSON upgrade check: %d %s %s %v", code, data, diagnostic, err)
	}
	if current, err := statefile.LoadOptional(t.Context(), statePath); err != nil || !state.Equal(current) {
		t.Fatalf("status changed state: %v", err)
	}
	if current, err := os.ReadFile(filepath.Join(root, ".pi", "mcp.json")); err != nil || string(current) != config {
		t.Fatalf("status changed file: %v", err)
	}
}
