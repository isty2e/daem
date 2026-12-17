package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/doctorenv"
)

func TestDoctorReportsPiMCPReaderEvidenceWithoutInvokingPi(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	agent := filepath.Join(root, "agent")
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	testkit.SetDefaultRootEnv(t, root)
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", `version = 1
targets = ["pi"]
[[mcp_server]]
name = "context7"
scope = "project"
transport = "stdio"
command = "node"
`)
	testkit.WriteFile(t, agent, "settings.json", `{"extensions":["!builtin:mcp"],"packages":["npm:pi-mcp-adapter@3.0.0-rc.1"]}`)
	testkit.WriteFile(t, agent, "npm/node_modules/pi-mcp-adapter/package.json", `{"name":"pi-mcp-adapter","version":"3.0.0-rc.1"}`)
	testkit.WriteFile(t, agent, "mcp.json", `{"mcpServers":{"context7":{"command":"global-server"},"unrelated":{"command":"private-sibling"}}}`)
	testkit.WriteFile(t, root, ".pi/mcp.json", `{"mcpServers":{"context7":{"command":"project-server"}}}`)

	packageDir := filepath.Join(root, "pi-package")
	executable := filepath.Join(packageDir, "dist", "pi")
	testkit.WriteFile(t, packageDir, "dist/pi", "#!/bin/sh\nprintf '%s' ran > \"$DAEM_TEST_PI_CALLS\"\n")
	if err := os.Chmod(executable, 0o700); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, packageDir, "package.json", `{"name":"@earendil-works/pi-coding-agent","version":"4.2.0","bin":{"pi":"dist/pi"}}`)
	t.Setenv("PATH", filepath.Dir(executable))
	doctorenv.WithFakeGit(t, "git version test")
	log := filepath.Join(root, "calls")
	t.Setenv("DAEM_TEST_PI_CALLS", log)

	var stdout, stderr bytes.Buffer
	if exit := testkit.RunVerboseCLI([]string{"doctor", "--manifest", manifest, "--target", "pi", "--json"}, &stdout, &stderr); exit != 0 || stderr.Len() != 0 {
		t.Fatalf("doctor exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	payload := decodeDoctorJSONTestPayload(t, stdout.Bytes())
	assertDoctorJSONCheck(t, payload, "warn", "pi_mcp_reader_selection")
	assertDoctorJSONCheck(t, payload, "warn", "pi_mcp_builtin_selection")
	assertDoctorJSONCheck(t, payload, "warn", "pi_mcp_scope_overlap")
	for _, removed := range []string{"pi_mcp_builtin_version", "pi_mcp_adapter_version", "4.2.0", "3.0.0-rc.1"} {
		if strings.Contains(stdout.String(), removed) {
			t.Errorf("obsolete reader metadata %q: %s", removed, stdout.String())
		}
	}
	code, human, errOut := testkit.RunCapturedCLI("doctor", "--manifest", manifest, "--target", "pi", "--verbose")
	if code != 0 || !strings.Contains(human, "Adapter") || !strings.Contains(human, "builtin") || strings.Contains(human+errOut, "4.2.0") {
		t.Fatalf("passive doctor: %d %s %s", code, human, errOut)
	}
	if strings.Contains(stdout.String(), "private-sibling") {
		t.Fatal("diagnostic disclosed unrelated entry contents")
	}
	testkit.WriteFile(t, agent, "settings.json", `{"credential":"private-fixture",`)
	code, unavailable, errOut := testkit.RunCapturedCLI("doctor", "--manifest", manifest, "--target", "pi", "--json")
	if code != 0 || strings.Contains(unavailable+errOut, "private-fixture") {
		t.Fatalf("unsafe unavailable evidence: %d %s %s", code, unavailable, errOut)
	}
	assertDoctorJSONCheck(t, decodeDoctorJSONTestPayload(t, []byte(unavailable)), "skipped", "pi_mcp_reader_selection")
	testkit.AssertPathMissing(t, log)
}
