package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/gittransport"
)

func TestRunLockReusesPinnedRemoteCacheWithoutChangingPreviewPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test transport is unavailable")
	}
	testkit.RequireGit(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	origin := testkit.InitGitRepository(t, t.TempDir())
	testkit.WriteFile(t, origin, "skills/oracle/SKILL.md", "---\nname: oracle\ndescription: oracle\n---\n")
	commit := testkit.CommitRepository(t, origin, "add a pinned skill")
	transport := gittransport.ServeSSH(t, origin)

	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	lockPath := filepath.Join(root, "daem.lock.toml")
	testkit.WriteFile(t, root, "daem.toml", `version = 1
targets = ["codex"]

[[skill_group]]
source = { git = "ssh://git.example.invalid/repository.git", path = "skills", ref = "`+commit+`" }
include = ["glob:*"]
targets = ["codex"]
`)

	testkit.WriteFile(t, root, "gitconfig", "[trace2]\n\teventTarget = 1\n")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_TRACE", "1")
	t.Setenv("GIT_TRACE2_EVENT", "")

	lock := []string{"lock", "--manifest", manifest}
	if code, _, stderr := testkit.RunCapturedCLI(lock...); code != 0 {
		t.Fatalf("cold lock exited %d: %s", code, stderr)
	}
	cold := testkit.ReadFile(t, lockPath)
	locked, err := lockfile.Load(t.Context(), lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if skills := testkit.LockedSkills(t, locked); len(skills) != 1 || skills[0].ResolvedRef != commit {
		t.Fatalf("cold lock did not record the pinned skill: %v", skills)
	}

	transport.GoOffline(t)
	before := transport.Contacts(t)
	if before == 0 {
		t.Fatal("cold lock did not contact the origin")
	}
	if code, _, stderr := testkit.RunCapturedCLI(lock...); code != 0 {
		t.Fatalf("warm lock exited %d: %s", code, stderr)
	}
	if transport.Contacts(t) != before || !bytes.Equal(testkit.ReadFile(t, lockPath), cold) {
		t.Fatal("warm lock contacted the origin or changed the lockfile")
	}

	for _, args := range [][]string{{"outdated", "--check"}, {"update", "--dry-run"}} {
		if code, _, stderr := testkit.RunCapturedCLI(append(args, "--manifest", manifest)...); code != 0 || transport.Contacts(t) != before {
			t.Fatalf("%v consulted a fixed origin: %d %s", args, code, stderr)
		}
	}
	args := []string{"lock", "--dry-run"}
	before = transport.Contacts(t)
	code, _, stderr := testkit.RunCapturedCLI(append(args, "--manifest", manifest)...)
	if code == 0 || transport.Contacts(t) == before {
		t.Fatalf("%v did not report the unavailable origin from a cold preview cache: exit=%d, stderr=%s", args, code, stderr)
	}
	if !bytes.Equal(testkit.ReadFile(t, lockPath), cold) {
		t.Fatalf("%v changed the lockfile after source resolution failed", args)
	}
}
