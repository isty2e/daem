package cli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestApplyRetiresAnAlreadyAbsentGlobalInstruction(t *testing.T) {
	root := t.TempDir()
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	target := filepath.Join(os.Getenv("HOME"), ".claude", "CLAUDE.md")
	const emptyManifest = "version = 1\ntargets = ['claude-code']\n"
	testkit.WriteFile(t, workspace, "instruction.md", "managed instruction\n")
	testkit.WriteFile(t, workspace, "daem.toml", emptyManifest+"\n[instructions.global]\nsource = '"+filepath.Join(workspace, "instruction.md")+"'\n")

	run := func(args ...string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
	}
	run("lock")
	run("apply", "--yes")
	testkit.AssertFileContent(t, target, "managed instruction\n")
	testkit.AssertOwnershipClaimCount(t, manifest, 1)

	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, workspace, "daem.toml", emptyManifest)
	run("lock")

	plan := clijson.DecodePlan(t, []byte(run("apply", "--dry-run", "--json")))
	if plan.HasErrors || len(plan.Actions) != 1 ||
		plan.Actions[0].Kind != "record" || plan.Actions[0].Reason != "removed_from_manifest" {
		t.Fatalf("expected one management-only retirement, got %+v", plan)
	}
	run("apply", "--yes")

	project, err := paths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	state, err := statefile.Load(t.Context(), project.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := state.ManagedPaths(); len(got) != 0 {
		t.Fatalf("retired instruction still in state: %v", got)
	}
	testkit.AssertOwnershipClaimCount(t, manifest, 0)
	testkit.AssertPathMissing(t, target)
	testkit.AssertNoRecoveryArtifacts(t, workspace)

	repeat := clijson.DecodePlan(t, []byte(run("apply", "--dry-run", "--json")))
	if repeat.HasErrors || len(repeat.Actions) != 0 {
		t.Fatalf("expected no work after retirement, got %+v", repeat)
	}
}
