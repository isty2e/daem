package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func namedSourcePair(t *testing.T, preferences string) (string, string) {
	t.Helper()
	root := t.TempDir()
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	testkit.WriteFile(t, workspace, "daem.toml", "version=1\ntargets=['codex']\n"+
		"[instructions.project]\nsource='guide.md'\n"+
		"[[agent_config]]\nid='preferences'\npath='config.toml'\nownership='keys'\nsource='"+preferences+"'\n")
	testkit.WriteFile(t, workspace, "guide.md", "model='selected'\n")
	testkit.WriteFile(t, workspace, "preferences.toml", "model='independent'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	return workspace, manifest
}

func TestNamedApplySourceIndependence(t *testing.T) {
	for _, tc := range []struct {
		selected, unavailable, destination, other, want string
	}{
		{"instruction/project", "preferences.toml", "AGENTS.md", ".codex/config.toml", "model='selected'\n"},
		{"agent-config/preferences", "guide.md", ".codex/config.toml", "AGENTS.md", "model='independent'\n"},
	} {
		t.Run(tc.selected, func(t *testing.T) {
			root, manifest := namedSourcePair(t, "preferences.toml")
			preview := func() string {
				t.Helper()
				out := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--dry-run", "--json", "--only", tc.selected)
				plan := clijson.DecodePlan(t, []byte(out))
				if len(plan.Actions) != 1 || plan.Fingerprint == "" {
					t.Fatalf("expected one approvable output: %s", out)
				}
				return plan.Fingerprint
			}
			approval := preview()
			if err := os.Remove(filepath.Join(root, tc.unavailable)); err != nil {
				t.Fatal(err)
			}
			if preview() != approval {
				t.Fatal("losing an independent source changed the selected plan")
			}

			for _, selection := range [][]string{nil, {"--ignore"}, {"--only", "instruction/project", "--only", "agent-config/preferences"}} {
				args := append([]string{"apply", "--manifest", manifest, "--yes"}, selection...)
				if code, stdout, stderr := testkit.RunCapturedCLI(args...); code != 1 {
					t.Fatalf("missing required source: %v got %d %s%s", selection, code, stdout, stderr)
				}
				testkit.AssertPathMissing(t, filepath.Join(root, tc.destination))
				testkit.AssertPathMissing(t, filepath.Join(root, tc.other))
			}

			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes", "--only", tc.selected, "--expect-plan", approval)
			destination := filepath.Join(root, tc.destination)
			if tc.selected == "instruction/project" {
				testkit.AssertFileContent(t, destination, tc.want)
			} else {
				nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, destination), tc.want, true)
			}
			testkit.AssertPathMissing(t, filepath.Join(root, tc.other))
		})
	}
}

func TestNamedApplySourceSharedInput(t *testing.T) {
	root, manifest := namedSourcePair(t, "guide.md")
	if err := os.Remove(filepath.Join(root, "guide.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"instruction/project", "agent-config/preferences"} {
		if code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--yes", "--only", name); code != 1 {
			t.Fatalf("missing shared input for %s: %d %s%s", name, code, stdout, stderr)
		}
	}
	testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))
	testkit.AssertPathMissing(t, filepath.Join(root, ".codex/config.toml"))
}

func TestNamedApplySourceOverlapWithUnselectedConfig(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	apply := []string{"apply", "--manifest", manifest, "--yes", "--only", "instruction/project"}
	nativefixture.RunLifecycleCommand(t, apply...)
	original := string(testkit.ReadFile(t, manifest))
	overlapping := strings.Replace(original, "source='preferences.toml'", "source='AGENTS.md'", 1)
	testkit.WriteFile(t, root, "daem.toml", overlapping)
	testkit.WriteFile(t, root, "guide.md", "model='updated'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	if code, stdout, stderr := testkit.RunCapturedCLI(apply...); code != 1 {
		t.Fatalf("overlapping source: got %d %s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "model='selected'\n")

	// Same input bytes at a different address no longer prevent the update.
	testkit.WriteFile(t, root, "daem.toml", original)
	testkit.WriteFile(t, root, "preferences.toml", "model='selected'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, apply...)
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "model='updated'\n")
}

func TestNamedApplyPreviewReportsBlockedInstruction(t *testing.T) {
	manifest := writeNamedInstructionWorkspace(t, "")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
	testkit.WriteFile(t, filepath.Dir(manifest), "AGENTS.md", "# Local edit\n")

	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--only", "instruction/project", "--dry-run", "--json", "--manifest", manifest)
	if code != 1 || stderr != "" {
		t.Fatalf("blocked preview exit = %d: %s%s", code, stdout, stderr)
	}
	plan := clijson.DecodePlan(t, []byte(stdout))
	if plan.Selection != "named" || !plan.HasErrors || plan.Fingerprint != "" ||
		len(plan.Actions) != 1 || plan.Actions[0].Reason != "drifted_output" {
		t.Fatalf("blocked preview did not report the selected drift without approval: %s", stdout)
	}
}

func TestNamedApplyApprovalRejectsChangedFileMode(t *testing.T) {
	manifest := writeNamedInstructionWorkspace(t, "")
	workspace := filepath.Dir(manifest)
	instructions := filepath.Join(workspace, "AGENTS.md")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
	testkit.WriteFile(t, workspace, "guide.md", "# After\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	scope := []string{"--only", "instruction/project", "--manifest", manifest}
	preview := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	plan := clijson.DecodePlan(t, []byte(preview))
	if plan.Fingerprint == "" {
		t.Fatalf("approved preview is missing a fingerprint: %s", preview)
	}
	if err := os.Chmod(instructions, 0o640); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := testkit.RunCapturedCLI(append([]string{"apply", "--yes", "--json", "--expect-plan", plan.Fingerprint}, scope...)...)
	if code != 1 || stderr != "" {
		t.Fatalf("old approval accepted a different selected file mode: %d\n%s%s", code, stdout, stderr)
	}
	report := clijson.DecodeApplyResult(t, []byte(stdout))
	if len(report.Errors) != 1 || report.Errors[0].Code != "stale_plan" {
		t.Fatalf("mode change did not invalidate approval: %s", stdout)
	}
	testkit.AssertFileContent(t, instructions, "# Before\n")
	nativefixture.RequireSharedMode(t, instructions, 0o640)

	// A change after write preparation still needs fresh approval before effects.
	preview = nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	plan = clijson.DecodePlan(t, []byte(preview))
	selection, err := applyworkflow.ParseNamedSelection([]string{"instruction/project"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := applyworkflow.PlanWrite(context.Background(), applyworkflow.CommandInput{
		ManifestPath: manifest, NamedSelection: selection, ExpectedFingerprint: plan.Fingerprint,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if err := os.Chmod(instructions, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := applyworkflow.ExecuteWithOptions(context.Background(), prepared, applyworkflow.ExecuteOptions{PlanWasDisclosed: true})
	if applyworkflow.ClassifyFailure(err, result).Reason() != applyworkflow.FailureReasonStalePlan || result.ExecutionAttempted {
		t.Fatalf("prepared write reused stale approval: %v", err)
	}
	testkit.AssertFileContent(t, instructions, "# Before\n")
}

func TestNamedApplyRefusalExplainsUnknownKey(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\n", "foreign=true\n")
	for _, jsonOutput := range []bool{false, true} {
		args := []string{"apply", "--dry-run", "--only", "agent-config/preferences", "--key", "/unknown", "--manifest", fixture.Manifest}
		if jsonOutput {
			args = append(args, "--json")
		}
		code, stdout, stderr := testkit.RunCapturedCLI(args...)
		if code != 1 {
			t.Fatalf("unknown atomic key exit = %d: %s%s", code, stdout, stderr)
		}
		diagnostic := clijson.FailureText(t, stdout, stderr, "apply", "operation", jsonOutput)
		if !strings.Contains(diagnostic, "--key") || !strings.Contains(diagnostic, "locked atomic key") {
			t.Fatalf("refusal does not identify the unmatched selector: %s", diagnostic)
		}
	}
}

func TestNamedApplyWholeConfigIncludesRetiredKeys(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\nb=2\n", "foreign=true\n")
	workspace := filepath.Dir(fixture.Manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", fixture.Manifest)
	testkit.WriteFile(t, workspace, "preferences.toml", "b=3\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--only", "agent-config/preferences", "--key", "/b", "--manifest", fixture.Manifest)
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "a=1\nb=3\nforeign=true\n", true)

	preview := nativefixture.RunLifecycleCommand(t, "apply", "--dry-run", "--json", "--only", "agent-config/preferences", "--manifest", fixture.Manifest)
	plan := clijson.DecodePlan(t, []byte(preview))
	removed := false
	for _, row := range plan.Actions {
		removed = removed || (row.Kind == "delete" && row.Reason == "removed_from_manifest" && slices.Equal(row.KeyPath, []string{"a"}))
	}
	if !removed || plan.Fingerprint == "" {
		t.Fatalf("whole-config preview did not disclose the retired key: %s", preview)
	}
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--expect-plan", plan.Fingerprint, "--only", "agent-config/preferences", "--manifest", fixture.Manifest)
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "b=3\nforeign=true\n", true)

	// With no current atomic keys there is still prior managed work to retire.
	testkit.WriteFile(t, workspace, "preferences.toml", "# No managed keys\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--only", "agent-config/preferences", "--manifest", fixture.Manifest)
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "foreign=true\n", true)
	nativefixture.RunLifecycleCommand(t, "status", "--check", "--manifest", fixture.Manifest)
}

func TestNamedApplyRefusesConfigScopeMove(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\n", "foreign=true\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", fixture.Manifest)
	before := string(testkit.ReadFile(t, fixture.Destination))
	updated := strings.Replace(string(testkit.ReadFile(t, fixture.Manifest)), "[[agent_config]]", "[[agent_config]]\nscope = \"global\"", 1)
	workspace := filepath.Dir(fixture.Manifest)
	updated = strings.Replace(updated, `source = "./preferences.toml"`, `source = "`+filepath.Join(workspace, "preferences.toml")+`"`, 1)
	testkit.WriteFile(t, workspace, "daem.toml", updated)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)

	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--only", "agent-config/preferences", "--key", "/a", "--yes", "--manifest", fixture.Manifest)
	if code != 1 || !strings.Contains(stderr, "previous placement") {
		t.Fatalf("named scope move did not explain its refusal: %d\n%s%s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, fixture.Destination, before)
	if _, err := os.Lstat(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("refused scope move wrote the new placement: %v", err)
	}
}

func TestNamedApplyApprovalIgnoresUnselectedSkillDiagnostic(t *testing.T) {
	manifest := writeNamedInstructionWorkspace(t, `
[[skill]]
name = "oracle"
source = { path = "skills/oracle", mode = "vendor" }
`)
	workspace := filepath.Dir(manifest)
	testkit.WriteFile(t, workspace, "skills/oracle/SKILL.md", "---\nname: oracle\ndescription: Review changes.\n---\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	scope := []string{"--only", "instruction/project", "--manifest", manifest}
	preview := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	initial := clijson.DecodePlan(t, []byte(preview))

	if err := os.Remove(filepath.Join(workspace, "skills/oracle/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, workspace, "skills/oracle/skill.md", "---\ndescription: Review changes.\n---\n")

	preview = nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--dry-run", "--json"}, scope...)...)
	current := clijson.DecodePlan(t, []byte(preview))
	if current.HasErrors || current.Fingerprint == "" || current.Fingerprint != initial.Fingerprint {
		t.Fatalf("unselected repair diagnostic affected named approval: %s", preview)
	}
	applied := nativefixture.RunLifecycleCommand(t, append([]string{"apply", "--yes", "--json", "--expect-plan", initial.Fingerprint}, scope...)...)
	if result := clijson.DecodeApplyResult(t, []byte(applied)); result.HasErrors || result.ActionCount != 1 {
		t.Fatalf("unselected repair diagnostic affected named result: %s", applied)
	}
	testkit.AssertFileContent(t, filepath.Join(workspace, "AGENTS.md"), "# Before\n")
}

func writeNamedInstructionWorkspace(t *testing.T, extraManifest string) string {
	t.Helper()
	root := t.TempDir()
	nativefixture.SetRecoveryEnvironment(t, root)
	workspace := filepath.Join(root, "workspace")
	testkit.WriteFile(t, workspace, "daem.toml", `version = 1
targets = ["pi"]

[instructions.project]
source = "guide.md"
`+extraManifest)
	testkit.WriteFile(t, workspace, "guide.md", "# Before\n")
	return filepath.Join(workspace, "daem.toml")
}
