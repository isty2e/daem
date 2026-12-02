package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestSelectedMCPAssessmentLeavesIndependentHostRouteAndPeerAlone(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	writeApplyFile(t, manifest, `version=1
targets=["claude-code"]
[[mcp_server]]
name="selected"
transport="stdio"
command="declared"

[[mcp_server]]
name="other"
transport="stdio"
command="other-declared"
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	install, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), install, successfulMCPDelegateExecuteOptions()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, aggregate.ClaudeProjectMCPConfigPath)
	old, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	edits := strings.ReplaceAll(strings.ReplaceAll(string(old), "other-declared", "other-edit"), "\"declared\"", "\"selected-edit\"")
	writeApplyFile(t, file, edits)
	id, err := entity.New(entity.KindMCPServer, "selected")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := topologyprojection.SelectMCPBindings(id)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := PlanDryRun(t.Context(), CommandInput{ManifestPath: manifest, nativeReplacement: selected})
	if err != nil {
		t.Fatal(err)
	}
	r := preview.Reconciliation
	if len(r.Aggregates()) != 1 || r.Aggregates()[0].Kind() != reconcile.AggregateReplace || len(r.Delegates()) != 0 || len(r.Relations()) != 0 {
		t.Fatalf("unexpected repair plan: %+v", r)
	}
	content := string(r.Aggregates()[0].Rendered().Document().Content())
	if strings.Contains(content, "selected-edit") || !strings.Contains(content, "other-edit") {
		t.Fatalf("preview changed the wrong entry: %s", content)
	}
	assertApplyFileContent(t, file, edits)
}
