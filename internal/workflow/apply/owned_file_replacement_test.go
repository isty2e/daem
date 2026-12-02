package apply

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestSelectedFilePreviewIgnoresUnrelatedDriftAndSupply(t *testing.T) {
	root := t.TempDir()
	for name, rel := range map[string]string{"HOME": "home", "XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "CODEX_HOME": "home/.codex"} {
		t.Setenv(name, filepath.Join(root, rel))
	}
	manifest := filepath.Join(root, "daem.toml")
	writeApplyFile(t, manifest, `version=1
targets=["codex","claude-code"]
[instructions.project]
source="rules.md"
[[skill]]
name="neighbor"
source={path="skills/neighbor",mode="vendor"}
targets=["claude-code"]
`)
	writeApplyFile(t, filepath.Join(root, "rules.md"), "declared\n")
	member := filepath.Join("skills", "neighbor", "SKILL.md")
	writeApplyFile(t, filepath.Join(root, member), "---\nname: neighbor\ndescription: neighbor\n---\n")
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ExecuteWithOptions(t.Context(), prepared, ExecuteOptions{})
	if closeErr := prepared.Close(); err != nil || closeErr != nil {
		t.Fatalf("install: %v; close: %v", err, closeErr)
	}
	writeApplyFile(t, filepath.Join(root, "AGENTS.md"), "edited\n")
	writeApplyFile(t, filepath.Join(root, "CLAUDE.md"), "independent edit\n")
	writeApplyFile(t, filepath.Join(root, ".claude", member), "private edit\n")
	if err := os.Remove(filepath.Join(root, member)); err != nil {
		t.Fatal(err)
	}
	id, err := entity.New(entity.KindInstructions, "project")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := topologyprojection.SelectOwnedFiles(id)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanDryRun(t.Context(), CommandInput{ManifestPath: manifest, TargetValues: []string{"codex"}, nativeReplacement: selection})
	if err != nil {
		t.Fatal(err)
	}
	rows := plan.Reconciliation.ManagedPaths()
	if len(rows) != 1 || rows[0].Kind() != reconcile.ManagedPathReplace || rows[0].Destination().String() != "AGENTS.md" {
		t.Fatalf("selected repair: %+v", rows)
	}
	assertApplyFileContent(t, filepath.Join(root, "AGENTS.md"), "edited\n")
	assertApplyFileContent(t, filepath.Join(root, "CLAUDE.md"), "independent edit\n")
	assertApplyFileContent(t, filepath.Join(root, ".claude", member), "private edit\n")

	fingerprint := func() mutation.OperationFingerprint {
		t.Helper()
		p, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, TargetValues: []string{"codex"}, nativeReplacement: selection})
		if err != nil {
			t.Fatal(err)
		}
		f := p.lifecycle.operationEvidence
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		return f
	}
	first := fingerprint()
	if err := os.Chmod(filepath.Join(root, "AGENTS.md"), 0o640); err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, filepath.Join(root, "CLAUDE.md"), "another independent edit\n")
	if !first.Equal(fingerprint()) {
		t.Fatal("unselected edit or retained permissions invalidated consent")
	}
	writeApplyFile(t, filepath.Join(root, "AGENTS.md"), "new selected edit\n")
	if first.Equal(fingerprint()) {
		t.Fatal("changed selected bytes retained consent")
	}
	preview, err := planSelectedReplacement(t.Context(), manifest, []string{"codex"}, selection)
	if err != nil {
		t.Fatal(err)
	}
	defer preview.Close()
	result, err := ExecuteNativeReplacement(t.Context(), preview, preview.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ActionCount != 1 {
		t.Fatalf("repair instruction: %v %v", result.ActionCount, err)
	}
	assertApplyFileContent(t, filepath.Join(root, "AGENTS.md"), "declared\n")
	assertApplyFileContent(t, filepath.Join(root, "CLAUDE.md"), "another independent edit\n")
	assertApplyFileContent(t, filepath.Join(root, ".claude", member), "private edit\n")
	current, err := planSelectedReplacement(t.Context(), manifest, []string{"codex"}, selection)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	result, err = ExecuteNativeReplacement(t.Context(), current, current.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ExecutionAttempted || result.ActionCount != 0 {
		t.Fatalf("current instruction: %v %v", result, err)
	}
}

func TestSelectedHookAssetDisclosesEveryReferencingHook(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, ".codex"))
	manifest := filepath.Join(root, "project", "daem.toml")
	writeApplyFile(t, manifest, `version=1
targets=["codex","claude-code"]
[hook_asset.guard]
source="guard.sh"
kind="file"
scope="project"
executable=true
[[hook]]
name="protect"
event="Stop"
command="{hook_file:guard} --check"
targets=["codex","claude-code"]
[[hook]]
name="lint"
event="Stop"
command="{hook_file:guard} --lint"
targets=["codex"]
`)
	writeApplyFile(t, filepath.Join(filepath.Dir(manifest), "guard.sh"), "#!/bin/sh\nexit 0\n")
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
	files, err := filepath.Glob(filepath.Join(filepath.Dir(manifest), ".daem", "hook-assets", "guard", "*", "asset"))
	if err != nil || len(files) != 1 {
		t.Fatalf("installed asset: %v %v", files, err)
	}
	writeApplyFile(t, files[0], "host-edited\n")
	id, err := entity.New(entity.KindHookAsset, "guard")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := topologyprojection.SelectOwnedFiles(id)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := planSelectedReplacement(t.Context(), manifest, []string{"claude-code"}, selection)
	if err != nil {
		t.Fatal(err)
	}
	defer preview.Close()
	rows := preview.Disclosure().Outputs
	if len(rows) != 1 || rows[0].Action != "replace" || len(rows[0].Consumers) != 2 || len(rows[0].Hooks) != 3 {
		t.Fatalf("shared placement lost consumers: %+v", rows)
	}
	for _, hook := range []HookConsumer{{"protect", "codex"}, {"protect", "claude-code"}, {"lint", "codex"}} {
		if !slices.Contains(rows[0].Hooks, hook) {
			t.Errorf("missing hook %v", hook)
		}
	}
	assertApplyFileContent(t, files[0], "host-edited\n")
	result, err := ExecuteNativeReplacement(t.Context(), preview, preview.Disclosure().Fingerprint, ExecuteOptions{})
	if err != nil || result.ActionCount != 1 {
		t.Fatalf("restore shared hook asset: count=%d, err=%v", result.ActionCount, err)
	}
	assertApplyFileContent(t, files[0], "#!/bin/sh\nexit 0\n")
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("restored asset mode: %v %v", info, err)
	}
}
