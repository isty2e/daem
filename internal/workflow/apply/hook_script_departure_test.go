package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

const releaseProjectHookA = "\n[[unmanaged]]\nscope='project'\ntargets=['codex']\nresources=['hook/a']\n"

func TestScriptExistingDuplicateHandlers(t *testing.T) {
	const request = `p={hook_file:guard}.bak; sh "${p%.bak}"`
	a := projectHook("a", "codex", request)
	paths, file := scriptProject(t, a)
	input := CommandInput{ManifestPath: paths.ManifestPath}
	literal := strings.Replace(request, "{hook_file:guard}", file, 1)
	b := projectHook("b", "codex", literal)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+"timeout=5\n")
	relockPaths(t, paths)
	applyPaths(t, input)

	// Older releases could install the same handler twice. Only hook a used a placeholder.
	image := readScriptState(t, paths.StatefilePath)
	state := image.Snapshot()
	rows := state.ManagedAggregates()
	duplicate, err := durable.NewManagedAggregateState(rows[1].Subject(), rows[0].Contribution())
	if err != nil {
		t.Fatal(err)
	}
	rows[1], err = duplicate.WithHookInputs(rows[1].HookInputs())
	if err != nil {
		t.Fatal(err)
	}
	state, err = state.WithManagedAggregates(rows)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, paths.StatefilePath, string(marshalScriptState(t, image, state)))

	host := filepath.Join(paths.ManifestRoot, ".codex", "hooks.json")
	command, err := json.Marshal(literal)
	if err != nil {
		t.Fatal(err)
	}
	group := `{"hooks":[{"type":"command","command":` + string(command) + `}]}`
	writeApplyFile(t, host, `{"hooks":{"Stop":[`+group+`,`+group+`]}}`)
	keepHost, keepScript := keepSettingFile(t, host), keepSettingFile(t, file)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b)
	relockPaths(t, paths)
	if got := applyPaths(t, input); got.ActionCount != 0 || len(got.ScriptChanges) != 0 || !state.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("unchanged duplicate handlers changed their history or script")
	}

	// Change only the recipes. The host cannot identify occurrence order,
	// but each unchanged subject keeps its own recorded inputs.
	a = projectHook("a", "codex", literal)
	b = projectHook("b", "codex", request)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b)
	relockPaths(t, paths)
	applyPaths(t, input)
	rows = loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()
	if len(rows) != 2 {
		t.Fatalf("managed handlers after changing requests: %d", len(rows))
	}
	for _, row := range rows {
		if len(row.HookInputs().Substitutions()) != 1 {
			t.Fatalf("missing input history for %s", row.Subject())
		}
	}

	alpha := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
	beta := excludedUnit(t, entity.KindHook, "b", target.TargetCodex, target.ScopeProject, "")
	applyPaths(t, releaseSettings(t, paths, alpha, beta))
	after := loadApplyStatefile(t, paths.StatefilePath)
	if len(after.ManagedAggregates()) != 0 || len(after.ManagedPaths()) != 0 {
		t.Fatal("joint handback left managed outputs")
	}
	keepHost()
	keepScript()
}

func TestScriptReleaseWithSurvivingUse(t *testing.T) {
	for _, tc := range []struct {
		name             string
		legacy, external bool
	}{
		{name: "remove survivor in the same apply"},
		{name: "possible reference", legacy: true},
		{name: "unknown input only", legacy: true, external: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := projectHook("b", "claude-code", "sh {hook_file:guard}")
			paths, file := scriptProject(t, b)
			word := "-xfile://" + file
			if tc.external {
				word = t.TempDir() + strings.TrimPrefix(file, paths.ManifestRoot)
			}
			a := projectHook("a", "codex", "run "+word)
			writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b)
			relockPaths(t, paths)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			if tc.legacy {
				writeLegacyScriptUsers(t, paths.StatefilePath)
			}
			keep := keepSettingFile(t, file)
			host := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"))
			before := loadApplyStatefile(t, paths.StatefilePath)
			unit := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
			if tc.legacy {
				writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+releaseProjectHookA)
			}
			if tc.external {
				refuseSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
				if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
					t.Fatal("unknown input changed deletion rights")
				}
				keep()
				host()
				return
			}

			var result CommandResult
			if tc.legacy {
				result = runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
				after := loadApplyStatefile(t, paths.StatefilePath)
				if len(after.ManagedPaths()) != 1 || !after.ManagedPaths()[0].RetainsInstallation() || len(after.ManagedAggregates()) != 1 {
					t.Fatal("the remaining handler must keep the script without deletion rights")
				}
				work, _ := after.ManagedPaths()[0].HookAssetWork()
				if !slices.Equal(work.Legacy(), before.ManagedPaths()[0].ConsumerTargets()) {
					t.Fatalf("release narrowed unattributed targets: %v", work.Legacy())
				}
			} else {
				writeApplyFile(t, paths.ManifestPath, scriptHeader+a+releaseProjectHookA)
				relockPaths(t, paths)
				result = applyPaths(t, input)
				after := loadApplyStatefile(t, paths.StatefilePath)
				if len(result.ScriptChanges) != 2 || result.ScriptChanges[1].After != nil || len(after.ManagedPaths()) != 0 || len(after.ManagedAggregates()) != 0 {
					t.Fatalf("removal after release: %+v", result.ScriptChanges)
				}
			}
			if len(result.ScriptChanges) == 0 {
				t.Fatal("missing script release")
			}
			release := result.ScriptChanges[0]
			if !release.Release || release.After == nil || !release.After.RetainInstallation || !slices.ContainsFunc(release.Hooks, func(h reconcile.HookChange) bool {
				return h.Target == target.TargetCodex && h.After == nil && h.Before != nil && h.Before.Reference == reconcile.HookUnknown
			}) {
				t.Fatalf("missing warning evidence for the possible reference: %+v", release)
			}
			keep()
			host()
		})
	}
}

func readScriptState(t *testing.T, file string) statefile.StateImage {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	image, err := statefile.UnmarshalImage(data)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func marshalScriptState(t *testing.T, image statefile.StateImage, state durable.Snapshot) []byte {
	t.Helper()
	next, err := statefile.NewStateImage(state, image.Reference())
	if err != nil {
		t.Fatal(err)
	}
	data, err := statefile.MarshalImage(next)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeLegacyScriptUsers(t *testing.T, file string) {
	t.Helper()
	image := readScriptState(t, file)
	state := image.Snapshot()
	row := state.ManagedPaths()[0]
	legacy, err := durable.NewManagedPathState(row.Subject(), []target.Target{target.TargetClaudeCode, target.TargetCodex}, row.Scope(), row.Destination(), row.ContentHash(), row.ContentKind(), row.PermissionPolicy(), row.FileMode())
	if err != nil {
		t.Fatal(err)
	}
	handlers := state.ManagedAggregates()
	for i, h := range handlers {
		handlers[i], err = durable.NewManagedAggregateState(h.Subject(), h.Contribution())
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err = state.WithManagedProjections([]durable.ManagedPathState{legacy}, handlers)
	if err != nil {
		t.Fatal(err)
	}

	data := marshalScriptState(t, image, state)
	var header struct{ Version int }
	if err := json.Unmarshal(data, &header); err != nil || header.Version != 15 {
		t.Fatalf("expected a v15 fixture, got %d: %v", header.Version, err)
	}
	writeApplyFile(t, file, string(data))
}

func TestScriptReleaseCannotReacquireTheSameInstallation(t *testing.T) {
	for _, kind := range []reconcile.ScriptWorkKind{reconcile.ScriptCreate, reconcile.ScriptAdopt} {
		t.Run(string(kind), func(t *testing.T) {
			a := projectHook("a", "codex", "sh {hook_file:guard}")
			paths, file := scriptProject(t, a)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			before := loadApplyStatefile(t, paths.StatefilePath)
			keep := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"))
			if kind == reconcile.ScriptCreate {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			} else {
				input.ManageUnmanagedMatches = true
			}
			b := projectHook("b", "claude-code", "sh {hook_file:guard}")
			writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+a+b+releaseProjectHookA)
			relockPaths(t, paths)
			if plan, err := PlanWrite(t.Context(), input); err == nil {
				plan.Close()
				t.Fatal("allowed reacquisition in the release invocation")
			}
			if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
				t.Fatal("rejected plan released the script")
			}
			keep()

			// The very same request can proceed in a later invocation.
			unit := excludedUnit(t, entity.KindHook, "a", target.TargetCodex, target.ScopeProject, "")
			runSetting(t, PlanSettingRelease, paths.ManifestPath, unit)
			result := applyPaths(t, input)
			if len(result.ScriptChanges) != 1 || result.ScriptChanges[0].FileWork == nil || result.ScriptChanges[0].FileWork.Kind != kind {
				t.Fatalf("separate invocation: %+v", result.ScriptChanges)
			}
			assertApplyFileContent(t, file, scriptText)
			keep()
		})
	}
}

func TestScriptRedirectedAliasStillInUse(t *testing.T) {
	paths, file := scriptProject(t, projectHook("a", "codex", "sh {hook_file:guard}"))
	input := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, input)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(paths.ManifestRoot, alias); err != nil {
		t.Fatal(err)
	}
	literal := "sh " + alias + strings.TrimPrefix(file, paths.ManifestRoot)
	change := func(name, cmd string) {
		t.Helper()
		writeApplyFile(t, paths.ManifestPath, scriptHeader+projectHook(name, "codex", cmd))
		relockPaths(t, paths)
	}
	change("a", literal)
	applyPaths(t, input)
	keep := keepSettingFile(t, file)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	blocked := func(input CommandInput) {
		t.Helper()
		plan, err := PlanWrite(t.Context(), input)
		if err == nil {
			plan.Close()
			t.Fatal("allowed retirement without a qualified departure")
		}
		if plan == nil || !slices.ContainsFunc(plan.Reconciliation.ManagedPaths(), func(p reconcile.ManagedPathDecision) bool {
			return p.IsBlocked() && p.Reason() == reconcile.ReasonHookAssetInUse
		}) {
			t.Fatalf("expected the managed path to block retirement, got %v", err)
		}
	}

	for _, edit := range []struct{ name, cmd string }{{"a", literal + " -v"}, {"renamed", literal}} {
		change(edit.name, edit.cmd)
		blocked(input)
		keep()
	}
	change("a", "echo done")
	narrow := input
	narrow.TargetValues = []string{"codex"}
	blocked(narrow)
	applyPaths(t, input)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("removing the path in the whole scope left the script: %v", err)
	}
}
