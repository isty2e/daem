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
	for _, line := range strings.Split(stdout, "\n") {
		switch {
		case strings.Contains(line, "skill/retired"):
			for _, want := range []string{"Removed resource", "codex", "claude-code", "(global)"} {
				if !strings.Contains(line, want) {
					t.Fatalf("full removal omits %q: %s", want, line)
				}
			}
		case strings.Contains(line, "instruction/project"):
			if !strings.Contains(line, "Removed resource") || !strings.Contains(line, "file source (project)") || !strings.Contains(line, "codex") {
				t.Fatalf("full file-resource removal lost its source scope or placements: %s", line)
			}
		case strings.Contains(line, "skill/moved"):
			if !strings.Contains(line, "Removed target") || !strings.Contains(line, "opencode (project)") {
				t.Fatalf("target removal lost its placement: %s", line)
			}
		}
	}

	preview := testkit.ExpectedShellCommand(t, "daem", "apply", "--manifest", manifest, "--dry-run")
	if !strings.Contains(stdout, "Preview changes with: "+preview) {
		t.Fatalf("preview hint changed manifest selection: %s", stdout)
	}
}
