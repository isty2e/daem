package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/test/testkit"
)

func TestManagementPolicyRestoresOnlySelectedGitChoices(t *testing.T) {
	testkit.RequireGit(t)
	root := t.TempDir()
	testkit.SetDefaultRootEnv(t, filepath.Join(root, "home"))
	repo := testkit.InitGitRepository(t, root)
	skill := func(name, body string) string {
		return "---\nname: " + name + "\ndescription: Example\n---\n" + body + "\n"
	}
	for _, name := range []string{"oracle", "lint"} {
		testkit.WriteFile(t, repo, "skills/"+name+"/SKILL.md", skill(name, "first"))
	}
	testkit.WriteFile(t, repo, "project.md", "first\n")
	first := testkit.CommitRepository(t, repo, "initial recipes")
	manifest, lock := filepath.Join(root, "daem.toml"), filepath.Join(root, "daem.lock.toml")
	testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version = 1
targets = ["codex", "pi"]

[instructions.project]
source = { git = %[1]q, path = "project.md", ref = "main" }

[[skill_group]]
source = { git = %[1]q, path = "skills", ref = "main" }
include = ["glob:*"]
targets = ["codex"]
install_mode = "copy"
`, filepath.ToSlash(repo)))
	run := func(want int, args ...string) string {
		t.Helper()
		code, out, problem := testkit.RunCapturedCLI(append(args, "--manifest", manifest)...)
		if code != want {
			t.Fatalf("%v: exit=%d stdout=%s stderr=%s", args, code, out, problem)
		}
		return out
	}
	run(0, "lock")
	initial := string(testkit.ReadFile(t, lock))
	testkit.WriteFile(t, repo, "skills/oracle/SKILL.md", skill("oracle", "second"))
	testkit.WriteFile(t, repo, "project.md", "second\n")
	second := testkit.CommitRepository(t, repo, "move branch")
	if err := os.Rename(repo, repo+".offline"); err != nil {
		t.Fatal(err)
	}

	var shared struct {
		Placements []struct{ Consumers, Managed []string }
	}
	data := run(0, "unmanage", "instruction/project", "--target", "pi", "--json")
	if err := json.Unmarshal([]byte(data), &shared); err != nil || len(shared.Placements) != 1 ||
		!slices.Equal(shared.Placements[0].Consumers, []string{"codex", "pi"}) ||
		!slices.Equal(shared.Placements[0].Managed, []string{"codex"}) {
		t.Fatalf("shared path: %s (%v)", data, err)
	}
	run(0, "unmanage", "skill", "oracle", "lint")
	excluded := string(testkit.ReadFile(t, manifest))
	contracted := string(testkit.ReadFile(t, lock))
	run(1, "manage", "skill", "oracle", "unknown")
	testkit.AssertFileContent(t, manifest, excluded)
	testkit.AssertFileContent(t, lock, contracted)

	if err := os.Rename(repo+".offline", repo); err != nil {
		t.Fatal(err)
	}
	check := func(revision, choice string, count int, args ...string) {
		t.Helper()
		before := string(testkit.ReadFile(t, manifest))
		previous := string(testkit.ReadFile(t, lock))
		for _, preview := range []bool{true, false} {
			cmd := append([]string{"manage", "--json"}, args...)
			if preview {
				cmd = append(cmd, "--dry-run")
			}
			data := run(0, cmd...)
			var result struct {
				Selected []struct{ Choice, Revision string }
			}
			if err := json.Unmarshal([]byte(data), &result); err != nil || len(result.Selected) != count {
				t.Fatalf("selection: %s (%v)", data, err)
			}
			for _, row := range result.Selected {
				if row.Choice != choice || row.Revision != revision {
					t.Fatalf("source choice: %s", data)
				}
			}
			if preview {
				testkit.AssertFileContent(t, manifest, before)
				testkit.AssertFileContent(t, lock, previous)
			}
		}
	}
	check(first, "retained", 2, "skill", "oracle", "lint")
	check(first, "retained", 1, "instruction", "project", "--target", "pi")
	testkit.AssertFileContent(t, lock, initial)

	run(0, "unmanage", "instruction/project")
	check(second, "selected", 2, "instruction/project")
	run(0, "apply", "--yes")
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "second\n")
	testkit.AssertFileContent(t, filepath.Join(root, ".agents", "skills", "oracle", "SKILL.md"), skill("oracle", "first"))
	run(0, "status", "--check")
}
