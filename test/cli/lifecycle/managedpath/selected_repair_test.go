package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
)

func TestReplaceLockedSkillGroupChildOnly(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", `version=1
targets=["codex","claude-code"]
[[skill_group]]
names=["oracle","other"]
source={path="skills",mode="vendor"}
`)
	for _, name := range []string{"oracle", "other"} {
		testkit.WriteFile(t, root, "skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: review\n---\n")
	}
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--manifest", manifest, "--yes")
	host := filepath.Join(root, ".agents", "skills")
	testkit.WriteFile(t, host, "oracle/SKILL.md", "discard my edit\n")
	testkit.WriteFile(t, host, "other/SKILL.md", "not selected\n")
	other := filepath.Join(root, ".claude", "skills", "oracle")
	testkit.WriteFile(t, other, "SKILL.md", "separate placement\n")
	run := func(flags ...string) string {
		t.Helper()
		args := append([]string{"replace", "skill", "oracle", "--target", "codex", "--manifest", manifest}, flags...)
		return assertManagedSkillCLI(t, 0, args...)
	}
	out := run("--dry-run", "--json")
	var preview struct {
		Fingerprint string
		Command     string
		Count       int `json:"action_count"`
		Outputs     []struct {
			Action  string
			Members []struct{ Path, Action string }
		}
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil || preview.Command != "replace skill" || preview.Count != 1 || len(preview.Outputs) != 1 || len(preview.Outputs[0].Members) != 1 || preview.Outputs[0].Members[0].Path != "SKILL.md" || strings.Contains(out, "discard my edit") {
		t.Fatalf("skill preview: %s, %v", out, err)
	}
	testkit.WriteFile(t, host, "oracle/local-note", "changed after approval\n")
	run("--yes", "--expect-plan", preview.Fingerprint)
	testkit.AssertFileContent(t, filepath.Join(host, "oracle", "SKILL.md"), "---\nname: oracle\ndescription: review\n---\n")
	testkit.AssertFileContent(t, filepath.Join(other, "SKILL.md"), "separate placement\n")
	testkit.AssertFileContent(t, filepath.Join(host, "other", "SKILL.md"), "not selected\n")
	testkit.AssertFileContent(t, filepath.Join(host, "oracle", "local-note"), "changed after approval\n")
}

func TestReplaceInstructionWithUnrelatedNativeState(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", `version=1
targets=["codex"]
[instructions.project]
source="instructions.md"
[[agent_config]]
id="preferences"
path="config.toml"
source="preferences.toml"
ownership="keys"
`)
	testkit.WriteFile(t, root, "instructions.md", "locked instructions\n")
	testkit.WriteFile(t, root, "preferences.toml", "model='managed'\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--manifest", manifest, "--yes")
	state := filepath.Join(root, ".daem", "state.json")
	before := string(testkit.ReadFile(t, state))
	testkit.WriteFile(t, root, ".codex/config.toml", "model='local'\n")
	testkit.WriteFile(t, root, "AGENTS.md", "local instructions\n")
	out := assertManagedSkillCLI(t, 0, "replace", "instruction", "project", "--manifest", manifest, "--dry-run", "--json")
	var preview struct{ Fingerprint string }
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	assertManagedSkillCLI(t, 0, "replace", "instruction", "project", "--manifest", manifest, "--yes", "--expect-plan", preview.Fingerprint)
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "locked instructions\n")
	testkit.AssertFileContent(t, filepath.Join(root, ".codex", "config.toml"), "model='local'\n")
	testkit.AssertFileContent(t, state, before)
}
