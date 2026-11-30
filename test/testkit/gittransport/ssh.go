package gittransport

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// SSH records upstream calls while Git talks to a local upload-pack instead of
// making a network connection.
type SSH struct {
	dir string
}

func ServeSSH(t *testing.T, origin string) SSH {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	ssh := filepath.Join(dir, "ssh")
	const script = `#!/bin/sh
printf 'contact\n' >> "$DAEM_TEST_GIT_TRANSPORT/contacts" || exit 91
if [ -e "$DAEM_TEST_GIT_TRANSPORT/offline" ]; then exit 91; fi
exec "$DAEM_TEST_GIT_BIN" upload-pack "$DAEM_TEST_GIT_ORIGIN"
`
	if err := os.WriteFile(ssh, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "contacts"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_ALLOW_PROTOCOL", "ssh")
	t.Setenv("GIT_SSH_COMMAND", "'"+strings.ReplaceAll(ssh, "'", "'\\''")+"'")
	t.Setenv("GIT_SSH_VARIANT", "simple")
	t.Setenv("DAEM_TEST_GIT_TRANSPORT", dir)
	t.Setenv("DAEM_TEST_GIT_BIN", git)
	t.Setenv("DAEM_TEST_GIT_ORIGIN", origin)
	return SSH{dir: dir}
}

func (fixture SSH) GoOffline(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fixture.dir, "offline"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (fixture SSH) Contacts(t *testing.T) int {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(fixture.dir, "contacts"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(log), "contact\n")
}
