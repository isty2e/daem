package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestApplyInstallsLockedGitInputsAfterBranchMoves(t *testing.T) {
	testkit.RequireGit(t)
	root := t.TempDir()
	repo := testkit.InitGitRepository(t, root)
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version = 1
targets = ["codex"]

[instructions.project]
source = { git = %[1]q, path = "guide.md", ref = "main" }

[[skill]]
name = "direct"
compat_repair = true
source = { git = %[1]q, path = "skills/direct", ref = "main" }

[[skill_group]]
names = ["named"]
source = { git = %[1]q, path = "skills", ref = "main" }

[[skill_group]]
include = ["glob:matched"]
source = { git = %[1]q, path = "skills", ref = "main" }

[[agent_config]]
id = "preferences"
path = "config.toml"
ownership = "keys"
source = { git = %[1]q, path = "preferences.toml", ref = "main" }

[hook_asset.guard]
kind = "file"
executable = true
source = { git = %[1]q, path = "guard.sh", ref = "main" }

[[hook]]
name = "protect"
event = "Stop"
command = "{hook_file:guard}"
`, filepath.ToSlash(repo)))

	commit := func(version string) {
		t.Helper()
		testkit.WriteFile(t, repo, "guide.md", "guide "+version+"\n")
		testkit.WriteFile(t, repo, "preferences.toml", "model = \""+version+"\"\n")
		testkit.WriteFile(t, repo, "guard.sh", "#!/bin/sh\necho "+version+"\n")
		testkit.WriteFile(t, repo, "skills/direct/skill.md", "---\ndescription: Test "+version+".\n---\n")
		for _, name := range []string{"named", "matched"} {
			testkit.WriteFile(t, repo, "skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: Test "+version+".\n---\n")
		}
		testkit.CommitRepository(t, repo, version)
	}
	commit("A")
	runLockReasonCLI(t, "lock", "--manifest", manifest)
	lockPath := filepath.Join(root, "daem.lock.toml")
	locked := testkit.ReadFile(t, lockPath)
	commit("B")

	preview := runLockReasonCLI(t, "apply", "--manifest", manifest, "--dry-run", "--diff")
	if !bytes.Contains(preview, []byte("guide A")) || bytes.Contains(preview, []byte("guide B")) {
		t.Fatalf("preview does not show the locked instruction:\n%s", preview)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))
	runLockReasonCLI(t, "apply", "--manifest", manifest, "--yes")
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "guide A\n")
	for _, name := range []string{"direct", "named", "matched"} {
		testkit.AssertFileContent(t, filepath.Join(root, ".agents", "skills", name, "SKILL.md"),
			"---\nname: "+name+"\ndescription: Test A.\n---\n")
	}
	runLockReasonCLI(t, "status", "--check", "--manifest", manifest)
	testkit.AssertFileContent(t, lockPath, string(locked))
}

func TestApplyCannotSubstituteNewBranchForUnavailableCommit(t *testing.T) {
	testkit.RequireGit(t)
	root := t.TempDir()
	repo := testkit.InitGitRepository(t, root)
	testkit.WriteFile(t, repo, "guide.md", "same bytes\n")
	testkit.CommitRepository(t, repo, "original history")
	declaration := fmt.Sprintf(`version = 1
targets = ["codex"]
[instructions.project]
source = { git = %q, path = "guide.md", ref = "main" }
`, filepath.ToSlash(repo))
	testkit.WriteFile(t, root, "daem.toml", declaration)
	runLockReasonCLI(t, "lock", "--manifest", filepath.Join(root, "daem.toml"))
	locked := testkit.ReadFile(t, filepath.Join(root, "daem.lock.toml"))

	// A second workspace has the same lock, no cache and a repository with unrelated history.
	if err := os.Rename(repo, filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	repo = testkit.InitGitRepository(t, root)
	testkit.WriteFile(t, repo, "guide.md", "same bytes\n")
	testkit.CommitRepository(t, repo, "replacement history")
	workspace := t.TempDir()
	testkit.WriteFile(t, workspace, "daem.toml", declaration)
	testkit.WriteFile(t, workspace, "daem.lock.toml", string(locked))

	for _, args := range [][]string{{"status", "--check"}, {"apply", "--yes"}} {
		code, out, diagnostic := testkit.RunCapturedCLI(append(args, "--json", "--manifest", filepath.Join(workspace, "daem.toml"))...)
		if code != 1 {
			t.Fatalf("%v: exit=%d stdout=%s stderr=%s", args, code, out, diagnostic)
		}
		if args[0] == "status" {
			plan := clijson.DecodePlan(t, []byte(out))
			if plan.CheckClean == nil || *plan.CheckClean || !plan.HasErrors || len(plan.Actions) != 1 || plan.Actions[0].Reason != "missing_live_observation" {
				t.Fatalf("unavailable locked commit was not reported as blocked: %s", out)
			}
			continue
		}
		clijson.FailureText(t, out, diagnostic, args[0], "operation", true)
	}
	testkit.AssertPathMissing(t, filepath.Join(workspace, "AGENTS.md"))
	testkit.AssertPathMissing(t, filepath.Join(workspace, ".daem", "state.json"))
	testkit.AssertFileContent(t, filepath.Join(workspace, "daem.lock.toml"), string(locked))
}
