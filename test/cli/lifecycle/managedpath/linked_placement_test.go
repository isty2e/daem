package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

const (
	sharedGuide   = "'codex', 'antigravity-cli'"
	separateGuide = "[instructions.project.target.antigravity-cli]\nrender_to = 'GEMINI.md'\n"
)

func lockGuide(t *testing.T, root, targets, placement, content string) {
	t.Helper()
	testkit.WriteFile(t, root, "guide.md", content)
	testkit.WriteFile(t, root, "daem.toml", "version = 1\ntargets = ['codex', 'pi', 'antigravity-cli', 'claude-code']\n"+
		"[instructions.project]\nsource = 'guide.md'\ntargets = ["+targets+"]\n"+placement)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", filepath.Join(root, "daem.toml"))
}

func applyPlacements(t *testing.T, root string, args ...string) clijson.ApplyResult {
	t.Helper()
	cmd := []string{"apply", "--yes", "--json", "--manifest", filepath.Join(root, "daem.toml")}
	return clijson.DecodeApplyResult(t, []byte(nativefixture.RunLifecycleCommand(t, append(cmd, args...)...)))
}

func requirePlacementRefusal(t *testing.T, root string, args ...string) string {
	t.Helper()
	path := filepath.Join(root, ".daem", "state.json")
	before := testkit.ReadFile(t, path)
	cmd := []string{"apply", "--yes", "--manifest", filepath.Join(root, "daem.toml")}
	code, out, errOut := testkit.RunCapturedCLI(append(cmd, args...)...)
	if code == 0 || !bytes.Equal(before, testkit.ReadFile(t, path)) {
		t.Fatalf("apply %v: expected refusal with unchanged management, got %d: %s %s", args, code, out, errOut)
	}
	return out + errOut
}

func TestInstructionMoveDefersBothEndsButNotAnotherPlacement(t *testing.T) {
	for _, tc := range []struct {
		name, initial, next, drift string
	}{
		{"split", "", separateGuide, "AGENTS.md"},
		{"merge into drift", separateGuide, "", "AGENTS.md"},
		{"merge from drift", separateGuide, "", "GEMINI.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			lockGuide(t, root, sharedGuide, tc.initial, "old\n")
			applyPlacements(t, root)
			agents := filepath.Join(root, "AGENTS.md")
			gemini := filepath.Join(root, "GEMINI.md")
			oldHash := testkit.InstalledHash(t, agents)

			lockGuide(t, root, sharedGuide+", 'claude-code'", tc.next, "new\n")
			testkit.WriteFile(t, root, tc.drift, "local edit\n")
			result := applyPlacements(t, root, "--ignore", "--target", "antigravity-cli", "--target", "claude-code")
			if len(result.DeferredOutputs) != 2 || result.ActionCount != 1 {
				t.Fatalf("deferred = %+v, actions = %d", result.DeferredOutputs, result.ActionCount)
			}
			for _, row := range result.DeferredOutputs {
				want := "depends_on_conflict"
				if row.Destination == tc.drift {
					want = "drifted_output"
				}
				if row.Reason != want {
					t.Fatalf("deferral = %+v, want %s", row, want)
				}
			}
			testkit.AssertFileContent(t, filepath.Join(root, "CLAUDE.md"), "new\n")
			testkit.AssertFileContent(t, filepath.Join(root, tc.drift), "local edit\n")
			state, err := statefile.Load(t.Context(), filepath.Join(root, ".daem", "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			pair := []string{"antigravity-cli", "codex"}
			if tc.initial == "" {
				testkit.AssertPathMissing(t, gemini)
				testkit.AssertManagedPathStateMissing(t, state, entity.KindInstructions, "project", "project", "GEMINI.md")
				testkit.AssertManagedPathState(t, state, entity.KindInstructions, "project", pair, "project", "AGENTS.md", oldHash, "file")
			} else {
				testkit.AssertManagedPathState(t, state, entity.KindInstructions, "project", []string{"codex"}, "project", "AGENTS.md", oldHash, "file")
				testkit.AssertManagedPathState(t, state, entity.KindInstructions, "project", []string{"antigravity-cli"}, "project", "GEMINI.md", oldHash, "file")
			}

			testkit.WriteFile(t, root, tc.drift, "old\n")
			applyPlacements(t, root, "--target", "antigravity-cli")
			if tc.next == "" {
				testkit.AssertFileContent(t, agents, "new\n")
				testkit.AssertPathMissing(t, gemini)
			} else {
				testkit.AssertFileContent(t, agents, "old\n")
				testkit.AssertFileContent(t, gemini, "new\n")
			}
			if again := applyPlacements(t, root, "--target", "antigravity-cli"); again.ActionCount != 0 {
				t.Fatalf("retry = %+v", again.Actions)
			}
		})
	}
}

func TestDeferredInstructionRelocationKeepsThePreviousPlacement(t *testing.T) {
	root := t.TempDir()
	const agent = "'antigravity-cli'"
	lockGuide(t, root, agent, "", "guide\n")
	applyPlacements(t, root)
	state := filepath.Join(root, ".daem", "state.json")
	before := testkit.ReadFile(t, state)

	lockGuide(t, root, agent, separateGuide, "guide\n")
	testkit.WriteFile(t, root, "AGENTS.md", "local edit\n")
	left := nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", filepath.Join(root, "daem.toml"), "--ignore")
	if !strings.Contains(left, "AGENTS.md") || !strings.Contains(left, "GEMINI.md") || !bytes.Equal(before, testkit.ReadFile(t, state)) {
		t.Fatalf("expected both ends of the deferred relocation and unchanged management, got %s", left)
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "local edit\n")
	testkit.AssertPathMissing(t, filepath.Join(root, "GEMINI.md"))
}

func TestInstructionSplitRequiresBothPlacementsAndVacancy(t *testing.T) {
	root := t.TempDir()
	lockGuide(t, root, sharedGuide, "", "guide\n")
	applyPlacements(t, root)
	lockGuide(t, root, sharedGuide, separateGuide, "guide\n")

	refusal := requirePlacementRefusal(t, root, "--target", "antigravity-cli", "--only", "instruction/project")
	if !strings.Contains(refusal, "AGENTS.md") || !strings.Contains(refusal, "GEMINI.md") || !strings.Contains(refusal, "--dry-run") {
		t.Fatalf("missing placements or preview guidance: %s", refusal)
	}
	testkit.AssertPathMissing(t, filepath.Join(root, "GEMINI.md"))

	manifest := filepath.Join(root, "daem.toml")
	input := applyworkflow.CommandInput{
		ManifestPath: manifest, ConflictPolicy: applyworkflow.IgnoreConflicts,
		TargetValues: []string{"antigravity-cli"}, ManageUnmanagedMatches: true,
	}
	plan, err := applyworkflow.PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()

	testkit.WriteFile(t, root, "GEMINI.md", "guide\n")
	result, err := applyworkflow.ExecuteWithOptions(t.Context(), plan, applyworkflow.ExecuteOptions{})
	if err != nil || result.ActionCount != 0 || len(result.DeferredOutputs) != 2 || !result.DeferredOutputs[0].Late || !result.DeferredOutputs[1].Late {
		t.Fatalf("new occupancy after preview: %v, %d actions, %d deferrals", err, result.ActionCount, len(result.DeferredOutputs))
	}

	requirePlacementRefusal(t, root, "--target", "antigravity-cli", "--manage-existing")
	left := nativefixture.RunLifecycleCommand(t, "apply", "--yes", "--manifest", manifest, "--ignore", "--target", "antigravity-cli")
	if !strings.Contains(left, "AGENTS.md") || !strings.Contains(left, "GEMINI.md") {
		t.Fatalf("cannot identify deferred placements: %s", left)
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "guide\n")
	testkit.AssertFileContent(t, filepath.Join(root, "GEMINI.md"), "guide\n")
}

func TestInstructionLastRecordedUseWaitsForSuccessor(t *testing.T) {
	root := t.TempDir()
	lockGuide(t, root, "'codex', 'pi'", "", "guide\n")
	applyPlacements(t, root, "--target", "codex")
	path := filepath.Join(root, "AGENTS.md")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	lockGuide(t, root, "'pi'", "", "guide\n")
	if refusal := requirePlacementRefusal(t, root, "--target", "codex"); !strings.Contains(refusal, "pi") || !strings.Contains(refusal, "AGENTS.md") {
		t.Fatalf("missing successor: %s", refusal)
	}
	applyPlacements(t, root)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("expected membership change without file replacement: %v", err)
	}
	state, err := statefile.Load(t.Context(), filepath.Join(root, ".daem", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	testkit.AssertManagedPathState(t, state, entity.KindInstructions, "project", []string{"pi"}, "project", "AGENTS.md", testkit.InstalledHash(t, path), "file")
}

func TestSkillRenameRequiresRecordedUsersOnly(t *testing.T) {
	targets := []string{"antigravity-cli", "codex"}
	for _, tc := range []struct {
		name     string
		recorded []string
	}{
		{"shared", targets},
		{"declared peer only", targets[1:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, manifest, statePath, hash := prepareManagedSkillProject(t, tc.recorded)
			writeManagedSkillManifestWithInstallName(t, root, targets, "review")
			assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
			old := filepath.Join(root, ".agents/skills/oracle")
			next := filepath.Join(root, ".agents/skills/review")
			if len(tc.recorded) == 2 {
				if refusal := requirePlacementRefusal(t, root, "--target", "codex"); !strings.Contains(refusal, "antigravity-cli") {
					t.Fatalf("missing recorded peer: %s", refusal)
				}
				testkit.AssertPathMissing(t, next)
				if testkit.HashDirectory(t, old) != hash {
					t.Fatal("partial rename changed the shared skill")
				}
				applyPlacements(t, root)
			} else {
				applyPlacements(t, root, "--target", "codex")
			}
			testkit.AssertPathMissing(t, old)
			state, err := statefile.Load(t.Context(), statePath)
			if err != nil {
				t.Fatal(err)
			}
			testkit.AssertManagedPathState(t, state, entity.KindSkill, "oracle", tc.recorded, "project", ".agents/skills/review", testkit.InstalledHash(t, next), "directory")
		})
	}
}

func TestSkillMoveFollowsEveryRecordedOrigin(t *testing.T) {
	root := prepareOpenCodePlacementProject(t)
	manifest := filepath.Join(root, "daem.toml")
	state := filepath.Join(root, ".daem", "state.json")
	selectRoot := func(dir string) {
		t.Helper()
		writeManagedSkillManifestWithPlacement(t, root, dir, false)
		assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	}
	selectRoot(".agents/skills")
	applyPlacements(t, root)
	current, err := statefile.Load(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}

	// A previous partial move recorded the arrival without dropping the old use.
	const old, active, next = ".opencode/skills/oracle", ".agents/skills/oracle", ".claude/skills/oracle"
	content := testkit.ReadFile(t, filepath.Join(root, active, "SKILL.md"))
	prior := testkit.SkillPathState(t, "oracle", []string{"opencode"}, "project", old, testkit.InstalledHash(t, filepath.Join(root, active)))
	testkit.WriteStatefile(t, state, testkit.Snapshot(t, append(current.ManagedPaths(), prior)...))
	testkit.WriteFile(t, root, old+"/SKILL.md", "local edit\n")
	before := testkit.ReadFile(t, state)

	selectRoot(".claude/skills")
	result := applyPlacements(t, root, "--ignore")
	if len(result.DeferredOutputs) != 3 || result.ActionCount != 0 || !bytes.Equal(before, testkit.ReadFile(t, state)) {
		t.Fatalf("expected both origins and the destination to be deferred, got %+v", result)
	}
	testkit.AssertFileContent(t, filepath.Join(root, old, "SKILL.md"), "local edit\n")
	testkit.AssertFileContent(t, filepath.Join(root, active, "SKILL.md"), string(content))
	testkit.AssertPathMissing(t, filepath.Join(root, next))

	testkit.WriteFile(t, root, old+"/SKILL.md", string(content))
	applyPlacements(t, root)
	testkit.AssertPathMissing(t, filepath.Join(root, old))
	testkit.AssertPathMissing(t, filepath.Join(root, active))
	testkit.AssertFileContent(t, filepath.Join(root, next, "SKILL.md"), string(content))
}

func TestSkillMovesThroughSharedPlacementDeferTransitively(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "oracle/SKILL.md", "---\nname: oracle\ndescription: example\n---\n")
	share := func(agent string) {
		t.Helper()
		testkit.WriteFile(t, root, "daem.toml", "version = 1\ntargets = ['codex', 'pi', 'opencode']\n"+
			"[[skill]]\nname = 'oracle'\nsource = {path = './oracle', mode = 'vendor'}\n"+
			"[skill.target."+agent+"]\ninstall_to = '.agents/skills'\n")
		assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	}
	share("pi")
	applyPlacements(t, root)

	// OpenCode moves into the installation that Pi is leaving. Occupying
	// Pi's new directory must keep OpenCode's old installation, too.
	share("opencode")
	testkit.WriteFile(t, root, ".pi/skills/oracle/local", "keep\n")
	path := filepath.Join(root, ".daem", "state.json")
	before := testkit.ReadFile(t, path)
	result := applyPlacements(t, root, "--ignore", "--target", "pi", "--target", "opencode")
	if len(result.DeferredOutputs) != 3 || result.ActionCount != 0 || !bytes.Equal(before, testkit.ReadFile(t, path)) {
		t.Fatalf("expected all three placements to stay put, got %+v", result.DeferredOutputs)
	}
	testkit.AssertFileContent(t, filepath.Join(root, ".pi/skills/oracle/local"), "keep\n")
	testkit.AssertFileContent(t, filepath.Join(root, ".opencode/skills/oracle/SKILL.md"), string(testkit.ReadFile(t, filepath.Join(root, "oracle/SKILL.md"))))
}
