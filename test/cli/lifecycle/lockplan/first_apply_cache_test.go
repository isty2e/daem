package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/gittransport"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestFirstApplyWithLockedGitSkill(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test transport is unavailable")
	}
	testkit.RequireGit(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	const skill = "---\nname: oracle\ndescription: oracle\n---\n"
	origin := testkit.InitGitRepository(t, t.TempDir())
	testkit.WriteFile(t, origin, "skills/oracle/SKILL.md", skill)
	commit := testkit.CommitRepository(t, origin, "add skill")
	gittransport.ServeSSH(t, origin)
	project := t.TempDir()
	manifest := `version = 1
targets = ["codex"]

[[skill_group]]
source = { git = "ssh://git.example.invalid/repository.git", path = "skills", ref = "` + commit + `" }
include = ["glob:*"]
`
	testkit.WriteFile(t, project, "daem.toml", manifest)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", filepath.Join(project, "daem.toml"))
	lock := string(testkit.ReadFile(t, filepath.Join(project, "daem.lock.toml")))

	checkout := func(t *testing.T) string {
		t.Helper()
		root := t.TempDir()
		testkit.WriteFile(t, root, "daem.toml", manifest)
		testkit.WriteFile(t, root, "daem.lock.toml", lock)
		return filepath.Join(root, "daem.toml")
	}
	preview := func(t *testing.T, path string) string {
		t.Helper()
		stdout := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--only", "skill/oracle", "--dry-run", "--json")
		plan := clijson.DecodePlan(t, []byte(stdout))
		if plan.Fingerprint == "" || plan.HasErrors {
			t.Fatalf("missing approval: %s", stdout)
		}
		return plan.Fingerprint
	}

	t.Run("first write", func(t *testing.T) {
		path := checkout(t)
		nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--yes")
		testkit.AssertFileContent(t, filepath.Join(filepath.Dir(path), ".agents/skills/oracle/SKILL.md"), skill)
		nativefixture.RunLifecycleCommand(t, "status", "--manifest", path, "--check")
	})

	t.Run("unavailable scratch isolates remote errors", func(t *testing.T) {
		mixed := manifest + "\n[instructions.project]\nsource = \"guide.md\"\n"
		author := t.TempDir()
		testkit.WriteFile(t, author, "daem.toml", mixed)
		testkit.WriteFile(t, author, "guide.md", "local guide\n")
		nativefixture.RunLifecycleCommand(t, "lock", "--manifest", filepath.Join(author, "daem.toml"))

		root := t.TempDir()
		for _, name := range []string{"daem.toml", "daem.lock.toml", "guide.md"} {
			testkit.WriteFile(t, root, name, string(testkit.ReadFile(t, filepath.Join(author, name))))
		}
		path := filepath.Join(root, "daem.toml")
		t.Setenv("TMPDIR", filepath.Join(root, "missing"))

		stdout := nativefixture.RunLifecycleCommand(t, "status", "--manifest", path, "--json")
		plan := clijson.DecodePlan(t, []byte(stdout))
		reasons := make(map[string]string)
		for _, action := range plan.Actions {
			reasons[action.Destination] = action.Reason
		}
		if !plan.HasErrors || reasons["AGENTS.md"] != "missing_output" || reasons[".agents/skills/oracle"] != "missing_live_observation" {
			t.Fatalf("expected an independent local result and a blocked Git skill: %s", stdout)
		}

		if code, out, err := testkit.RunCapturedCLI("apply", "--manifest", path, "--yes"); code != 1 {
			t.Fatalf("apply with unavailable source: exit %d, %s%s", code, out, err)
		}
		testkit.AssertPathMissing(t, filepath.Join(root, ".daem"))
		testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))
	})

	t.Run("external creation", func(t *testing.T) {
		path := checkout(t)
		root := filepath.Dir(path)
		approval := preview(t, path)
		if err := os.Mkdir(filepath.Join(root, ".daem"), 0o700); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", path, "--only", "skill/oracle", "--expect-plan", approval, "--yes", "--json")
		if code != 1 {
			t.Fatalf("expected stale approval, got %d: %s%s", code, stdout, stderr)
		}
		report := clijson.DecodeApplyResult(t, []byte(stdout))
		if len(report.Errors) != 1 || report.Errors[0].Code != "stale_plan" {
			t.Fatalf("unexpected refusal: %s", stdout)
		}
		testkit.AssertPathMissing(t, filepath.Join(root, ".daem/state.json"))
		testkit.AssertPathMissing(t, filepath.Join(root, ".agents/skills/oracle"))
	})

	t.Run("stable approval and offline reuse", func(t *testing.T) {
		transport := gittransport.ServeSSH(t, origin)
		path := checkout(t)
		root := filepath.Dir(path)
		approval := preview(t, path)
		nativefixture.RunLifecycleCommand(t, "status", "--manifest", path, "--diff")
		nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--dry-run", "--diff")
		if preview(t, path) != approval {
			t.Fatal("source observation changed approval in an unchanged checkout")
		}
		testkit.AssertPathMissing(t, filepath.Join(root, ".daem"))

		nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--only", "skill/oracle", "--expect-plan", approval, "--yes")
		testkit.AssertFileContent(t, filepath.Join(root, ".agents/skills/oracle/SKILL.md"), skill)
		transport.GoOffline(t)
		before := transport.Contacts(t)
		nativefixture.RunLifecycleCommand(t, "status", "--manifest", path, "--check")
		if transport.Contacts(t) != before {
			t.Fatal("status did not reuse the pinned source after apply")
		}
	})
}

func TestFirstApplyGitDocumentDiffAndWrite(t *testing.T) {
	testkit.RequireGit(t)
	const content = "model = 'git-document'\n"
	origin := testkit.InitGitRepository(t, t.TempDir())
	testkit.WriteFile(t, origin, "prefs.toml", content)
	testkit.CommitRepository(t, origin, "add preferences")

	manifest := `version = 1
targets = ["codex"]
[[agent_config]]
id = "prefs"
path = "prefs.toml"
source = { git = "` + origin + `", path = "prefs.toml", ref = "main" }
ownership = "document"
`
	author := t.TempDir()
	testkit.WriteFile(t, author, "daem.toml", manifest)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", filepath.Join(author, "daem.toml"))

	root := t.TempDir()
	testkit.WriteFile(t, root, "daem.toml", manifest)
	testkit.WriteFile(t, root, "daem.lock.toml", string(testkit.ReadFile(t, filepath.Join(author, "daem.lock.toml"))))
	path := filepath.Join(root, "daem.toml")
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	diff := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--only", "agent-config/prefs", "--dry-run", "--diff")
	if !strings.Contains(diff, "git-document") {
		t.Fatalf("missing desired content in diff: %s", diff)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, ".daem"))
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatalf("temporary files after preview: %v, %v", entries, err)
	}

	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", path, "--yes")
	testkit.AssertFileContent(t, filepath.Join(root, ".codex/prefs.toml"), content)
}
