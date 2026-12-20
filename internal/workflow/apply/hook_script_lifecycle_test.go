package apply

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

const scriptHeader = `version=1
targets=['codex','claude-code']
`

const scriptRecipe = `
[hook_asset.guard]
kind='file'
source='guard.sh'
`
const scriptText = "echo guard\n"

func projectHook(name, tool, command string) string {
	return fmt.Sprintf("\n[[hook]]\nname=%q\ntargets=[%q]\nevent='Stop'\ncommand=%q\n", name, tool, command)
}

func scriptProject(t *testing.T, hooks string) (daempaths.Paths, string) {
	t.Helper()
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, "guard.sh"), scriptText)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+hooks)
	locked := relockPaths(t, paths)
	for _, c := range locked.Lockfile.Locked.Subjects() {
		if c.EntityID().Kind() != entity.KindHookAsset {
			continue
		}
		spec, _ := c.Realization()
		projection, ok := spec.ManagedPathProjection()
		if ok {
			return paths, filepath.Join(paths.ManifestRoot, projection.Destination().RelativePath())
		}
	}
	t.Fatal("expected a locked script")
	return paths, ""
}

func adoptGuard(t *testing.T, paths daempaths.Paths) CommandResult {
	t.Helper()
	plan, err := PlanAdoption(t.Context(), paths.ManifestPath, desired.ManagementRequest{Operands: []string{"hook_asset", "guard"}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestScriptPreparationAndLateAcceptance(t *testing.T) {
	const request = "sh {hook_file:guard}"
	a, b := projectHook("alpha", "codex", request), projectHook("beta", "claude-code", request)
	for _, narrow := range []bool{true, false} {
		t.Run(fmt.Sprintf("narrow=%t", narrow), func(t *testing.T) {
			paths, file := scriptProject(t, a+b)
			writeApplyFile(t, file, scriptText)
			initial := adoptGuard(t, paths)
			if len(initial.ScriptChanges) != 1 || initial.ScriptChanges[0].FileWork == nil || initial.ScriptChanges[0].FileWork.Kind != reconcile.ScriptAdopt || len(initial.ScriptChanges[0].After.PreparedTargets) != 2 || len(initial.ScriptChanges[0].Hooks) != 0 {
				t.Fatalf("initial preparation: %+v", initial.ScriptChanges)
			}
			unchanged := keepSettingFile(t, file)
			if retry := adoptGuard(t, paths); retry.ActionCount != 0 || len(retry.ScriptChanges) != 0 {
				t.Fatal("file-only retry consumed preparation")
			}
			writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a)
			relockPaths(t, paths)
			input := CommandInput{ManifestPath: paths.ManifestPath, ConflictPolicy: IgnoreConflicts}
			if narrow {
				input.TargetValues = []string{"codex"}
			}
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.ScriptChanges) != 1 || len(plan.ScriptChanges[0].Hooks) != 1 || !plan.ScriptChanges[0].Hooks[0].AcceptsRequest || len(plan.ScriptChanges[0].After.PreparedTargets) != 0 || (len(plan.ScriptChanges[0].WithdrawTargets) == 0) != narrow {
				t.Fatalf("acceptance plan: %+v", plan.ScriptChanges)
			}
			host := filepath.Join(paths.ManifestRoot, ".codex", "hooks.json")
			writeApplyFile(t, host, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo local"}]}]}}`)
			result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rows := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()
			work, _ := rows[0].HookAssetWork()
			want := []target.Target{target.TargetCodex}
			if narrow {
				want = []target.Target{target.TargetClaudeCode, target.TargetCodex}
			}
			if !slices.Equal(work.Prepared(), want) || len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late {
				t.Fatalf("prepared %v; deferrals: %v", work.Prepared(), result.DeferredOutputs)
			}
			if narrow && len(result.ScriptChanges) != 0 || !narrow && (len(result.ScriptChanges) != 1 || len(result.ScriptChanges[0].Hooks) != 0 || !slices.Equal(result.ScriptChanges[0].After.PreparedTargets, want)) {
				t.Fatalf("wrong narrowed disclosure: %+v", result.ScriptChanges)
			}
			if err := os.Remove(host); err != nil {
				t.Fatal(err)
			}
			applied := applyPaths(t, input)
			if len(applied.ScriptChanges) != 1 || len(applied.ScriptChanges[0].After.PreparedTargets) != 0 {
				t.Fatal("first acceptance did not fulfill all preparation")
			}
			if retry := applyPaths(t, input); len(retry.ScriptChanges) != 0 || retry.ActionCount != 0 {
				t.Fatal("acceptance replayed")
			}
			unchanged()
		})
	}
}

func TestScriptPartialWithdrawal(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing=%t", missing), func(t *testing.T) {
			paths, file := scriptProject(t, projectHook("a", "codex", "sh {hook_file:guard}")+projectHook("b", "claude-code", "sh {hook_file:guard}"))
			writeApplyFile(t, file, scriptText)
			adoptGuard(t, paths)
			original := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()[0]
			writeApplyFile(t, paths.ManifestPath, scriptHeader)
			relockPaths(t, paths)
			if missing {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			} else {
				writeApplyFile(t, file, "locally edited")
			}
			input := CommandInput{ManifestPath: paths.ManifestPath, TargetValues: []string{"codex"}}
			result := applyPaths(t, input)
			next := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()[0]
			work, _ := next.HookAssetWork()
			if !next.WithdrawsScriptWorkFrom(original) || !slices.Equal(work.Prepared(), []target.Target{target.TargetClaudeCode}) || len(result.ScriptChanges) != 1 || result.ScriptChanges[0].FileWork != nil {
				t.Fatal("partial withdrawal changed the installed baseline")
			}
			input.TargetValues = []string{"claude-code"}
			if !missing {
				requirePathLockRefusal(t, input)
				assertApplyFileContent(t, file, "locally edited")
				writeApplyFile(t, file, scriptText)
			}
			applyPaths(t, input)
			if _, err := os.Stat(file); !os.IsNotExist(err) || len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
				t.Fatal("final withdrawal left a file or management behind")
			}
		})
	}
}

func TestScriptLiteralAndVerifiedInput(t *testing.T) {
	const request = "sh {hook_file:guard}"
	a := projectHook("a", "codex", request)
	paths, file := scriptProject(t, a)
	ordinary := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, ordinary)
	stable := keepSettingFile(t, file)
	literal := strings.Replace(a, "{hook_file:guard}", file, 1)
	for _, step := range []struct {
		manifest string
		verified bool
	}{
		{literal, true},
		{strings.Replace(literal, `name="a"`, `name="renamed"`, 1), true},
		{projectHook("renamed", "codex", "sh "+file+" -v"), false},
		{projectHook("renamed", "codex", "sh {hook_file:guard} -v"), true},
	} {
		writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+step.manifest)
		relockPaths(t, paths)
		applyPaths(t, ordinary)
		after := loadApplyStatefile(t, paths.StatefilePath)
		if len(after.ManagedPaths()) != 1 || len(after.ManagedAggregates()) != 1 {
			t.Fatal("lost the installed script or managed handler")
		}
		inputs := after.ManagedAggregates()[0].HookInputs()
		if !inputs.Complete() || (len(inputs.Substitutions()) != 0) != step.verified {
			t.Fatalf("%s: wrong input history: %+v", step.manifest, inputs)
		}
		stable()
	}
}

func TestScriptRenameReservesEveryUnchangedHandler(t *testing.T) {
	// The installed path is not a static operand. Only the input history protects it.
	const request = `p={hook_file:guard}.bak; sh "${p%.bak}"`
	for _, step := range []struct {
		name       string
		newOptions bool
	}{
		{name: "chain"},
		{name: "reuse-with-new-options", newOptions: true},
	} {
		t.Run(step.name, func(t *testing.T) {
			other := projectHook("charlie", "codex", "echo unrelated")
			paths, file := scriptProject(t, projectHook("beta", "codex", request)+other)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			keep := keepSettingFile(t, file)
			literal := strings.Replace(request, "{hook_file:guard}", file, 1)
			settle := func(hooks string) {
				t.Helper()
				writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+hooks)
				relockPaths(t, paths)
				applyPaths(t, input)
			}
			settle(projectHook("beta", "codex", literal) + other)

			reused := projectHook("beta", "codex", "echo unrelated")
			if step.newOptions {
				reused = projectHook("beta", "codex", literal) + "timeout=5\n"
			}
			settle(projectHook("alpha", "codex", literal) + reused)
			after := loadApplyStatefile(t, paths.StatefilePath)
			if len(after.ManagedPaths()) != 1 || len(after.ManagedAggregates()) != 2 {
				t.Fatal("lost a handler or its script when reusing a name")
			}
			for _, row := range after.ManagedAggregates() {
				id, ok := topologyprojection.EntityID(row.Subject())
				inputs := row.HookInputs()
				want := 0
				if id.Name() == "alpha" {
					want = 1
				}
				if !ok || len(inputs.Substitutions()) != want || (step.newOptions && !inputs.Complete()) {
					t.Fatalf("%s: wrong input history: %+v", row.Subject(), inputs)
				}
			}
			if retry := applyPaths(t, input); retry.ActionCount != 0 || len(retry.ScriptChanges) != 0 {
				t.Fatal("rename did not settle")
			}
			keep()
		})
	}
}

func TestScriptIndistinguishableHandlers(t *testing.T) {
	const request = `p={hook_file:guard}.bak; sh "${p%.bak}"`
	for _, tc := range []struct {
		name, second, options                    string
		installed, occupiedScript, malformedHost bool
	}{
		{name: "initial expansion and literal", second: "beta"},
		{name: "occupied script", second: "beta", occupiedScript: true},
		{name: "malformed hooks file", second: "beta", malformedHost: true},
		{name: "rename and duplicate", second: "gamma", installed: true},
		{name: "edit options and duplicate", second: "beta", options: "timeout=5\n", installed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, file := scriptProject(t, projectHook("beta", "codex", request))
			input := CommandInput{ManifestPath: paths.ManifestPath}
			literal := strings.Replace(request, "{hook_file:guard}", file, 1)
			first := request
			if tc.installed {
				applyPaths(t, input)
				first = literal
			}
			a := projectHook("alpha", "codex", first) + tc.options
			b := projectHook(tc.second, "codex", literal) + tc.options
			writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b)
			relockPaths(t, paths)
			if tc.occupiedScript {
				writeApplyFile(t, file, "user file")
			}
			if tc.malformedHost {
				writeApplyFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"), "{")
			}

			for _, policy := range []ConflictPolicy{StrictConflicts, IgnoreConflicts} {
				input.ConflictPolicy = policy
				plan, err := PlanWrite(t.Context(), input)
				if err == nil {
					plan.Close()
					t.Fatalf("accepted indistinguishable handlers with policy %v", policy)
				}
				if plan == nil || len(plan.DeferredOutputs) != 0 || !slices.ContainsFunc(plan.Reconciliation.Aggregates(), func(d reconcile.AggregateDecision) bool {
					return d.IsBlocked() && d.Reason() == reconcile.ReasonInvalidDesiredState
				}) {
					t.Fatalf("expected invalid desired output with policy %v, got %v", policy, err)
				}
			}
			if tc.installed {
				assertApplyFileContent(t, file, scriptText)
			}
		})
	}
}

func TestScriptAdoptAfterFileHandback(t *testing.T) {
	a := projectHook("a", "codex", "sh {hook_file:guard}")
	b := projectHook("b", "claude-code", "sh {hook_file:guard}")
	paths, file := scriptProject(t, a+b)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	stable := keepSettingFile(t, file)
	unitA := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
	unitB := excludedUnit(t, entity.KindHook, "b", target.TargetClaudeCode, target.ScopeProject, "")
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+"\n[[unmanaged]]\nscope='project'\ntargets=['codex']\nresources=['hook/a']\n[[unmanaged]]\nscope='project'\ntargets=['claude-code']\nresources=['hook/b']\n")
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unitA)
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unitB)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b)
	adoptGuard(t, paths)
	accepted := runSetting(t, PlanSettingAdoption, paths.ManifestPath, unitA)
	if len(accepted.ScriptChanges) != 1 || len(accepted.ScriptChanges[0].After.PreparedTargets) != 0 || len(accepted.ScriptChanges[0].Hooks) != 1 || !accepted.ScriptChanges[0].Hooks[0].AcceptsRequest {
		t.Fatalf("file-first adoption: %+v", accepted.ScriptChanges)
	}
	if retry := runSetting(t, PlanSettingAdoption, paths.ManifestPath, unitA); retry.ActionCount != 0 || len(retry.ScriptChanges) != 0 {
		t.Fatal("satisfied adoption changed state")
	}
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+"\n[[unmanaged]]\nscope='project'\ntargets=['codex']\nresources=['hook/a']\n")
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unitA)
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("a recipe without an installed user kept management")
	}
	stable()
}

func TestScriptUnassignedInstallation(t *testing.T) {
	const request = "sh {hook_file:guard}"
	for _, arrive := range []bool{false, true} {
		t.Run(fmt.Sprintf("literal=%t", arrive), func(t *testing.T) {
			a, b := projectHook("a", "codex", request), projectHook("b", "claude-code", request)
			paths, file := scriptProject(t, a+b)
			input := CommandInput{ManifestPath: paths.ManifestPath, TargetValues: []string{"codex"}}
			applyPaths(t, input)
			writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+b)
			relockPaths(t, paths)
			applyPaths(t, input)
			after := loadApplyStatefile(t, paths.StatefilePath)
			if len(after.ManagedAggregates()) != 0 || len(after.ManagedPaths()) != 1 || len(after.PathIdentityTargets(after.ManagedPaths()[0])) != 0 {
				t.Fatal("uninstalled request must keep management without inventing a user")
			}
			assertApplyFileContent(t, file, scriptText)
			var literal string
			if arrive {
				literal = projectHook("literal", "codex", "sh "+file)
			}
			writeApplyFile(t, paths.ManifestPath, scriptHeader+literal)
			relockPaths(t, paths)
			input.TargetValues = nil
			if arrive {
				input.ConflictPolicy = IgnoreConflicts
				plan, err := PlanWrite(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				host := filepath.Join(paths.ManifestRoot, ".codex", "hooks.json")
				writeApplyFile(t, host, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo local"}]}]}}`)
				result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.DeferredOutputs) == 0 || len(result.ScriptChanges) != 0 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 1 {
					t.Fatalf("lost file after deferred arrival: changes=%+v deferrals=%+v", result.ScriptChanges, result.DeferredOutputs)
				}
				assertApplyFileContent(t, file, scriptText)
				if err := os.Remove(host); err != nil {
					t.Fatal(err)
				}
				applyPaths(t, input)
				writeApplyFile(t, paths.ManifestPath, scriptHeader)
				relockPaths(t, paths)
				input.TargetValues = []string{"codex"}
			}
			result := applyPaths(t, input)
			if len(result.ScriptChanges) != 1 || result.ScriptChanges[0].After != nil || len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
				t.Fatalf("unassigned installation left behind: %+v", result.ScriptChanges)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("file did not retire: %v", err)
			}
		})
	}
}

func TestScriptHandBackFileNotHandler(t *testing.T) {
	a := projectHook("a", "codex", "sh {hook_file:guard}")
	paths, file := scriptProject(t, a)
	input := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, input)
	literal := projectHook("a", "codex", "sh "+file)
	const exclusion = "\n[[unmanaged]]\nscope='project'\nresources=['hook_asset/guard']\n"
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+literal+exclusion)
	relockPaths(t, paths)
	unchanged := keepSettingFile(t, file)
	input.TargetValues = []string{"codex"}
	if got := applyPaths(t, input); len(got.ScriptChanges) != 0 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 1 {
		t.Fatal("target filter selected the file exclusion")
	}
	request := desired.ManagementRequest{Operands: []string{"hook_asset", "guard"}}
	plan, err := PlanRelease(t.Context(), paths.ManifestPath, request)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
	if err != nil {
		t.Fatal(err)
	}
	rows := result.ScriptChanges
	after := loadApplyStatefile(t, paths.StatefilePath)
	if len(rows) != 1 || !rows[0].Release || rows[0].After != nil || len(rows[0].Hooks) != 1 || rows[0].Hooks[0].After == nil || rows[0].Hooks[0].After.Substitution != reconcile.HookYes || len(after.ManagedPaths()) != 0 || len(after.ManagedAggregates()) != 1 {
		t.Fatalf("file handback changed a handler: %+v", rows)
	}
	unchanged()
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a)
	relockPaths(t, paths)
	got := adoptGuard(t, paths)
	if len(got.ScriptChanges) != 1 || len(got.ScriptChanges[0].After.PreparedTargets) != 1 || len(got.ScriptChanges[0].After.SubstitutionTargets) != 1 {
		t.Fatalf("lost prior handler or preparation: %+v", got.ScriptChanges)
	}
	got = applyPaths(t, input)
	if len(got.ScriptChanges) != 1 || len(got.ScriptChanges[0].After.PreparedTargets) != 0 || !got.ScriptChanges[0].Hooks[0].AcceptsRequest {
		t.Fatalf("unchanged handler did not fulfill preparation: %+v", got.ScriptChanges)
	}
	unchanged()
}

func TestScriptSupplyWithUnreadableHooks(t *testing.T) {
	a := projectHook("alpha", "codex", "sh {hook_file:guard}")
	b := projectHook("beta", "codex", "sh {hook_file:guard} beta")
	paths, file := scriptProject(t, a+b)
	host := filepath.Join(paths.ManifestRoot, ".codex", "hooks.json")
	writeApplyFile(t, host, "{")

	result := applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath, ConflictPolicy: IgnoreConflicts})
	state := loadApplyStatefile(t, paths.StatefilePath)
	if len(result.DeferredOutputs) != 2 || len(state.ManagedAggregates()) != 0 || len(state.ManagedPaths()) != 1 {
		t.Fatalf("expected two deferred hooks and just the script, got %+v", result.DeferredOutputs)
	}
	work, _ := state.ManagedPaths()[0].HookAssetWork()
	if !slices.Equal(work.Prepared(), []target.Target{target.TargetCodex}) {
		t.Fatalf("prepared for %v", work.Prepared())
	}
	assertApplyFileContent(t, file, scriptText)
	assertApplyFileContent(t, host, "{")
}

func TestScriptIndependentSupplyWhenAllWait(t *testing.T) {
	for _, repair := range []bool{false, true} {
		t.Run(fmt.Sprintf("repair=%t", repair), func(t *testing.T) {
			a := projectHook("a", "codex", "sh {hook_file:guard}")
			paths, file := scriptProject(t, a)
			input := CommandInput{ManifestPath: paths.ManifestPath, ConflictPolicy: IgnoreConflicts}
			if repair {
				writeApplyFile(t, file, scriptText)
				adoptGuard(t, paths)
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.ScriptChanges) != 1 || plan.ScriptChanges[0].FileWork == nil || !plan.ScriptChanges[0].FileWork.KeepIfDeferred {
				t.Fatalf("missing independent work: %+v", plan.ScriptChanges)
			}
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo local"}]}]}}`)
			got, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rows := got.ScriptChanges
			state := loadApplyStatefile(t, paths.StatefilePath)
			if len(rows) != 1 || len(rows[0].After.PreparedTargets) != 1 || len(rows[0].Hooks) != 0 || rows[0].FileWork == nil || (rows[0].FileWork.Kind == reconcile.ScriptRepair) != repair || len(state.ManagedAggregates()) != 0 {
				t.Fatalf("wrong independent result: %+v", rows)
			}
			assertApplyFileContent(t, file, scriptText)
		})
	}
}

func TestScriptNarrowDepartureWaitsForRetirement(t *testing.T) {
	for _, ambiguous := range []bool{false, true} {
		t.Run(fmt.Sprintf("ambiguous=%t", ambiguous), func(t *testing.T) {
			a := projectHook("a", "codex", "sh {hook_file:guard}")
			paths, file := scriptProject(t, a)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			if ambiguous {
				writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+projectHook("a", "codex", "check --scripts="+file+",other")+projectHook("b", "claude-code", "sh {hook_file:guard}"))
				relockPaths(t, paths)
				applyPaths(t, input)
				writeApplyFile(t, paths.ManifestPath, scriptHeader+projectHook("a", "codex", "check --scripts="+file+",other"))
				relockPaths(t, paths)
				input.TargetValues = []string{"claude-code"}
				// The unresolved survivor could still require the file.
				requirePathLockRefusal(t, input)
				return
			}
			writeApplyFile(t, paths.ManifestPath, scriptHeader)
			relockPaths(t, paths)
			writeApplyFile(t, file, "local edit")
			input.ConflictPolicy = IgnoreConflicts
			input.TargetValues = []string{"codex"}
			result := applyPaths(t, input)
			after := loadApplyStatefile(t, paths.StatefilePath)
			if len(result.DeferredOutputs) == 0 || len(after.ManagedAggregates()) != 1 || len(after.ManagedPaths()) != 1 {
				t.Fatal("lost the only departure that can select retirement on retry")
			}
			writeApplyFile(t, file, scriptText)
			applyPaths(t, input)
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("narrow retry left script behind: %v", err)
			}
		})
	}
}

func TestScriptNonDeletingDeparture(t *testing.T) {
	for _, mode := range []string{"retained", "retained with settings", "retained move", "absent move"} {
		t.Run(mode, func(t *testing.T) {
			a, b := projectHook("a", "codex", "sh {hook_file:guard}"), projectHook("b", "claude-code", "sh {hook_file:guard}")
			paths, file := scriptProject(t, a+b)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			var manifest string
			if mode == "absent move" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				manifest = scriptHeader + scriptRecipe + a + b
			} else {
				unit := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
				const exclusion = "\n[[unmanaged]]\nscope='project'\ntargets=['codex']\nresources=['hook/a']\n"
				writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+exclusion)
				runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
				writeApplyFile(t, file, "local edit")
				manifest = scriptHeader + scriptRecipe + a + exclusion
				if mode == "retained move" {
					manifest += b
				} else if mode == "retained with settings" {
					manifest += "\n[[agent_config]]\nid='prefs'\ntargets=['codex']\npath='settings.toml'\nsource='preferences.toml'\nownership='keys'\n"
				}
			}
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, "guard.sh"), "echo new\n")
			writeApplyFile(t, paths.ManifestPath, manifest)
			relockPaths(t, paths)
			got := applyPaths(t, input)
			state := loadApplyStatefile(t, paths.StatefilePath)
			if mode != "absent move" {
				assertApplyFileContent(t, file, "local edit")
			} else if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("recreated old file")
			}
			if mode == "retained with settings" {
				rows := state.ManagedAggregates()
				if len(rows) != 1 || rows[0].Contribution().AggregateRoot().RelativePath() != ".codex/settings.toml" {
					t.Fatal("new settings were not managed")
				}
			}
			if mode == "retained" || mode == "retained with settings" {
				if len(state.ManagedPaths()) != 0 {
					t.Fatal("left script managed")
				}
			} else {
				if len(state.ManagedPaths()) != 1 || len(got.ScriptChanges) != 2 || state.ManagedPaths()[0].RetainsInstallation() {
					t.Fatal("move did not end one installation and enter another")
				}
				assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, state.ManagedPaths()[0].Destination().RelativePath()), "echo new\n")
			}
		})
	}
}

func TestScriptManageExistingApprovesObservedMode(t *testing.T) {
	paths, file := scriptProject(t, projectHook("a", "codex", "sh {hook_file:guard}"))
	writeApplyFile(t, file, scriptText)
	if err := os.Chmod(file, 0o700); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanWrite(t.Context(), CommandInput{ManifestPath: paths.ManifestPath, ManageUnmanagedMatches: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.ScriptChanges) != 1 || plan.ScriptChanges[0].FileWork == nil || plan.ScriptChanges[0].FileWork.Kind != reconcile.ScriptAdopt {
		t.Fatalf("expected a script takeover: %+v", plan.ScriptChanges)
	}

	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
	if !errors.Is(err, mutation.StalePlanError{}) {
		t.Fatalf("expected a stale takeover after chmod, got %v", err)
	}
	for _, path := range []string{paths.StatefilePath, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected result checking for writes to %s: %v", path, err)
		}
	}
}

func TestScriptApprovalSeparatesTakeoverFromReuse(t *testing.T) {
	a := projectHook("a", "codex", "sh {hook_file:guard}")
	paths, file := scriptProject(t, a)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	unit := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+"\n[[unmanaged]]\nscope='project'\ntargets=['codex']\nresources=['hook/a']\n")
	runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a)
	handback := loadApplyStatefile(t, paths.StatefilePath)
	plan := prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if err := os.Chmod(file, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true}); err == nil || !handback.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("accepted a different mode at takeover")
	}
	adoptGuard(t, paths)
	plan = prepareSetting(t, PlanSettingAdoption, paths.ManifestPath, unit)
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	keep := keepSettingFile(t, file)
	if _, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true}); err != nil {
		t.Fatalf("creation-only mode invalidated reuse: %v", err)
	}
	keep()
}

func TestScriptAmbiguousLastPath(t *testing.T) {
	a := projectHook("a", "codex", "sh {hook_file:guard}")
	paths, file := scriptProject(t, a)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	opaque := projectHook("a", "codex", "check --scripts={hook_file:guard},other")
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+opaque)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	// End the verified input with a new command, while a separate active
	// request keeps the file managed.
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+projectHook("a", "codex", "check --scripts="+file+",other -v")+projectHook("b", "claude-code", "sh {hook_file:guard}"))
	relockPaths(t, paths)
	input := CommandInput{ManifestPath: paths.ManifestPath, TargetValues: []string{"codex"}}
	applyPaths(t, input)
	writeApplyFile(t, paths.ManifestPath, scriptHeader)
	relockPaths(t, paths)
	input.ConflictPolicy = IgnoreConflicts
	got := applyPaths(t, input)
	if len(got.DeferredOutputs) == 0 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 1 {
		t.Fatal("narrow retirement lost the last possible path")
	}
	got = applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	if len(got.ScriptChanges) != 1 || got.ScriptChanges[0].Before == nil || len(got.ScriptChanges[0].Before.CandidateTargets) != 1 || got.ScriptChanges[0].After != nil {
		t.Fatalf("whole-scope retirement: %+v", got.ScriptChanges)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("old script: %v", err)
	}
}
