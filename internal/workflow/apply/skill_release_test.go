package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/skill"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
)

const (
	skillReleaseHeader = "version=1\ntargets=['codex','antigravity-cli','claude-code','opencode']\n"
	debugRecipe        = "[[skill]]\nname='debug'\ntargets=['codex']\nsource={path='skills/debug',mode='vendor'}\n"
	excludeDebug       = "[[unmanaged]]\nscope='project'\nresources=['skill/debug']\ntargets=['codex']\n"
	possibleDebug      = "[[skill_group]]\ntargets=['antigravity-cli']\ninclude=['glob:*']\nsource={path='team',mode='vendor'}\n"
)

func installReleaseSkill(t *testing.T, recipe, name string) daempaths.Paths {
	t.Helper()
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: useful test\n---\n")
	writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+recipe)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	return paths
}

func TestSkillReleaseSelectsOnlyProvenPlacements(t *testing.T) {
	paths := installReleaseSkill(t, strings.Replace(debugRecipe, "'codex'", "'opencode','claude-code'", 1), "debug")
	request := desired.ManagementRequest{Operands: []string{"skill", "debug"}}
	policy := skillReleaseHeader + strings.Replace(excludeDebug, "codex", "opencode", 1)
	other := strings.Replace(possibleDebug, "antigravity-cli", "opencode", 1) + "[skill_group.target.opencode]\ninstall_to='.claude/skills'\n"
	keep := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".opencode/skills/debug/SKILL.md"))

	for _, count := range []int{1, 0} {
		writeApplyFile(t, paths.ManifestPath, policy+other)
		if plan, err := PlanRelease(t.Context(), paths.ManifestPath, request); err == nil {
			plan.Close()
			t.Fatal("ignored a group that could select the Claude Code copy")
		} else if !strings.Contains(err.Error(), ".claude/skills/debug") {
			t.Fatal(err)
		}

		writeApplyFile(t, paths.ManifestPath, policy)
		plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
		if err != nil {
			t.Fatal(err)
		}
		result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
		if err != nil || result.ActionCount != count || len(result.Diagnostics) != 0 {
			t.Fatalf("expected %d releases: actions=%d diagnostics=%v err=%v", count, result.ActionCount, result.Diagnostics, err)
		}
		left := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()
		if len(left) != 1 || !slices.Equal(left[0].ConsumerTargets(), []target.Target{target.TargetClaudeCode}) {
			t.Fatalf("expected just the Claude Code installation, got %v", left)
		}
		keep()
	}
}

func TestSkillReleaseGroupEvidence(t *testing.T) {
	paths := installReleaseSkill(t, debugRecipe, "debug")
	const named = "[[skill_group]]\nnames=['debug']\ntargets=['codex']\nsource={path='skills',mode='vendor'}\n"
	cover := strings.Replace(excludeDebug, "codex", "antigravity-cli", 1)
	peer := strings.Replace(named, "codex", "antigravity-cli", 1)
	other := strings.Replace(possibleDebug, "team", "other", 1)
	filter := []target.Target{target.TargetCodex}
	for _, tc := range []struct {
		name, manifest string
		filter         []target.Target
		warnings       int
		refuse         bool
	}{
		{"fixed direct", debugRecipe + possibleDebug + excludeDebug, filter, 0, false},
		{"fixed names", possibleDebug + named + excludeDebug, filter, 0, false},
		{"visible duplicate", named + debugRecipe + excludeDebug, nil, 0, true},
		{"both possible", possibleDebug + other + excludeDebug, filter, 2, false},
		{"reordered", other + possibleDebug + excludeDebug, filter, 2, false},
		{"excluded candidate", possibleDebug + "exclude=['glob:debug']\n" + excludeDebug, nil, 0, false},
		{"other root", strings.Replace(possibleDebug, "antigravity-cli", "claude-code", 1) + excludeDebug, nil, 0, false},
		{"redundant", possibleDebug + excludeDebug + cover, nil, 0, false},
		{"exact coverage", peer + cover, nil, 0, false},
		{"unselected departure", peer + cover, []target.Target{target.TargetAntigravityCLI}, 0, true},
		{"active names outside filter", peer + excludeDebug, filter, 0, true},
		{"other ID outside filter", strings.Replace(debugRecipe, "codex", "antigravity-cli", 1) + "id='different'\n" + excludeDebug, filter, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+tc.manifest)
			plan, err := PlanRelease(t.Context(), paths.ManifestPath, desired.ManagementRequest{Operands: []string{"skill", "debug"}, Targets: tc.filter})
			if err != nil {
				if tc.refuse {
					return
				}
				t.Fatal(err)
			}
			defer plan.Close()
			if tc.refuse || len(plan.PathReleases) != 1 || len(plan.Diagnostics) != tc.warnings {
				t.Fatalf("releases=%d warnings=%v", len(plan.PathReleases), plan.Diagnostics)
			}
		})
	}
}

func TestSkillReleaseGroupSharedInstallation(t *testing.T) {
	recipe := strings.Replace(debugRecipe, "'codex'", "'codex','opencode'", 1) + "[skill.target.opencode]\ninstall_to='.agents/skills'\n"
	paths := installReleaseSkill(t, recipe, "debug")
	keepState := keepSettingFile(t, paths.StatefilePath)
	keepSkill := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".agents/skills/debug/SKILL.md"))
	request := desired.ManagementRequest{Operands: []string{"skill", "debug"}}

	// Only Codex is excluded. Its recipe must cover the shared installation
	// before daem can release both recorded uses.
	const group = skillReleaseHeader + excludeDebug + "[[skill_group]]\ntargets=['codex']\nsource={path='skills',mode='vendor'}\n"
	writeApplyFile(t, paths.ManifestPath, group+"include=['glob:*']\n")
	if plan, err := PlanRelease(t.Context(), paths.ManifestPath, request); err == nil {
		plan.Close()
		t.Fatal("accepted release of a shared installation on a pattern match alone")
	} else if !strings.Contains(err.Error(), "group") || !strings.Contains(err.Error(), ".agents/skills/debug") {
		t.Fatal(err)
	}
	keepState()
	keepSkill()

	writeApplyFile(t, paths.ManifestPath, group+"names=['debug']\n")
	plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
	if err != nil || result.ActionCount != 1 || len(result.Diagnostics) != 0 {
		t.Fatalf("expected one release: actions=%d diagnostics=%v err=%v", result.ActionCount, result.Diagnostics, err)
	}
	if left := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths(); len(left) != 0 {
		t.Fatalf("still managed after release: %v", left)
	}
	keepSkill()
}

func TestSkillReleaseGroupChecksTheChildsOwnExclusion(t *testing.T) {
	recipe := strings.ReplaceAll(debugRecipe, "debug", "pretty") + "id='debug'\n"
	paths := installReleaseSkill(t, recipe, "pretty")
	request := desired.ManagementRequest{Operands: []string{"skill", "debug"}}
	cover := strings.Replace(recipe, "codex", "antigravity-cli", 1) + strings.Replace(excludeDebug, "codex", "antigravity-cli", 1)
	group := strings.Replace(possibleDebug, "antigravity-cli", "opencode", 1) + "[skill_group.target.opencode]\ninstall_to='.agents/skills'\n"
	// Only the excluded Antigravity CLI recipe covers Codex's departure.
	// If OpenCode could request pretty, that coverage alone is insufficient.
	writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+cover+group)
	if plan, err := PlanRelease(t.Context(), paths.ManifestPath, request); err == nil {
		plan.Close()
		t.Fatal("warned instead of refusing a release based only on a covering recipe")
	} else if !strings.Contains(err.Error(), "skill/pretty") {
		t.Fatal(err)
	}

	peerExclusion := strings.NewReplacer("debug", "pretty", "codex", "opencode").Replace(excludeDebug)
	writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+cover+group+peerExclusion)
	plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if len(plan.PathReleases) != 1 || len(plan.Diagnostics) != 0 {
		t.Fatal("excluded peer still affected the release")
	}
}

func TestSkillReleaseGroupMoveAcrossScopes(t *testing.T) {
	paths := installReleaseSkill(t, debugRecipe, "debug")
	origin := filepath.Join(paths.ManifestRoot, "global")
	group := fmt.Sprintf("[[skill_group]]\ntargets=['codex']\nscope='global'\nportable=false\nsource={path=%q,mode='vendor'}\ninclude=['glob:*']\n", origin)
	manifest := skillReleaseHeader + excludeDebug + group
	request := desired.ManagementRequest{Operands: []string{"skill", "debug"}, Scope: target.ScopeProject}
	input := CommandInput{ManifestPath: paths.ManifestPath}
	writeApplyFile(t, paths.ManifestPath, manifest)
	for _, name := range []string{"lint", "debug"} {
		writeApplyFile(t, filepath.Join(origin, name, "SKILL.md"), fmt.Sprintf("---\nname: %s\ndescription: test\n---\n", name))
		relockPaths(t, paths)
		if plan, err := PlanRelease(t.Context(), paths.ManifestPath, request); err == nil {
			plan.Close()
			t.Fatal("scope filter detached a possible move")
		} else if !strings.Contains(err.Error(), "global") || !strings.Contains(err.Error(), "project") {
			t.Fatal(err)
		}

		preview, err := PlanDryRun(t.Context(), input)
		if err == nil {
			preview.Close()
		}
		if name == "lint" {
			if err != nil || len(preview.PathReleases) != 1 {
				t.Fatalf("absent successor should permit ordinary release: %v", err)
			}
		} else if err == nil {
			t.Fatal("ordinary apply detached a confirmed move")
		}
	}

	// A fixed ID cannot also move via an include group in another scope.
	writeApplyFile(t, paths.ManifestPath, manifest+debugRecipe)
	fixed, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	fixed.Close()
	if len(fixed.PathReleases) != 1 || len(fixed.Diagnostics) != 0 {
		t.Fatal("group reintroduced a fixed ID")
	}

	writeApplyFile(t, paths.ManifestPath, manifest+"exclude=['glob:debug']\n")
	plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if len(plan.PathReleases) != 1 || len(plan.Diagnostics) != 0 {
		t.Fatal("excluded successor still affects release")
	}
}

func TestSkillReleaseGroupMatchingBudget(t *testing.T) {
	// One 64 KiB pattern against a 128-byte name charges just over 8 Mi
	// work units. Fifteen fit in the shared 128 Mi budget, sixteen do not.
	name := strings.Repeat("a", 128)
	paths := installReleaseSkill(t, strings.ReplaceAll(debugRecipe, "debug", name), name)
	request := desired.ManagementRequest{Operands: []string{"skill", name}}
	group := strings.Replace(possibleDebug, "glob:*", "glob:"+strings.Repeat("x", 64<<10), 1)
	disjoint := strings.Replace(group, "antigravity-cli", "claude-code", 1)
	shared := strings.Replace(group, "'antigravity-cli'", "'antigravity-cli','opencode'", 1) + "[skill_group.target.opencode]\ninstall_to='.agents/skills'\n"
	manifest := skillReleaseHeader + strings.Replace(excludeDebug, "debug", name, 1) + disjoint + strings.Repeat(shared, 15)
	writeApplyFile(t, paths.ManifestPath, manifest)

	plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	plan.Close()
	if len(plan.PathReleases) != 1 || len(plan.Diagnostics) != 0 {
		t.Fatal("nonmatching groups changed the release")
	}

	writeApplyFile(t, paths.ManifestPath, manifest+shared)
	if plan, err := PlanRelease(t.Context(), paths.ManifestPath, request); err == nil {
		plan.Close()
		t.Fatal("reset the matching budget between groups")
	} else if !errors.Is(err, skill.ErrExpansionLimitExceeded) {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := PlanRelease(ctx, paths.ManifestPath, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled release: %v", err)
	}
}

func TestSkillReleaseGroupChangeDuringApproval(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	origin := filepath.Join(paths.ManifestRoot, "skills")
	var check []func()
	for _, name := range []string{"debug", "lint"} {
		writeApplyFile(t, filepath.Join(origin, name, "SKILL.md"), fmt.Sprintf("---\nname: %s\ndescription: test\n---\n", name))
	}
	group := fmt.Sprintf("[[skill_group]]\ntargets=['codex']\nscope='global'\nportable=false\nsource={path=%q,mode='vendor'}\ninclude=['glob:*']\n", origin)
	writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+group)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	for _, name := range []string{"debug", "lint"} {
		check = append(check, keepSettingFile(t, filepath.Join(os.Getenv("HOME"), ".agents/skills", name, "SKILL.md")))
	}
	check = append(check, keepSettingFile(t, paths.StatefilePath))
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(t.Context())
	if err != nil || len(before.Claims()) != 2 {
		t.Fatalf("expected two global claims: %v", err)
	}

	const policy = "[[unmanaged]]\nscope='global'\nresources=['skill/debug','skill/lint']\ntargets=['codex']\n"
	peer := strings.Replace(group, "codex", "opencode", 1) + "[skill_group.target.opencode]\ninstall_to='~/.agents/skills'\n"
	prepare := func(pattern string) *PreparedWrite {
		t.Helper()
		writeApplyFile(t, paths.ManifestPath, skillReleaseHeader+policy+strings.Replace(peer, "glob:*", pattern, 1))
		plan, err := PlanRelease(t.Context(), paths.ManifestPath, desired.ManagementRequest{Operands: []string{"skill", "debug", "lint"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { plan.Close() })
		if len(plan.PathReleases) != 2 || len(plan.Diagnostics) != 1 {
			t.Fatalf("unexpected release: %d, %v", len(plan.PathReleases), plan.Diagnostics)
		}
		return plan
	}
	first := prepare("glob:debug")
	second := prepare("glob:debu?")
	if first.lifecycle.planned.pathRelease.fingerprint() == second.lifecycle.planned.pathRelease.fingerprint() {
		t.Fatal("same warning hid a different group from release approval")
	}
	if _, err := ExecuteWithOptions(t.Context(), first, ExecuteOptions{PlanWasDisclosed: true}); err == nil {
		t.Fatal("executed an obsolete release")
	}
	for _, verify := range check {
		verify()
	}
	after, err := store.Load(t.Context())
	if err != nil || !before.Equal(after) {
		t.Fatalf("changed output claims: %v", err)
	}
}
