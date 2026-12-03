//go:build unix

package tooling

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCIDocsOnlyRequiresACompleteDocumentationMergeDiff(t *testing.T) {
	classifier := filepath.Join(findRepoRoot(t), "tools", "ci-docs-only.sh")
	for _, test := range []struct {
		name    string
		files   []string
		docs    bool
		symlink bool
		rename  bool
	}{
		{name: "documentation", files: []string{"README.md", "docs/recovery guide.md", "architecture/domain/settlement.c4", "openspec/specs/cli-protocol/spec.md"}, docs: true},
		{name: "mixed", files: []string{"docs/guide.md", "cmd/daem/input.go"}},
		{name: "example", files: []string{"examples/daem.toml"}},
		{name: "schema", files: []string{"schemas/manifest.json"}},
		{name: "installer input", files: []string{"docs/install.md"}},
		{name: "unknown", files: []string{"docs/fixtures/fixture.md"}},
		{name: "symlink", symlink: true},
		{name: "code renamed as documentation", rename: true},
		{name: "empty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			environment := append(isolatedFixtureEnvironment(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
			git := func(args ...string) string {
				t.Helper()
				command := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture", "-c", "commit.gpgsign=false"}, args...)...)
				command.Dir = root
				command.Env = environment
				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, output)
				}
				return strings.TrimSpace(string(output))
			}
			create := func(relative string) {
				t.Helper()
				file := filepath.Join(root, relative)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("fixture\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git("init", "-q", "--initial-branch=main")
			create("before.go")
			git("add", "before.go")
			git("commit", "-qm", "base")
			base := git("rev-parse", "HEAD")
			git("switch", "-qc", "topic")
			for _, file := range test.files {
				create(file)
			}
			if test.rename {
				if err := os.Rename(filepath.Join(root, "before.go"), filepath.Join(root, "renamed.md")); err != nil {
					t.Fatal(err)
				}
			}
			if test.symlink {
				if err := os.Symlink("before.go", filepath.Join(root, "README.md")); err != nil {
					t.Fatal(err)
				}
			}
			git("add", "-A")
			git("commit", "-qm", "change", "--allow-empty")
			head := git("rev-parse", "HEAD")
			git("switch", "-q", "main")
			git("merge", "--no-ff", "-qm", "merge", "topic")

			check := func(before, tip string, want bool) {
				t.Helper()
				command := exec.CommandContext(t.Context(), "bash", classifier, before, tip)
				command.Dir = root
				command.Env = environment
				output, err := command.CombinedOutput()
				if want {
					if err != nil {
						t.Fatalf("classifier did not admit documentation: %v\n%s", err, output)
					}
					return
				}
				var rejected *exec.ExitError
				if !errors.As(err, &rejected) || rejected.ExitCode() != 1 {
					t.Fatalf("classifier did not refuse the skip: %v\n%s", err, output)
				}
			}
			check(base, head, test.docs)
			if test.docs {
				check(base, base, false)
				check(head, head, false)
				git("switch", "-q", "topic")
				check(base, head, false)
			}
		})
	}
}
