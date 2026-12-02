package apply

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestSelectedSkillPlansMemberRepairWithoutWholeTreeAuthority(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "home", ".codex"))
	manifest := filepath.Join(root, "project", "daem.toml")
	dir := filepath.Dir(manifest)
	writeApplyFile(t, manifest, `version=1
targets=["codex"]
[[skill]]
name="review"
source={path="source",mode="vendor"}
`)
	const declared = "---\nname: review\ndescription: review\n---\n"
	writeApplyFile(t, filepath.Join(dir, "source", "SKILL.md"), declared)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	install, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), install, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(dir, ".agents", "skills", "review")
	member := filepath.Join(host, "SKILL.md")
	note := filepath.Join(host, "local.notes")
	writeApplyFile(t, member, "local edit\n")
	writeApplyFile(t, note, "private note\n")
	id, err := entity.New(entity.KindSkill, "review")
	if err != nil {
		t.Fatal(err)
	}
	pick, err := topologyprojection.SelectSkillMembers(id)
	if err != nil {
		t.Fatal(err)
	}
	preview := func() *NativeReplacementPlan {
		t.Helper()
		p, err := planSelectedReplacement(t.Context(), manifest, nil, pick)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := p.Close(); err != nil {
				t.Error(err)
			}
		})
		return p
	}
	first := preview().Disclosure()
	if len(first.Outputs) != 1 || first.Outputs[0].Action != "replace" || len(first.Outputs[0].Members) != 1 || first.Outputs[0].Members[0].Path != "SKILL.md" || len(first.Result.Reconciliation.ManagedPaths()) != 0 {
		t.Fatalf("unexpected selected skill preview: %+v", first.Outputs)
	}
	writeApplyFile(t, note, "another private note\n")
	if first.Fingerprint != preview().Disclosure().Fingerprint {
		t.Fatal("disjoint extra affected member approval")
	}
	writeApplyFile(t, member, "a new local edit\n")
	if first.Fingerprint == preview().Disclosure().Fingerprint {
		t.Fatal("selected edit retained approval")
	}
	assertApplyFileContent(t, member, "a new local edit\n")
	assertApplyFileContent(t, note, "another private note\n")

	approved := preview()
	writeApplyFile(t, note, "external edit between approval and execution\n")
	result, err := ExecuteNativeReplacement(t.Context(), approved, approved.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ActionCount != 1 {
		t.Fatalf("replace selected member: count=%d, err=%v", result.ActionCount, err)
	}
	assertApplyFileContent(t, member, declared)
	assertApplyFileContent(t, note, "external edit between approval and execution\n")
	idle := preview()
	result, err = ExecuteNativeReplacement(t.Context(), idle, idle.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ExecutionAttempted || result.ActionCount != 0 {
		t.Fatalf("current skill performed work: %v %v", result, err)
	}

	writeApplyFile(t, filepath.Join(dir, "source", "reference.md"), "new shipped file\n")
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	update := preview()
	result, err = ExecuteNativeReplacement(t.Context(), update, update.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ActionCount != 1 {
		t.Fatalf("publish new membership: %v, %v", result.ActionCount, err)
	}
	assertApplyFileContent(t, filepath.Join(host, "reference.md"), "new shipped file\n")
	assertApplyFileContent(t, note, "external edit between approval and execution\n")
	if o := preview().Disclosure().Outputs[0]; o.Action != "current" || len(o.Members) != 0 {
		t.Fatalf("membership not settled: %+v", o)
	}
}
