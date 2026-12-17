package cli_test

import (
	"bytes"
	"testing"

	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/test/testkit"
)

func TestRunAddNonPiMCPServerKeepsOrdinaryPiPackageSelector(t *testing.T) {
	project := newMCPCLIProject(t)
	const source = "npm:pi-mcp-adapter@3.0.0-rc.1"
	testkit.WriteFile(t, project.root, "daem.toml", `version = 1
targets = ["opencode", "pi"]

[[extension]]
id = "adapter"
targets = ["pi"]
scope = "project"
carrier = "pi-package"
source = { host_source = "`+source+`" }
`)
	var stdout, stderr bytes.Buffer
	exit := testkit.RunVerboseCLI([]string{
		"add", "mcp-server", "example", "node", "--arg", "server.js",
		"--manifest", project.manifestPath, "--target", "opencode", "--scope", "project",
	}, &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("add exit = %d; stdout = %q; stderr = %q", exit, stdout.String(), stderr.String())
	}

	locked, err := lockfile.Load(t.Context(), project.lockfilePath)
	if err != nil {
		t.Fatal(err)
	}
	var packageLocked, serverLocked bool
	for _, subject := range locked.Locked.Subjects() {
		switch subject.EntityID().Name() {
		case "adapter":
			carrier, present, err := lock.DelegatedRelationCarrierKey(subject)
			if err != nil || !present || carrier.Source().Ref() != source {
				t.Fatalf("locked package = %v, present = %t, err = %v; want %q", carrier, present, err, source)
			}
			packageLocked = true
		case "example":
			if bytes.Contains(testkit.ReadFile(t, project.lockfilePath), []byte("mcp_provider_contribution")) {
				t.Fatal("OpenCode MCP server was bound to a Pi provider")
			}
			serverLocked = true
		}
	}
	if !packageLocked || !serverLocked {
		t.Fatalf("lock contains package = %t, server = %t; want both", packageLocked, serverLocked)
	}

	stdout.Reset()
	stderr.Reset()
	exit = testkit.RunVerboseCLI([]string{
		"apply", "--manifest", project.manifestPath, "--target", "opencode", "--dry-run", "--json",
	}, &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("apply dry-run exit = %d; stdout = %q; stderr = %q", exit, stdout.String(), stderr.String())
	}
}
