package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func TestLocalHandoffInstruction(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const manifest = "version=1\ntargets=['codex','pi']\n[instructions.project]\nsource='./instructions.md'\n"
	writeApplyFile(t, paths.ManifestPath, manifest)
	unit := excludedUnit(t, entity.KindInstructions, "project", target.TargetCodex, target.ScopeProject, "")
	peer := excludedUnit(t, entity.KindInstructions, "project", target.TargetPi, target.ScopeProject, "")
	policy, err := desired.NewUnmanagedSet([]desired.ManagementUnit{peer})
	if err != nil {
		t.Fatal(err)
	}
	contractPaths(t, paths, policy)
	writeApplyFile(t, paths.ManifestPath, manifest+`
[[unmanaged]]
resources=['instruction/project']
scope='project'
targets=['pi']
`)
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	live := filepath.Join(paths.ManifestRoot, "AGENTS.md")
	writeApplyFile(t, live, "ordinary instructions\n")
	approved := prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), approved, ExecuteOptions{}); err == nil {
		t.Fatal("created a missing output")
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatal("missing output was recreated")
	}
	writeApplyFile(t, live, "ordinary instructions\n")
	keep := keepSettingFile(t, live)
	unchangedLock := keepSettingFile(t, paths.LockfilePath)
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	before := loadApplyStatefile(t, paths.StatefilePath)
	if len(before.ManagedPaths()) != 1 || len(before.ManagedPaths()[0].ConsumerTargets()) != 1 || before.ManagedPaths()[0].ConsumerTargets()[0] != target.TargetCodex {
		t.Fatal("adopted an excluded peer")
	}
	if result := runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit); result.ActionCount != 0 {
		t.Fatal("repeated adoption changed the installation")
	}
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	unchangedLock()
	keep()

	writeApplyFile(t, paths.ManifestPath, manifest+`
[[unmanaged]]
resources=['instruction/project']
scope='project'
targets=['codex']
`)
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	writeApplyFile(t, paths.ManifestPath, manifest+`
[[unmanaged]]
resources=['instruction/project']
scope='project'
targets=['codex','pi']
`)
	for _, path := range []string{paths.LockfilePath, filepath.Join(paths.ManifestRoot, "instructions.md")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("path still managed")
	}
	if result := runSetting(t, PlanSettingRelease, paths.ManifestPath, unit); result.ActionCount != 0 {
		t.Fatal("repeated release changed the installation")
	}
	keep()
}

func TestLocalHandoffAbsentManifest(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	unit := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "")
	keep := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".codex", "config.toml"))
	writeApplyFile(t, paths.ManifestPath, "not valid")
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	if err := os.Remove(paths.ManifestPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", paths.ManifestPath); err != nil {
		t.Fatal(err)
	}
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	for _, path := range []string{paths.ManifestPath, paths.LockfilePath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/model"))
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, excludedUnit(t, entity.KindInstructions, "project", target.TargetCodex, target.ScopeProject, ""))
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	state := loadApplyStatefile(t, paths.StatefilePath)
	if len(state.ManagedAggregates()) != 0 || len(state.ManagedPaths()) != 1 {
		t.Fatal("did not release exactly the selected configuration")
	}
	for _, path := range []string{paths.ManifestPath, paths.LockfilePath} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("created missing declaration")
		}
	}
	keep()
}

func TestLocalHandoffCarrier(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			root, manifest, lockfile, missing, locked, subject := writeApplyClaudePluginCarrierCommandFixtureForScope(t, scope)
			const recipe = `version=1
targets=['claude-code']
[[extension]]
id='context7'
carrier='claude-code-plugin'
scope='%s'
source={marketplace='context7@market'}
`
			writeApplyFile(t, manifest, fmt.Sprintf(recipe, scope))
			keep := keepSettingFile(t, lockfile)
			present := exactClaudeCarrierObservations(t, locked, subject, scope)
			unit := excludedUnit(t, entity.KindExtension, "context7", target.TargetClaudeCode, scope, "")
			input, err := handoffInput(manifest, settingRequest(unit), false)
			if err != nil {
				t.Fatal(err)
			}
			input.RelationObservations = &present
			calls := 0
			executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				calls++
				return subprocess.CommandResult{}
			}})
			for _, step := range []string{"stale", "adopt", "retry"} {
				approved, err := PlanWrite(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				options := ExecuteOptions{HostRouteExecutor: executor, RelationObservations: &present}
				if step == "stale" {
					options.RelationObservations = &missing
				}
				result, err := ExecuteWithOptions(t.Context(), approved, options)
				if calls != 0 {
					t.Fatal("handoff invoked a host command")
				}
				if step == "stale" {
					if err == nil {
						t.Fatal("accepted missing relation")
					}
					assertNoAdoptedCarrierClaim(t, root, manifest, scope)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if (step == "retry") != (result.ActionCount == 0) {
					t.Fatalf("%s: %d actions", step, result.ActionCount)
				}
				assertAdoptedCarrierClaim(t, root, manifest, locked.Locked.Subjects()[0], scope)
			}
			writeApplyFile(t, manifest, fmt.Sprintf(recipe, scope)+fmt.Sprintf(`
[[unmanaged]]
scope='%s'
targets=['claude-code']
resources=['extension/context7']
`, scope))
			runSetting(t, PlanSettingRelease, manifest, unit)
			assertNoAdoptedCarrierClaim(t, root, manifest, scope)
			keep()
		})
	}
}

func TestLocalHandoffHook(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+hookB)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	stable := keepSettingFile(t, filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json"))
	unit := excludedUnit(t, entity.KindHook, "alpha", target.TargetCodex, target.ScopeGlobal, "")
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+hookB+`
[[unmanaged]]
scope='global'
targets=['codex']
resources=['hook/alpha']
`)
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 1 {
		t.Fatal("expected one remaining hook")
	}
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+hookB)
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 2 {
		t.Fatal("expected restored hook")
	}
	stable()
}

func TestLocalHandoffRequiredScript(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const manifest = `version=1
targets=['codex']
[hook_asset.guard]
kind='file'
source='guard.sh'
[[hook]]
name='check'
event='Stop'
command='sh {hook_file:guard}'
`
	writeApplyFile(t, paths.ManifestPath, manifest)
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, "guard.sh"), "echo guard\n")
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	before := loadApplyStatefile(t, paths.StatefilePath)
	script := filepath.Join(paths.ManifestRoot, before.ManagedPaths()[0].Destination().RelativePath())
	handler := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"))
	unit := excludedUnit(t, entity.KindHook, "check", target.TargetCodex, target.ScopeProject, "")
	writeApplyFile(t, paths.ManifestPath, manifest+`
[[unmanaged]]
scope='project'
targets=['codex']
resources=['hook/check']
`)
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	released := loadApplyStatefile(t, paths.StatefilePath)
	if len(released.ManagedPaths()) != 0 || len(released.ManagedAggregates()) != 0 {
		t.Fatal("script was not handed back with its handler")
	}
	writeApplyFile(t, paths.ManifestPath, manifest)
	if err := os.Rename(script, script+".off"); err != nil {
		t.Fatal(err)
	}
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if !released.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("adopted without script")
	}
	if err := os.Rename(script+".off", script); err != nil {
		t.Fatal(err)
	}
	keep := keepSettingFile(t, script)
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("script or handler authority not restored")
	}
	keep()
	handler()
}

func TestLocalHandoffSkillBatch(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	header := "version=1\ntargets=['codex','claude-code']\n"
	manifest := header
	for _, name := range []string{"hook", "lint", "unrelated"} {
		targets := "['codex']"
		if name == "lint" {
			targets = "['codex','claude-code']"
		}
		files := filepath.Join("skills", name)
		manifest += fmt.Sprintf("[[skill]]\nname=%q\ntargets=%s\nportable=false\nsource={path=%q,mode='vendor'}\n", name, targets, files)
		data := fmt.Sprintf("---\nname: %s\ndescription: useful test\n---\n", name)
		writeApplyFile(t, filepath.Join(paths.ManifestRoot, files, "SKILL.md"), data)
	}
	writeApplyFile(t, paths.ManifestPath, manifest)
	locked := relockPaths(t, paths)
	for _, c := range locked.Lockfile.Locked.Subjects() {
		spec, ok := c.Realization()
		if !ok {
			continue
		}
		path, ok := spec.ManagedPathProjection()
		if !ok {
			continue
		}
		name := c.EntityID().Name()
		writeApplyFile(t, filepath.Join(paths.ManifestRoot, path.Destination().RelativePath(), "SKILL.md"), fmt.Sprintf("---\nname: %s\ndescription: useful test\n---\n", name))
	}
	request := desired.ManagementRequest{Operands: []string{"skill", "hook", "lint"}}
	if plan, err := PlanAdoption(t.Context(), paths.ManifestPath, request); err == nil {
		plan.Close()
		t.Fatal("accepted ambiguous second placement")
	}
	if _, err := os.Stat(paths.StatefilePath); !os.IsNotExist(err) {
		t.Fatal("wrote partial State")
	}
	request.Targets = []target.Target{target.TargetCodex}
	plan, err := PlanAdoption(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	managed := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()
	if len(managed) != 2 {
		t.Fatal("wrong batch size")
	}
	for _, row := range managed {
		id, _ := topologyprojection.EntityID(row.Subject())
		if id.Name() == "unrelated" || len(row.ConsumerTargets()) != 1 || row.ConsumerTargets()[0] != target.TargetCodex {
			t.Fatal("adopted a sibling")
		}
	}
	writeApplyFile(t, paths.ManifestPath, header+`
[[unmanaged]]
scope='project'
targets=['codex']
resources=['skill/hook','skill/lint']
`)
	plan, err = PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("incomplete release")
	}
}

func TestLocalHandoffWholeConfig(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const recipe = `version=1
targets=['pi']
[[agent_config]]
id='review'
scope='project'
path='prompts/review.md'
ownership='document'
source='./review.md'
`
	writeApplyFile(t, paths.ManifestPath, recipe)
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, "review.md"), "same\n")
	relockPaths(t, paths)
	live := filepath.Join(paths.ManifestRoot, ".pi", "prompts", "review.md")
	writeApplyFile(t, live, "same\n")
	keep := keepSettingFile(t, live)
	unit := excludedUnit(t, entity.KindAgentConfig, "review", target.TargetPi, target.ScopeProject, "")
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	keep()
	writeApplyFile(t, paths.ManifestPath, recipe+`
[[unmanaged]]
scope='project'
targets=['pi']
resources=['agent-config/review']
`)
	key := excludedUnit(t, entity.KindAgentConfig, "review", target.TargetPi, target.ScopeProject, "/one")
	refuseSetting(t, PlanSettingRelease, paths.ManifestPath, key)
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	keep()
}

func TestLocalHandoffKeyDoesNotSettleOmittedSibling(t *testing.T) {
	paths := documentProtectionCommandFixture(t, true)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	writeApplyFile(t, source, "old=1\n")
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	writeApplyFile(t, source, "model='new'\n")
	relockPaths(t, paths)
	writeApplyFile(t, live, "model='new'\nold=1\n")
	keep := keepSettingFile(t, live)
	whole := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "")
	refuseSetting(t, PlanSettingAdoption, paths.ManifestPath, whole)
	key := excludedUnit(t, entity.KindAgentConfig, "preferences", target.TargetCodex, target.ScopeProject, "/model")
	runSetting(t, PlanSettingAdoption, paths.ManifestPath, key)
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 2 {
		t.Fatal("lost the unselected key")
	}
	keep()
}
