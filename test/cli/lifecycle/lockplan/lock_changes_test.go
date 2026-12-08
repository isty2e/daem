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
	testkit.WriteFile(t, root, filepath.Base(manifest), header+retired+moved+"targets = [\"codex\", \"claude-code\"]\n"+instructions)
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
		"~ skill/moved":         {"targets (project): claude-code, codex -> codex"},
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

func TestLockAndOutdatedDistinguishSharedCoverageFromPlacementChanges(t *testing.T) {
	root := t.TempDir()
	const declaration = "\n[instructions.project]\nsource = \"instructions.md\"\n"
	const manifestPath = "daem.toml"
	manifest := filepath.Join(root, manifestPath)
	testkit.WriteFile(t, root, "instructions.md", "fixture instructions\n")
	testkit.WriteFile(t, root, manifestPath, "version = 1\ntargets = [\"codex\", \"opencode\"]\n"+declaration)
	if code, stdout, stderr := testkit.RunCapturedCLI("lock", "--manifest", manifest); code != 0 || stderr != "" {
		t.Fatalf("initial lock exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}
	lockfile := filepath.Join(root, "daem.lock.toml")
	contents := string(testkit.ReadFile(t, lockfile))

	for _, tc := range []struct {
		name      string
		rendering string
	}{
		{name: "only target coverage changes"},
		{name: "placement mode also changes", rendering: "\n[instructions.project.target.codex]\nmode = \"symlink\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testkit.WriteFile(t, root, manifestPath, "version = 1\ntargets = [\"codex\"]\n"+declaration+tc.rendering)

			code, preview, stderr := testkit.RunCapturedCLI("lock", "--dry-run", "--manifest", manifest)
			if code != 0 || stderr != "" {
				t.Fatalf("preview exited %d: stdout=%q stderr=%q", code, preview, stderr)
			}
			code, checked, stderr := testkit.RunCapturedCLI("outdated", "--check", "--manifest", manifest)
			if code != 1 || stderr != "" {
				t.Fatalf("outdated check exited %d: stdout=%q stderr=%q", code, checked, stderr)
			}

			fields := compactLockBlock(preview, "~ instruction/project")
			if fields != compactLockBlock(checked, "~ instruction/project") {
				t.Fatalf("default comparison differs:\n%s\n%s", preview, checked)
			}
			const transition = "      targets (project): codex, opencode -> codex"
			if tc.rendering == "" {
				if fields != transition {
					t.Fatalf("consumer-only change is not one coverage transition:\n%s", preview)
				}
			} else if strings.Contains(fields, transition) || !strings.Contains(fields, "placement contract:") {
				t.Fatalf("the consumer transition hid another placement change:\n%s", preview)
			}
			testkit.AssertFileContent(t, lockfile, contents)
			testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))
		})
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
