package cli_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestNativeKeyGroupBlockedPlan(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\nc=true\n", "a=false\nb=false\nc=false\n")
	before := testkit.ReadFile(t, fixture.Destination)
	for _, args := range [][]string{{"status", "--check"}, {"apply", "--dry-run"}, {"apply", "--yes"}} {
		args = append(args, "--manifest", fixture.Manifest)
		code, stdout, stderr := testkit.RunCapturedCLI(args...)
		text := stdout + stderr
		if code != 1 || !bytes.Equal(before, testkit.ReadFile(t, fixture.Destination)) {
			t.Fatalf("blocked group changed effects: %d %s", code, text)
		}
		if strings.Count(text, "agent-config/preferences  codex (project)") != 1 || strings.Count(text, `destination: ".codex/config.toml"`) != 1 {
			t.Fatalf("native declaration context was not grouped: %s", text)
		}
		if !strings.Contains(text, "3 output entries (current=0 pending=0 blocked=3)") || strings.Count(text, "document: blocked") != 1 {
			t.Fatalf("atomic counts or document refusal were lost: %s", text)
		}
		for _, key := range []string{"a", "b", "c"} {
			if !strings.Contains(text, "key: "+key+": blocked (unmanaged output exists)") {
				t.Fatalf("blocked key %s lost its own reason: %s", key, text)
			}
		}
		if strings.Contains(text, `blocked by "agent-config/preferences";`) {
			t.Fatalf("a declaration-only cause replaced key identity: %s", text)
		}
	}
}

func TestNativeKeyGroupRetainsCurrentSiblings(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\nc=true\n", "a=false\nb=false\nc=false\n")
	fingerprint := nativeReplacementFingerprint(t, fixture)
	nativefixture.RunRecoveryCommand(t, fixture, "none", "replace", "agent-config", "preferences", "--yes", "--expect-plan", fingerprint)
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=false\nb=true\nc=true\n")
	code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "none", "status", "--check")
	text := stdout + stderr
	if code != 1 || !strings.Contains(text, "current=2 pending=0 blocked=1") || strings.Count(text, "agent-config/preferences  codex (project)") != 1 {
		t.Fatalf("grouping changed status counts or context: %d %s", code, text)
	}
	for _, row := range []string{"key: a: blocked (drifted output)", "key: b: current", "key: c: current", "document: blocked by key a"} {
		if !strings.Contains(text, row) {
			t.Fatalf("key or document distinction %q was lost: %s", row, text)
		}
	}
}

func TestNativeKeyGroupAppliedResult(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\nc=true\n", "")
	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", fixture.Manifest, "--yes")
	if code != 0 {
		t.Fatalf("native Apply failed: %d %s %s", code, stdout, stderr)
	}
	_, result, present := strings.Cut(stdout, "Apply results:\n")
	if !present || strings.Count(result, "agent-config/preferences  codex (project)") != 1 || strings.Count(result, `destination: ".codex/config.toml"`) != 1 {
		t.Fatalf("confirmed result did not group atomic output entries: %s", stdout)
	}
	for _, key := range []string{"a", "b", "c"} {
		if !strings.Contains(result, "key: "+key+": added managed output") {
			t.Fatalf("applied key %s was omitted: %s", key, result)
		}
	}
	code, stdout, stderr = testkit.RunCapturedCLI("status", "--manifest", fixture.Manifest, "--check")
	if code != 0 || strings.Contains(stdout, "agent-config/preferences  codex (project)") || !strings.Contains(stdout, "current=3 pending=0 blocked=0") {
		t.Fatalf("healthy current groups must retain normal omission: %d %s %s", code, stdout, stderr)
	}
}

func TestNativeKeyGroupRetainsLiteralKeysAndJSONCounts(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "\"a.b\"=true\n\"\"=true\n[ext]\n\"a/b\"=true\n", "")
	code, text, stderr := testkit.RunCapturedCLI("apply", "--manifest", fixture.Manifest, "--dry-run")
	if code != 0 || strings.Count(text, "agent-config/preferences  codex (project)") != 1 {
		t.Fatalf("literal native keys were not grouped: %d %s %s", code, text, stderr)
	}
	for _, key := range []string{`"a.b"`, `""`, `ext."a/b"`} {
		if !strings.Contains(text, "key: "+key+": add managed output") {
			t.Fatalf("literal key identity %s was changed: %s", key, text)
		}
	}
	jsonText := requireNativeJSONCommand(t, "apply", "--manifest", fixture.Manifest, "--dry-run", "--json")
	plan := clijson.DecodePlan(t, []byte(jsonText))
	if len(plan.Actions) != 3 {
		t.Fatalf("grouping changed machine action granularity: %s", jsonText)
	}
	code, verbose, stderr := testkit.RunCapturedCLI("apply", "--manifest", fixture.Manifest, "--dry-run", "--verbose")
	if code != 0 || strings.Count(verbose, "\n  resource=") != 3 || strings.Count(verbose, "content_path=") != 3 {
		t.Fatalf("verbose key-level detail was compacted: %d %s %s", code, verbose, stderr)
	}
}

func TestNativeKeyGroupSharedDocumentRetainsOtherOwners(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\n", "a=false\nb=false\nc=false\n[mcp_servers.search]\ncommand='other'\n")
	workspace := filepath.Dir(fixture.Manifest)
	manifest := append(testkit.ReadFile(t, fixture.Manifest), []byte(`
[[agent_config]]
id = "other"
path = "config.toml"
source = "./other.toml"
ownership = "keys"
[[mcp_server]]
name = "search"
transport = "stdio"
command = "node"
`)...)
	testkit.WriteFile(t, workspace, "daem.toml", string(manifest))
	testkit.WriteFile(t, workspace, "other.toml", "c=true\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)
	before := testkit.ReadFile(t, fixture.Destination)
	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", fixture.Manifest, "--dry-run")
	text := stdout + stderr
	if code != 1 || !bytes.Equal(before, testkit.ReadFile(t, fixture.Destination)) {
		t.Fatalf("shared-owner preview changed effects: %d %s", code, text)
	}
	for _, reference := range []string{"agent-config/preferences  codex (project)", "agent-config/other  codex (project)", "mcp-server/search  codex (project)"} {
		if strings.Count(text, reference) != 1 {
			t.Fatalf("owner context %s was lost or duplicated: %s", reference, text)
		}
	}
	if !strings.Contains(text, "mcp-server/search  codex (project)\n    config: blocked\n    blocked: unmanaged output exists") {
		t.Fatalf("MCP subject lost its own blocker: %s", text)
	}
	for _, cause := range []string{`"agent-config/other" key c`, `"agent-config/preferences" key a`, `"agent-config/preferences" key b`} {
		if !strings.Contains(text, cause) {
			t.Fatalf("cross-owner blocker %s was hidden: %s", cause, text)
		}
	}
}

func TestNativeKeyGroupRemovalResult(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\n", "foreign='untouched'\n")
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", fixture.Manifest, "--yes")
	testkit.WriteFile(t, filepath.Dir(fixture.Manifest), filepath.Base(fixture.Manifest), "version=1\ntargets=['codex']\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", fixture.Manifest)

	for _, args := range [][]string{{"apply", "--dry-run"}, {"apply", "--yes"}} {
		args = append(args, "--manifest", fixture.Manifest)
		code, stdout, stderr := testkit.RunCapturedCLI(args...)
		if code != 0 || strings.Count(stdout, "agent-config/preferences  codex (project)") != 1 {
			t.Fatalf("removal lost declaration grouping: %d %s %s", code, stdout, stderr)
		}
		effect := "remove managed output"
		if args[1] == "--yes" {
			effect = "removed managed output"
		}
		for _, key := range []string{"a", "b"} {
			if !strings.Contains(stdout, "key: "+key+": "+effect) {
				t.Fatalf("removed key %s was lost: %s", key, stdout)
			}
		}
	}
	if actual := string(testkit.ReadFile(t, fixture.Destination)); actual != "foreign='untouched'\n" {
		t.Fatalf("removal changed unrelated host content: %s", actual)
	}
}

func TestNativeKeyGroupDiffRetainsObservedSibling(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\n", "")
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", fixture.Manifest)
	for _, example := range []struct {
		label, host string
		want        []string
	}{
		{"matches", "a=true\n", []string{"matches actual and desired"}},
		{"differs", "a=false\n", []string{"matches desired only", "actual: false", "desired: true"}},
	} {
		t.Run(example.label, func(t *testing.T) {
			testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), example.host)
			code, stdout, stderr := testkit.RunCapturedCLI("status", "--check", "--diff", "--manifest", fixture.Manifest)
			if code != 1 || stderr != "" {
				t.Fatalf("expected a reported blocker: %d\n%s%s", code, stdout, stderr)
			}
			_, retained, found := strings.Cut(stdout, "    key: a:")
			if !found {
				t.Fatalf("observed key is missing from the report:\n%s", stdout)
			}
			retained, _, _ = strings.Cut(retained, "\n    key:")
			for _, line := range example.want {
				if !strings.Contains(retained, line) {
					t.Errorf("wanted %q on the retained key:\n%s", line, stdout)
				}
			}
			testkit.AssertFileContent(t, fixture.Destination, example.host)
		})
	}
}

func TestNativeKeyGroupMissingKeyDoesNotImplyMissingSiblings(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=true\nb=true\n", "")
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", fixture.Manifest)
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=true\n")
	before := testkit.ReadFile(t, fixture.Destination)

	for _, args := range [][]string{{"status", "--check"}, {"apply", "--dry-run"}, {"apply", "--yes"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := testkit.RunCapturedCLI(append(args, "--manifest", fixture.Manifest)...)
			if code != 1 || !bytes.Equal(before, testkit.ReadFile(t, fixture.Destination)) {
				t.Fatalf("expected refusal without changing the file: exit=%d\n%s%s", code, stdout, stderr)
			}
			for _, row := range []string{
				"key: a: blocked (shared file blocked)",
				"key: b: blocked (missing output)",
				"document: blocked by key b;",
			} {
				if !strings.Contains(stdout+stderr, row) {
					t.Errorf("wanted %q:\n%s%s", row, stdout, stderr)
				}
			}
		})
	}

	t.Run("status JSON", func(t *testing.T) {
		code, stdout, stderr := testkit.RunCapturedCLI("status", "--check", "--json", "--manifest", fixture.Manifest)
		if code != 1 {
			t.Fatalf("expected nonzero blocked status: exit=%d\n%s%s", code, stdout, stderr)
		}
		plan := clijson.DecodePlan(t, []byte(stdout))
		if !plan.HasErrors || *plan.CheckClean {
			t.Fatalf("expected a blocked status:\n%s", stdout)
		}
		want := map[string]string{"a": "aggregate_sibling_blocked", "b": "missing_output"}
		for _, row := range plan.Actions {
			if row.Kind != "error" || len(row.KeyPath) != 1 || want[row.KeyPath[0]] != row.Reason {
				t.Fatalf("unexpected key diagnosis: key=%v kind=%s reason=%s", row.KeyPath, row.Kind, row.Reason)
			}
			delete(want, row.KeyPath[0])
		}
		if len(want) != 0 {
			t.Fatalf("missing key diagnoses: %v\n%s", want, stdout)
		}
	})

	t.Run("apply repair guidance", func(t *testing.T) {
		code, stdout, stderr := testkit.RunCapturedCLI("apply", "--dry-run", "--json", "--manifest", fixture.Manifest)
		if code != 1 {
			t.Fatalf("expected a refused apply preview: exit=%d\n%s%s", code, stdout, stderr)
		}
		result := clijson.DecodeFailure(t, stdout, "apply", "operation")
		for _, guidance := range result.Guidance {
			if guidance.Kind == "command" && strings.Join(guidance.Argv, " ") ==
				"daem replace agent-config preferences --key /b --dry-run --manifest "+fixture.Manifest {
				return
			}
		}
		t.Fatalf("expected replacement guidance for just the missing key:\n%s", stdout)
	})
}
