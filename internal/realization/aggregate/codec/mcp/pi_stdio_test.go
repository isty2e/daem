package mcpcodec

import (
	"encoding/json"
	"testing"

	"github.com/isty2e/daem/internal/realization/aggregate"
)

func TestPiNamespaceChecksOnlyInsertionsAgainstSurvivors(t *testing.T) {
	const existing = `{"mcpServers":{"a_b":{"command":"old"},"x_y":{},"x-y":{},"m.old":{}}}`
	ops, _ := ImplementedMCPPlacementOperationsForContract(aggregate.MCPPlacementPiProject, aggregate.MCPCodecPiStdio)
	canonical, err := CanonicalPiServerEntry(ops.Placement().ID(), "a-b", "node", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	add := mustMCPProjectionInsert(t, "a-b", canonical)
	drop := mustMCPProjectionRemoval(t, "a_b")
	if _, err := ops.FoldMutations([]byte(existing), []MCPProjectionMutation{add}); err == nil {
		t.Fatal("colliding insertion admitted")
	}
	for _, mutations := range [][]MCPProjectionMutation{{add, drop}, {drop, add}} {
		written, err := ops.FoldMutations([]byte(existing), mutations)
		if err != nil {
			t.Fatal(err)
		}
		assertMCPJSONSubset(t, written, `{"mcpServers":{"a-b":{"command":"node"},"x_y":{},"x-y":{},"m.old":{}}}`)
		if present, err := ops.entryPresent(written, "a_b"); err != nil || present {
			t.Fatalf("retiring entry still present: %s %v", written, err)
		}
	}
}

func TestPiStdioCodecWritesOnlyDeclaredStdioFieldsAndRetainsHostOptions(t *testing.T) {
	const name = "server"
	placementID := aggregate.MCPPlacementPiProject
	operations, ok := ImplementedMCPPlacementOperationsForContract(placementID, aggregate.MCPCodecPiStdio)
	if !ok {
		t.Fatal("missing Pi MCP codec")
	}
	want, err := CanonicalPiServerEntry(placementID, name, "node", []string{"new.js", "--flag"}, map[string]string{"TOKEN": "${SOURCE}"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(want, &fields); err != nil || len(fields) != 3 || fields["command"] == nil || fields["args"] == nil || fields["env"] == nil {
		t.Fatalf("expected only declared fields, got %s (%v)", want, err)
	}
	contribution := mcpCodecContribution(t, operations.Placement(), name, want)
	desired := mcpCodecExclusiveSet(t, contribution)
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contribution.Contract()})
	if err != nil {
		t.Fatal(err)
	}
	codec, _ := For(aggregate.MCPCodecPiStdio)
	original := aggregate.ExistingDocument([]byte(`{"settings":{"keep":true},"mcpServers":{
		"other":{"url":"https://example.invalid/mcp"},
		"server":{"command":"node","args":["old.js"],"exposure":"codemode-deferred","lifecycle":"eager","disabled":true}}}`))
	before, failure := codec.Read(original, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	intent, err := aggregate.NewProjectionIntent(before.States()[0], &desired)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		t.Fatal(err)
	}
	written, failure := codec.Render(original, plan)
	if failure != nil {
		t.Fatal(failure)
	}
	assertMCPJSONSubset(t, written.Document().Content(), `{"settings":{"keep":true},"mcpServers":{
		"other":{"url":"https://example.invalid/mcp"},
		"server":{"command":"node","args":["new.js","--flag"],"env":{"TOKEN":"${SOURCE}"},
			"exposure":"codemode-deferred","lifecycle":"eager","disabled":true}}}`)
	if state := written.Expected().States()[0]; state.DeclaredProjection() != string(want) || state.CanonicalProjection() == string(want) {
		t.Fatalf("declared comparison or restoration projection lost its boundary: %s", state.CanonicalProjection())
	}
	restored, failure := codec.Restore(written.Document(), before)
	if failure != nil {
		t.Fatal(failure)
	}
	assertMCPJSONSubset(t, restored.Document().Content(), string(original.Content()))
}
