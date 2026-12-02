package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestGlobalInstructionComparisonKeepsOwnershipAndBaselineSeparate(t *testing.T) {
	root := t.TempDir()
	nativefixture.SetRecoveryEnvironment(t, root)
	destination := filepath.Join(os.Getenv("HOME"), ".claude", "CLAUDE.md")

	workspace := func(name string) string {
		t.Helper()
		base := filepath.Join(root, name)
		testkit.WriteFile(t, base, "instruction.md", "installed\n")
		testkit.WriteFile(t, base, "daem.toml", "version=1\ntargets=['claude-code']\n[instructions.global]\nsource='"+filepath.Join(base, "instruction.md")+"'\n")
		manifest := filepath.Join(base, "daem.toml")
		nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
		return manifest
	}
	status := func(manifest string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, "status", "--diff", "--manifest", manifest)
	}

	owner := workspace("owner")
	if report := status(owner); !strings.Contains(report, "installed baseline: not recorded") {
		t.Fatal(report)
	}
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", owner)
	testkit.WriteFile(t, filepath.Dir(destination), filepath.Base(destination), "local edit\n")
	if report := status(owner); !strings.Contains(report, "matches desired only") || !strings.Contains(report, "-local edit") {
		t.Fatal(report)
	}

	other := workspace("other")
	if report := status(other); !strings.Contains(report, "installed baseline: not recorded") || strings.Contains(report, "local edit") {
		t.Fatal(report)
	}

	testkit.WriteFile(t, filepath.Dir(destination), filepath.Base(destination), "installed\n")
	testkit.WriteFile(t, filepath.Dir(owner), "instruction.md", "new release\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", owner)
	if report := status(owner); !strings.Contains(report, "matches actual only") || !strings.Contains(report, "+new release") {
		t.Fatal(report)
	}
}
