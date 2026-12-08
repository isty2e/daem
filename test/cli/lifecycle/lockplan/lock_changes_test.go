package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
)

func TestLockDistinguishesResourceRemovalFromTargetRemoval(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "agent setup.toml")
	const header = "version = 1\ntargets = [\"codex\", \"claude-code\", \"opencode\"]\n"
	retired := `
[[skill]]
name = "retired"
source = { path = "` + filepath.ToSlash(filepath.Join(root, "skills", "retired")) + `", mode = "vendor" }
scope = "global"
targets = ["codex", "claude-code"]
`
	const moved = `
[[skill]]
name = "moved"
source = { path = "skills/moved", mode = "vendor" }
scope = "project"
`
	const instructions = `
[instructions.project]
source = "instructions.md"
`
	testkit.WriteFile(t, root, "instructions.md", "fixture instructions\n")
	for _, name := range []string{"retired", "moved"} {
		testkit.WriteFile(t, root, "skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: fixture\n---\n")
	}
	testkit.WriteFile(t, root, filepath.Base(manifest), header+retired+moved+"targets = [\"codex\", \"opencode\"]\n"+instructions)
	if code, stdout, stderr := testkit.RunCapturedCLI("lock", "--manifest", manifest); code != 0 {
		t.Fatalf("initial lock exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}

	testkit.WriteFile(t, root, filepath.Base(manifest), header+moved+"targets = [\"codex\"]\n")
	code, stdout, stderr := testkit.RunCapturedCLI("lock", "--manifest", manifest)
	if code != 0 || stderr != "" {
		t.Fatalf("lock exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}

	disclosure, list := strings.Index(stdout, "No changes applied to your agents."), strings.Index(stdout, "Lockfile changes:")
	if disclosure < 0 || list <= disclosure {
		t.Fatalf("lock output did not separate lockfile changes from agent effects: %s", stdout)
	}
	if strings.Count(stdout, "skill/retired") != 1 || strings.Count(stdout, "skill/moved") != 1 {
		t.Fatalf("lock output does not account for both removals once: %s", stdout)
	}
	if strings.Count(stdout, "instruction/project") != 1 {
		t.Fatalf("lock split removal of a resource with a scoped file source: %s", stdout)
	}
	for heading, fields := range map[string][]string{
		"- skill/retired":       {"codex (global)", "claude-code (global)"},
		"- instruction/project": {"file source: project", "targets: codex, opencode (project)", "targets: claude-code (project)"},
		"~ skill/moved":         {"targets (project): codex, opencode -> codex"},
	} {
		block := compactLockBlock(stdout, heading)
		for _, field := range fields {
			if !strings.Contains(block, field) {
				t.Fatalf("%s omits %q:\n%s", heading, field, stdout)
			}
		}
	}

	preview := testkit.ExpectedShellCommand(t, "daem", "apply", "--manifest", manifest, "--dry-run")
	if !strings.Contains(stdout, "Preview changes with: "+preview) {
		t.Fatalf("preview hint changed manifest selection: %s", stdout)
	}
}

func compactLockBlock(output, heading string) string {
	_, rest, found := strings.Cut(output, "  "+heading+"\n")
	if !found {
		return ""
	}
	var fields []string
	for line := range strings.SplitSeq(rest, "\n") {
		if !strings.HasPrefix(line, "      ") {
			break
		}
		fields = append(fields, line)
	}
	return strings.Join(fields, "\n")
}
