package cli_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestSelectedSkillRecoveryAcrossStatePublication(t *testing.T) {
	for _, boundary := range []string{"selected-host", "selected-state"} {
		t.Run(boundary, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nativefixture.SetRecoveryEnvironment(t, root)
			workspace := filepath.Join(root, "workspace")
			host := filepath.Join(workspace, ".agents", "skills", "oracle")
			fixture := nativefixture.RecoveryFixture{Manifest: filepath.Join(workspace, "daem.toml"), Destination: filepath.Join(host, "SKILL.md")}
			testkit.WriteFile(t, workspace, "daem.toml", `version=1
targets=["codex"]
[[skill]]
name="oracle"
source={path="oracle",mode="vendor"}
`)
			const doc = "---\nname: oracle\ndescription: example\n---\n"
			testkit.WriteFile(t, workspace, "oracle/SKILL.md", doc)
			run := func(args ...string) string {
				t.Helper()
				_, out, _ := nativefixture.RunRecoveryCommand(t, fixture, "none", args...)
				return out
			}
			run("lock")
			run("apply", "--yes")
			testkit.WriteFile(t, host, "SKILL.md", "local edits\n")
			testkit.WriteFile(t, workspace, "oracle/added", "new member\n")
			run("lock")
			var approval struct{ Fingerprint string }
			args := []string{"replace", "skill", "oracle"}
			if err := json.Unmarshal([]byte(run(append(args, "--dry-run", "--json")...)), &approval); err != nil {
				t.Fatal(err)
			}
			code, out, detail := nativefixture.InvokeRecoveryCommand(t, fixture, boundary, append(args, "--yes", "--expect-plan", approval.Fingerprint)...)
			if code != nativefixture.RecoveryExit {
				t.Fatalf("did not reach %s: %v %s %s", boundary, code, out, detail)
			}
			testkit.AssertFileContent(t, fixture.Destination, doc)
			testkit.WriteFile(t, host, "cache.local", "added after interruption\n")
			if boundary == "selected-state" {
				testkit.WriteFile(t, host, "SKILL.md", "postcommit edit\n")
			}
			var recovery struct {
				Classification string
				Actions        []struct{ Members []string }
			}
			if err := json.Unmarshal([]byte(run("recover", "--dry-run", "--json")), &recovery); err != nil {
				t.Fatal(err)
			}
			if boundary == "selected-host" && (recovery.Classification != "needs_rollback" || len(recovery.Actions) == 0 || len(recovery.Actions[0].Members) != 2) {
				t.Fatalf("incorrect recovery selection: %+v", recovery)
			}
			if boundary == "selected-state" && recovery.Classification != "clean_after" {
				t.Fatalf("incorrect committed classification: %+v", recovery)
			}
			run("recover", "--yes", "--json")
			if boundary == "selected-host" {
				testkit.AssertFileContent(t, fixture.Destination, "local edits\n")
			} else {
				testkit.AssertFileContent(t, fixture.Destination, "postcommit edit\n")
			}
			testkit.AssertFileContent(t, filepath.Join(host, "cache.local"), "added after interruption\n")
			testkit.AssertNoRecoveryArtifacts(t, workspace)
		})
	}
}
