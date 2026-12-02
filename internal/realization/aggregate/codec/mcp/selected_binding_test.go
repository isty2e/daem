package mcpcodec

import (
	"bytes"
	"testing"

	"github.com/isty2e/daem/internal/realization/aggregate"
)

func TestSelectedPiBindingKeepsFreshOptionsThroughCompensation(t *testing.T) {
	operations, ok := ImplementedMCPPlacementOperationsForContract(aggregate.MCPPlacementPiProject, aggregate.MCPCodecPiSharedStdio)
	if !ok {
		t.Fatal("missing shared Pi codec")
	}
	contribution := func(command string) aggregate.ManagedContribution {
		entry, err := canonicalPiSharedServerEntry(aggregate.MCPPlacementPiProject, "server", command, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return mcpCodecContribution(t, operations.Placement(), "server", entry)
	}
	old, desired := contribution("installed"), contribution("locked")
	doc := func(str string) aggregate.Document { return aggregate.ExistingDocument([]byte(str)) }
	before := doc(`{"mcpServers":{"server":{"command":"edited","disabled":true},"peer":{"url":"peer-before"}},"setting":1}`)
	plan, err := PlanSelectedBinding(before, old, desired)
	if err != nil {
		t.Fatal(err)
	}
	fresh := doc(`{"mcpServers":{"server":{"command":"edited","disabled":false},"peer":{"url":"peer-fresh"}},"setting":2}`)
	patched, proof, err := plan.Patch(fresh)
	if err != nil || proof == nil {
		t.Fatalf("patch: %v", err)
	}
	assertMCPJSONSubset(t, patched.Content(), `{"mcpServers":{"server":{"command":"locked","disabled":false},"peer":{"url":"peer-fresh"}},"setting":2}`)
	changed := doc(`{"mcpServers":{"server":{"command":"locked","disabled":true},"peer":{"url":"peer-after"}},"setting":3}`)
	result, err := RestoreSelectedBinding(changed, old, desired, *proof)
	if err != nil {
		t.Fatal(err)
	}
	assertMCPJSONSubset(t, result.Content(), `{"mcpServers":{"server":{"command":"edited","disabled":true},"peer":{"url":"peer-after"}},"setting":3}`)
	if _, err := RestoreSelectedBinding(doc(`{"mcpServers":{"server":{"command":"third"}}}`), old, desired, *proof); err == nil {
		t.Fatal("compensated a third state")
	}
	unchanged, err := RestoreSelectedBinding(result, old, desired, *proof)
	if err != nil || !bytes.Equal(unchanged.Content(), result.Content()) {
		t.Fatalf("restored state is not idempotent: %v", err)
	}
}
