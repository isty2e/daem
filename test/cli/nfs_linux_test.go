//go:build linux

package cli_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/isty2e/daem/test/testkit"
)

func newNFSCLIEnvironment(t *testing.T) (string, string) {
	t.Helper()
	base := os.Getenv("DAEM_TEST_NFS_ROOT")
	if base == "" {
		t.Skip("set DAEM_TEST_NFS_ROOT to a writable NFS directory")
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(base, &stat); err != nil {
		t.Fatal(err)
	}
	if stat.Type != unix.NFS_SUPER_MAGIC {
		t.Fatal("DAEM_TEST_NFS_ROOT must be on NFS")
	}
	root, err := os.MkdirTemp(base, "daem-nfs-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return root, home
}

func TestNFSConcurrentGitCacheBootstrap(t *testing.T) {
	root, home := newNFSCLIEnvironment(t)
	testkit.RequireGit(t)
	first := testkit.InitGitRepository(t, filepath.Join(root, "first"))
	second := testkit.InitGitRepository(t, filepath.Join(root, "second"))
	firstContent := "---\nname: first\ndescription: first source\n---\nfirst\n"
	secondContent := "---\nname: second\ndescription: second source\n---\nsecond\n"
	testkit.WriteFile(t, first, "SKILL.md", firstContent)
	testkit.WriteFile(t, second, "SKILL.md", secondContent)
	testkit.CommitRepository(t, first, "test: first source")
	testkit.CommitRepository(t, second, "test: second source")

	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	testkit.WriteFile(t, workspace, "daem.toml", fmt.Sprintf(`version = 1
 targets = ["codex"]
 [defaults]
 scope = "global"
 install_mode = "copy"
 [[skill]]
 name = "first"
 source = { git = %q, path = ".", ref = "main" }
 [[skill]]
 name = "second"
 source = { git = %q, path = ".", ref = "main" }
`, first, second))

	for _, command := range [][]string{
		{"lock"},
		{"doctor", "--json"},
		{"apply", "--dry-run"},
		{"apply", "--yes"},
		{"status", "--check"},
		{"lock"},
		{"apply", "--yes"},
		{"doctor", "--json"},
	} {
		args := append(command, "--manifest", manifest)
		exit, stdout, stderr := testkit.RunCapturedCLI(args...)
		if exit != 0 {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, exit, stdout, stderr)
		}
	}
	testkit.AssertFileContent(t, filepath.Join(home, ".agents", "skills", "first", "SKILL.md"), firstContent)
	testkit.AssertFileContent(t, filepath.Join(home, ".agents", "skills", "second", "SKILL.md"), secondContent)
	if err := filepath.WalkDir(filepath.Join(workspace, ".daem"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".daem-tmp-") {
			return fmt.Errorf("reserved publication residue remains at %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNFSSingleClientLifecycle(t *testing.T) {
	root, home := newNFSCLIEnvironment(t)
	run := func(args ...string) string {
		t.Helper()
		exit, stdout, stderr := testkit.RunCapturedCLI(args...)
		if exit != 0 {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, exit, stdout, stderr)
		}
		return stdout
	}
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	testkit.WriteFile(t, workspace, "daem.toml", `version = 1
 targets = ["codex"]

 [[skill]]
 name = "probe"
 scope = "global"
 source = { path = "`+filepath.Join(workspace, "skills", "probe")+`", mode = "vendor" }
`)
	installed := filepath.Join(home, ".agents", "skills", "probe", "SKILL.md")
	for _, content := range []string{
		"---\nname: probe\ndescription: initial\n---\nfirst\n",
		"---\nname: probe\ndescription: updated\n---\nsecond\n",
	} {
		testkit.WriteFile(t, workspace, "skills/probe/SKILL.md", content)
		run("lock", "--manifest", manifest)
		run("apply", "--manifest", manifest, "--dry-run")
		run("apply", "--manifest", manifest, "--yes")
		testkit.AssertFileContent(t, installed, content)
		run("status", "--manifest", manifest, "--check")
		run("apply", "--manifest", manifest, "--yes")
	}
	before := string(testkit.ReadFile(t, installed))
	for _, command := range []string{"unmanage", "release", "manage", "adopt"} {
		args := []string{command, "skill", "probe", "--manifest", manifest}
		run(append(args, "--dry-run")...)
		if command == "adopt" || command == "release" {
			args = append(args, "--yes")
		}
		run(args...)
		testkit.AssertFileContent(t, installed, before)
		if command == "release" || command == "manage" {
			run("lock", "--manifest", manifest)
		}
	}
	run("status", "--manifest", manifest, "--check")

	doctor := run("doctor", "--manifest", manifest, "--json")
	var report struct {
		HasErrors bool `json:"has_errors"`
	}
	if err := json.Unmarshal([]byte(doctor), &report); err != nil {
		t.Fatal(err)
	}
	if report.HasErrors {
		t.Fatalf("doctor reported errors: %s", doctor)
	}

	testkit.WriteFile(t, workspace, "daem.toml", "version = 1\ntargets = [\"codex\"]\n")
	run("lock", "--manifest", manifest)
	run("apply", "--manifest", manifest, "--yes")
	if _, err := os.Lstat(filepath.Dir(installed)); !os.IsNotExist(err) {
		t.Fatalf("removed skill still exists: %v", err)
	}

	fixture := writeInterruptedRecoveryFixture(t, filepath.Join(root, "interrupted"), home)
	if exit, _, _ := testkit.RunCapturedCLI("doctor", "--manifest", fixture.manifestPath, "--json"); exit == 0 {
		t.Fatal("doctor ran through an active recovery journal")
	}
	run("recover", "--manifest", fixture.manifestPath, "--dry-run")
	testkit.AssertFileContent(t, fixture.hostPath, "after\n")
	recovery := startWorkspaceMutationHelper(t, []string{"recover", "--manifest", fixture.manifestPath, "--yes"})
	t.Cleanup(recovery.kill)
	recovery.start(t)
	if err := waitWorkspaceMutationHelper(t, recovery); err != nil {
		t.Fatalf("recover in a new process: %v; stderr=%s", err, recovery.stderr.String())
	}
	testkit.AssertFileContent(t, fixture.hostPath, "old\n")
	if _, err := os.Lstat(fixture.operationDir); !os.IsNotExist(err) {
		t.Fatalf("recovered journal still exists: %v", err)
	}
}
