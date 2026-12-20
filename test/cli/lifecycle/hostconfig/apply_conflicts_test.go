package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	clipkg "github.com/isty2e/daem/internal/cli"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestApplyIgnoreDefersNewConflictWithoutAuthorizer(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a='declared'\nb='before'\n", "foreign='keep'\n")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	host := "a='host'\nb='before'\nforeign='keep'\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), host)
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "a='declared'\nb='after'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	ctx := context.Background()
	strict, err := applyworkflow.PlanWrite(ctx, applyworkflow.CommandInput{ManifestPath: manifest})
	defer strict.Close()
	if err == nil {
		t.Fatal("ordinary apply admitted a conflicting managed key")
	}

	// Start with no conflicts, then change A before the first host write.
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination),
		"a='declared'\nb='before'\nforeign='keep'\n")
	input := applyworkflow.CommandInput{ManifestPath: manifest, ConflictPolicy: applyworkflow.IgnoreConflicts}
	prepared, err := applyworkflow.PlanWrite(ctx, input)
	defer prepared.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(prepared.DeferredOutputs); got != 0 {
		t.Fatalf("expected no initially deferred outputs, got %d", got)
	}
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), host)
	applied, err := applyworkflow.ExecuteWithOptions(ctx, prepared, applyworkflow.ExecuteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if applied.ActionCount != 1 || len(applied.DeferredOutputs) != 1 || !applied.DeferredOutputs[0].Late {
		t.Fatalf("result reported %d effects and %d deferrals", applied.ActionCount, len(applied.DeferredOutputs))
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination),
		"a='host'\nb='after'\nforeign='keep'\n", true)
	requireApplySelectionDrift(t, manifest, "a")
}

func TestApplyIgnoreReportsDeferredWork(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a='declared'\nb='before'\n", "foreign='keep'\n")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	host := "a='host'\nb='before'\nforeign='keep'\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), host)
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "a='declared'\nb='after'\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	preview := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--dry-run", "--json", "--manifest", manifest)
	plan := clijson.DecodePlan(t, []byte(preview))
	if plan.Selection != "ready" || plan.HasErrors || plan.Fingerprint != "" ||
		len(plan.DeferredOutputs) != 1 || !slices.Equal(plan.DeferredOutputs[0].KeyPath, []string{"a"}) ||
		len(plan.Actions) != 1 || !slices.Equal(plan.Actions[0].KeyPath, []string{"b"}) {
		t.Fatalf("ignore preview did not separate ready and deferred work: %s", preview)
	}
	testkit.AssertFileContent(t, fixture.Destination, host)

	stdout := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(stdout))
	if applied.Selection != "ready" || applied.HasErrors || applied.ActionCount != 1 || len(applied.DeferredOutputs) != 1 {
		t.Fatalf("ignore result did not report applied and deferred work: %s", stdout)
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination),
		"a='host'\nb='after'\nforeign='keep'\n", true)
	requireApplySelectionDrift(t, manifest, "a")

	statefile := applied.StatefilePath
	if statefile == "" {
		t.Fatal("apply did not report its statefile")
	}
	before := nativefixture.SnapshotRecoveryPaths(t, statefile)
	stdout = nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied = clijson.DecodeApplyResult(t, []byte(stdout))
	if applied.HasErrors || applied.ActionCount != 0 || len(applied.DeferredOutputs) != 1 {
		t.Fatalf("all-deferred apply was not distinct from full convergence: %s", stdout)
	}
	if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, statefile)) {
		t.Fatal("all-deferred apply changed management records")
	}
}

func TestApplyIgnoreDiffUsesOnlyTheExecutableCopies(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	workspace := filepath.Join(root, "workspace")
	manifest := filepath.Join(workspace, "daem.toml")
	testkit.WriteFile(t, workspace, "daem.toml", `version = 1
targets = ["codex"]
[[agent_config]]
id = "first"
path = "first.toml"
source = "./first.toml"
ownership = "document"
[[agent_config]]
id = "second"
path = "second.toml"
source = "./second.toml"
ownership = "document"
`)
	testkit.WriteFile(t, workspace, "first.toml", "a=1\n")
	testkit.WriteFile(t, workspace, "second.toml", "b=1\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
	testkit.WriteFile(t, workspace, ".codex/first.toml", "a=2\n")
	testkit.WriteFile(t, workspace, "first.toml", "a=3\n")
	testkit.WriteFile(t, workspace, "second.toml", "b=3\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	inspection := nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--diff")
	if !strings.Contains(inspection, "-a=2") || !strings.Contains(inspection, "+a=3") || !strings.Contains(inspection, "+b=3") {
		t.Fatalf("missing independent comparisons: %s", inspection)
	}
	preview := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--ignore", "--dry-run", "--diff")
	if strings.Contains(preview, "a=2") || strings.Contains(preview, "a=3") || !strings.Contains(preview, "-b=1") || !strings.Contains(preview, "+b=3") {
		t.Fatalf("expected only the executable copy: %s", preview)
	}
	testkit.AssertFileContent(t, filepath.Join(workspace, ".codex/first.toml"), "a=2\n")
	testkit.AssertFileContent(t, filepath.Join(workspace, ".codex/second.toml"), "b=1\n")
}

func TestApplyIgnoreDefersBothSidesOfConfigMove(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\n", "")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
	const host = "a=2\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), host)

	workspace := filepath.Dir(manifest)
	moved := strings.Replace(string(testkit.ReadFile(t, manifest)), "[[agent_config]]", "[[agent_config]]\nscope = \"global\"", 1)
	moved = strings.Replace(moved, "source = \"./preferences.toml\"", "source = \""+filepath.Join(workspace, "preferences.toml")+"\"", 1)
	testkit.WriteFile(t, workspace, "daem.toml", moved)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	out := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(out))
	if applied.ActionCount != 0 || len(applied.DeferredOutputs) != 2 || applied.HasErrors {
		t.Fatalf("ignore split a configuration move: %s", out)
	}
	testkit.AssertFileContent(t, fixture.Destination, host)
	if _, err := os.Stat(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("ignore installed a new placement alongside a deferred old one: %v", err)
	}
}

func TestApplyIgnoreLeavesUnreadableDocumentAlone(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\nb=2\n", "")
	manifest := fixture.Manifest
	workspace := filepath.Dir(manifest)
	original := string(testkit.ReadFile(t, manifest))
	testkit.WriteFile(t, workspace, "daem.toml", original+"\n[instructions.project]\nsource = \"guide.md\"\n")
	testkit.WriteFile(t, workspace, "guide.md", "# Before\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	const unreadable = "a = [\n"
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), unreadable)
	testkit.WriteFile(t, workspace, "guide.md", "# After\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	out := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(out))
	if applied.ActionCount != 1 || len(applied.DeferredOutputs) != 2 || applied.HasErrors {
		t.Fatalf("ignore did not separate the unreadable document from the independent instruction: %s", out)
	}
	testkit.AssertFileContent(t, fixture.Destination, unreadable)
	testkit.AssertFileContent(t, filepath.Join(workspace, "AGENTS.md"), "# After\n")
}

func TestApplyInteractiveNewConflictUsesInvocationChoice(t *testing.T) {
	for _, example := range []struct {
		name, first, next     string
		wantPrompts, wantExit int
		wantC                 string
	}{
		{"ask about new conflict", "y", "y", 2, 0, "after"},
		{"ignore all later conflicts", "a", "", 1, 0, "after"},
		{"stop at new conflict", "y", "n", 2, 1, "before"},
	} {
		t.Run(example.name, func(t *testing.T) {
			fixture := nativefixture.NewPresentation(t, "a='before'\nb='before'\nc='before'\n", "foreign='keep'\n")
			manifest := fixture.Manifest
			nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
			testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination),
				"a='first-conflict'\nb='before'\nc='before'\nforeign='keep'\n")
			testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "a='after'\nb='after'\nc='after'\n")
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

			var stdout, stderr bytes.Buffer
			prompts := 0
			result := clipkg.RunWithOptions([]string{"apply", "--manifest", manifest}, clipkg.RunOptions{
				Context: t.Context(), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
				StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
				ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
					prompts++
					switch prompts {
					case 1:
						// A returns to its old baseline and could now be updated.
						// B changes before daem writes it. Neither is approved for a write.
						testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination),
							"a='before'\nb='later-conflict'\nc='before'\nforeign='keep'\n")
						return example.first, nil
					case 2:
						return example.next, nil
					default:
						t.Fatal("unexpected repeated apply confirmation")
						return "", nil
					}
				},
			})
			if result != example.wantExit || prompts != example.wantPrompts {
				t.Fatalf("exit=%d prompts=%d; stdout=%s stderr=%s", result, prompts, stdout.String(), stderr.String())
			}
			nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination),
				"a='before'\nb='later-conflict'\nc='"+example.wantC+"'\nforeign='keep'\n", true)
		})
	}
}

func TestApplyIgnoreKeepsAllConflictingKeysAndAppliesReadySibling(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\nb=1\nc=1\n", "")
	manifest := fixture.Manifest
	workspace := filepath.Dir(manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "b=2\nc=1\n")
	testkit.WriteFile(t, workspace, "preferences.toml", "a=1\nb=1\nc=3\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	preview := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--dry-run", "--json", "--manifest", manifest)
	plan := clijson.DecodePlan(t, []byte(preview))
	if plan.HasErrors || len(plan.DeferredOutputs) != 2 || len(plan.Actions) != 1 ||
		!slices.Equal(plan.Actions[0].KeyPath, []string{"c"}) {
		t.Fatalf("preview did not separate both conflicts from the ready sibling: %s", preview)
	}
	want := map[string]string{"a": "missing_output", "b": "drifted_output"}
	for _, row := range plan.DeferredOutputs {
		if len(row.KeyPath) != 1 || want[row.KeyPath[0]] != row.Reason {
			t.Fatalf("unexpected deferred key or reason: %s", preview)
		}
		delete(want, row.KeyPath[0])
	}

	out := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(out))
	if applied.HasErrors || len(applied.DeferredOutputs) != 2 || applied.ActionCount != 1 {
		t.Fatalf("apply did not settle just the ready sibling: %s", out)
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "b=2\nc=3\n", true)

	// Returning both values to their original baselines requires no repair or new adoption.
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=1\nb=1\nc=3\n")
	nativefixture.RunLifecycleCommand(t, "status", "--check", "--manifest", manifest)
}

func TestApplyIgnoreKeepsAbsentOldPlacementWhenNewTargetConflicts(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\n", "")
	manifest := fixture.Manifest
	workspace := filepath.Dir(manifest)
	body := strings.Replace(string(testkit.ReadFile(t, manifest)), "targets = [\"codex\"]", "targets = [\"codex\", \"pi\"]", 1)
	body = strings.Replace(body, "id = \"preferences\"", "id = \"preferences\"\ntargets = [\"codex\"]", 1)
	body = strings.Replace(body, "path = \"config.toml\"", "path = \"dedicated.toml\"", 1)
	body = strings.Replace(body, "ownership = \"keys\"", "ownership = \"document\"", 1)
	testkit.WriteFile(t, workspace, "daem.toml", body)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	initial := nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--json", "--manifest", manifest)
	statefile := clijson.DecodeApplyResult(t, []byte(initial)).StatefilePath
	before := testkit.ReadFile(t, statefile)

	old := filepath.Join(workspace, ".codex", "dedicated.toml")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(workspace, ".pi", "dedicated.toml")
	testkit.WriteFile(t, filepath.Dir(newPath), filepath.Base(newPath), "a=2\n")
	body = strings.Replace(body, "targets = [\"codex\"]", "targets = [\"pi\"]", 1)
	testkit.WriteFile(t, workspace, "daem.toml", body)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	out := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(out))
	if applied.ActionCount != 0 || len(applied.DeferredOutputs) != 2 || applied.HasErrors {
		t.Fatalf("the old placement was not deferred with the new one: %s", out)
	}
	previous := slices.IndexFunc(applied.DeferredOutputs, func(row clijson.DeferredOutput) bool {
		return row.Destination == ".codex/dedicated.toml"
	})
	if previous < 0 || !slices.Equal(applied.DeferredOutputs[previous].Targets, []string{"codex"}) {
		t.Fatalf("the deferral omits the previous placement or its target: %s", out)
	}
	testkit.AssertFileContent(t, newPath, "a=2\n")
	testkit.AssertPathMissing(t, old)
	if !bytes.Equal(before, testkit.ReadFile(t, statefile)) {
		t.Fatal("apply retired the old placement's management")
	}
}

func TestApplyReportsBlockedInstructionAlongsideNativeDrift(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\n", "")
	manifest := fixture.Manifest
	workspace := filepath.Dir(manifest)
	body := string(testkit.ReadFile(t, manifest)) + "\n[instructions.project]\nsource = \"guide.md\"\n"
	testkit.WriteFile(t, workspace, "daem.toml", body)
	testkit.WriteFile(t, workspace, "guide.md", "# Locked\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)

	testkit.WriteFile(t, workspace, "guide.md", "# Changes after lock\n")
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=2\n")
	for _, options := range [][]string{nil, {"--ignore"}} {
		args := append([]string{"apply", "--dry-run", "--json", "--manifest", manifest}, options...)
		code, stdout, stderr := testkit.RunCapturedCLI(args...)
		if code != 1 {
			t.Fatalf("%v: exit=%d %s %s", args, code, stdout, stderr)
		}
		plan := clijson.DecodePlan(t, []byte(stdout))
		if !plan.HasErrors || plan.Fingerprint != "" {
			t.Fatalf("blocked plan with approval: %s", stdout)
		}
		requirePlanReason(t, plan, "stale_lock")
		if len(options) == 0 {
			requirePlanReason(t, plan, "drifted_output")
		}
	}
	var errorOutput bytes.Buffer
	if code := clipkg.RunWithOptions([]string{"apply", "--manifest", manifest}, clipkg.RunOptions{
		Context: t.Context(), Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &errorOutput,
		StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
		ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
			t.Fatal("offered consent with a stale instruction")
			return "", nil
		},
	}); code != 1 {
		t.Fatalf("interactive apply exit=%d: %s", code, errorOutput.String())
	}
	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	if code != 1 {
		t.Fatalf("stale instruction did not refuse apply: %d %s %s", code, stdout, stderr)
	}
	result := clijson.DecodeApplyResult(t, []byte(stdout))
	if result.ActionCount != 0 || len(result.DeferredOutputs) != 1 || !slices.Equal(result.DeferredOutputs[0].KeyPath, []string{"a"}) {
		t.Fatalf("failure result did not separate refusal and deferral: %s", stdout)
	}
	code, stdout, stderr = testkit.RunCapturedCLI("apply", "--ignore", "--yes", "--manifest", manifest)
	if code != 1 || !strings.Contains(stderr, "Conflicts left unchanged: 1") ||
		!strings.Contains(stderr, "agent-config/preferences") {
		t.Fatalf("human failure omitted the deferred work: %d %s %s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, filepath.Join(workspace, "AGENTS.md"), "# Locked\n")
	testkit.AssertFileContent(t, fixture.Destination, "a=2\n")
}

func TestApplyIgnoreIsolatesObstructedNativeKey(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "b=1\n[a]\nx=1\n", "")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=9\nb=1\n")
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "b=2\n[a]\nx=1\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	out := nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	applied := clijson.DecodeApplyResult(t, []byte(out))
	if applied.ActionCount != 1 || len(applied.DeferredOutputs) != 1 ||
		!slices.Equal(applied.DeferredOutputs[0].KeyPath, []string{"a", "x"}) ||
		applied.DeferredOutputs[0].Reason != "drifted_output" {
		t.Fatalf("apply did not distinguish the obstructed key and its independent sibling: %s", out)
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "a=9\nb=2\n", true)
}

func TestApplyIgnoreRejectsExchangeBeforeSiblingEdit(t *testing.T) {
	fixture := nativefixture.NewPresentation(t, "a=1\nb=1\n", "")
	manifest := fixture.Manifest
	nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest)
	testkit.WriteFile(t, filepath.Dir(fixture.Destination), filepath.Base(fixture.Destination), "a=9\nb=1\n")
	testkit.WriteFile(t, filepath.Dir(manifest), "preferences.toml", "b=2\n[a]\nx=1\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)

	code, out, errOut := testkit.RunCapturedCLI("apply", "--ignore", "--yes", "--json", "--manifest", manifest)
	if code != 1 {
		t.Fatalf("exchange with sibling: %d %s%s", code, out, errOut)
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination), "a=9\nb=1\n", true)
}
