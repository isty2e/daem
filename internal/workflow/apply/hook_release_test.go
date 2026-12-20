package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	workflowrecover "github.com/isty2e/daem/internal/workflow/recover"
)

const hookHeader = `version=1
targets=['codex']
`

const hookA = `
[[hook]]
name='alpha'
event='Stop'
scope='global'
command='echo A'
`

const hookB = `
[[hook]]
name='beta'
event='Stop'
scope='global'
command='echo B'
`

func requireHookClaims(t *testing.T, paths daempaths.Paths, count int) {
	t.Helper()
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.Claims()) != count {
		t.Fatalf("claims=%d want %d, err=%v", len(registry.Claims()), count, err)
	}
}

func TestHookAdoptionBesideManagedHandler(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA)
	relockPaths(t, paths)
	ordinary := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, ordinary)
	before := loadApplyStatefile(t, paths.StatefilePath)
	path := filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json")
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+hookB)
	relockPaths(t, paths)

	const exact = `{ "hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo A"}]},{"hooks":[{"type":"command","command":"echo B"}]}]} }`
	for _, tc := range []struct {
		description, content string
		consent              bool
	}{
		{"no consent", exact, false},
		{"ambiguous old occurrence", strings.Replace(exact, "echo B", "echo A", 1), true},
		{"other unowned handler", strings.Replace(exact, `"echo B"}`, `"echo B"},{"type":"command","command":"extra"}`, 1), true},
	} {
		t.Run(tc.description, func(t *testing.T) {
			writeApplyFile(t, path, tc.content)
			input := ordinary
			input.ManageUnmanagedMatches = tc.consent
			plan, err := PlanWrite(t.Context(), input)
			if err == nil {
				plan.Close()
				t.Fatal("unqualified enrollment allowed")
			}
			if !plan.Reconciliation.HasErrors() {
				t.Fatalf("expected an ownership conflict: %v", err)
			}
			if !tc.consent {
				for _, row := range plan.Reconciliation.Decisions() {
					if part, ok := row.Aggregate(); ok && part.Reason() == reconcile.ReasonUnmanagedOutputExists {
						if occupancy, seen := part.ContributionOccupancy(); seen && occupancy == "present" {
							return
						}
					}
				}
				t.Fatal("unowned handler not reported as occupied")
			}
		})
	}
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("refusal changed management")
	}
	writeApplyFile(t, path, exact)
	unchanged := keepSettingFile(t, path)
	ordinary.ManageUnmanagedMatches = true
	applyPaths(t, ordinary)
	unchanged()
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 2 {
		t.Fatal("adoption did not enroll both hooks")
	}
	requireHookClaims(t, paths, 1)
}

func TestHookReleaseKeepsUnmanagedOrderAndDropsFinalClaim(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+hookB)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	path := filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json")
	writeApplyFile(t, path, `{"other":42,"hooks":{"Stop":[{"hooks":[{"type":"command","command":"first"},{"type":"command","command":"echo A"},{"type":"command","command":"echo B"},{"type":"command","command":"last"}]},{"matcher":"x","hooks":[{"type":"command","command":"end"}]}]}}`)
	check := func(expected ...string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Other int
			Hooks struct {
				Stop []struct {
					Matcher string
					Hooks   []struct{ Command string }
				}
			}
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		groups := doc.Hooks.Stop
		if doc.Other != 42 || len(groups) != 2 || groups[1].Matcher != "x" || len(groups[1].Hooks) != 1 || groups[1].Hooks[0].Command != "end" {
			t.Fatalf("lost unrelated settings or groups: %s", data)
		}
		var got []string
		for _, h := range groups[0].Hooks {
			got = append(got, h.Command)
		}
		if !slices.Equal(got, expected) {
			t.Fatalf("handlers %v, want %v", got, expected)
		}
	}
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA+strings.Replace(hookB, "echo B", "echo B2", 1))
	release := func() CommandInput {
		return settingReleaseInput(t, paths, entity.KindHook, "alpha", target.TargetCodex, target.ScopeGlobal, "")
	}
	result := applyPaths(t, release())
	if len(result.PathReleases) != 1 || len(loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()) != 1 {
		t.Fatal("expected only alpha released")
	}
	check("first", "echo A", "echo B2", "last")
	requireHookClaims(t, paths, 1)
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA)
	applyPaths(t, release())
	check("first", "echo A", "last")
	requireHookClaims(t, paths, 0)
}

func TestManagedHookRenameKeepsFile(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, paths.ManifestPath, hookHeader+hookA)
	relockPaths(t, paths)
	input := CommandInput{ManifestPath: paths.ManifestPath}
	applyPaths(t, input)
	stable := keepSettingFile(t, filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json"))
	before := loadApplyStatefile(t, paths.StatefilePath)
	writeApplyFile(t, paths.ManifestPath, hookHeader+strings.Replace(hookA, "alpha", "renamed", 1))
	relockPaths(t, paths)
	applyPaths(t, input)
	stable()
	after := loadApplyStatefile(t, paths.StatefilePath)
	if len(after.ManagedAggregates()) != 1 || after.ManagedAggregates()[0].Subject() == before.ManagedAggregates()[0].Subject() {
		t.Fatal("rename did not change the managed membership")
	}
	requireHookClaims(t, paths, 1)
	if retry := applyPaths(t, input); retry.ActionCount != 0 {
		t.Fatal("rename did not settle")
	}
}

func TestHookReleaseWithNativeKey(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const header = `version=1
targets=['claude-code']
[[agent_config]]
id='preferences'
path='settings.json'
source='./preferences.json'
ownership='keys'
`
	source := filepath.Join(paths.ManifestRoot, "preferences.json")
	live := filepath.Join(paths.ManifestRoot, ".claude", "settings.json")
	writeApplyFile(t, source, `{"model":"first"}`)
	manifest := strings.ReplaceAll(header+hookA+hookB, "scope='global'", "scope='project'")
	writeApplyFile(t, paths.ManifestPath, manifest)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	exclude := excludedUnit(t, entity.KindHook, "alpha", target.TargetClaudeCode, target.ScopeProject, "")
	writeApplyFile(t, source, `{"model":"second"}`)
	writeApplyFile(t, paths.ManifestPath, strings.Replace(manifest, "echo B", "echo new", 1))
	applyPaths(t, releaseSettings(t, paths, exclude))
	require := func(model string, want ...string) {
		t.Helper()
		data, err := os.ReadFile(live)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Model string
			Hooks struct {
				Stop []struct{ Hooks []struct{ Command string } }
			}
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, group := range doc.Hooks.Stop {
			for _, h := range group.Hooks {
				got = append(got, h.Command)
			}
		}
		if doc.Model != model || !slices.Equal(got, want) {
			t.Fatalf("unexpected shared settings: %s", data)
		}
	}
	require("second", "echo A", "echo new")
	writeApplyFile(t, source, `{"model":"last"}`)
	writeApplyFile(t, paths.ManifestPath, header+strings.Replace(hookA, "global", "project", 1))
	applyPaths(t, releaseSettings(t, paths, exclude))
	require("last", "echo A")
}

func TestReleasedHookPreservesUnselectedScriptConsumer(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const header = `version=1
targets=['codex','claude-code']

[hook_asset.guard]
kind='file'
source='guard.sh'
`
	const hooks = `
[[hook]]
name='both'
event='Stop'
command='sh {hook_file:guard}'
`
	const script = "echo guard\n"
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, "guard.sh"), script)
	writeApplyFile(t, paths.ManifestPath, header+hooks)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})

	// An older installation can still have an executable-aware baseline
	// when this workspace releases just one of its targets.
	data, err := os.ReadFile(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	hashes := artifact.FileHashes([]byte(script), false)
	writeApplyFile(t, paths.StatefilePath, strings.Replace(string(data), string(hashes.Installed), string(hashes.Source), 1))
	before := loadApplyStatefile(t, paths.StatefilePath)
	if len(before.ManagedPaths()) != 1 || len(before.PathIdentityTargets(before.ManagedPaths()[0])) != 2 || before.ManagedPaths()[0].ContentHash() != hashes.Source {
		t.Fatal("expected one shared installation with a legacy baseline")
	}
	stable := keepSettingFile(t, filepath.Join(paths.ManifestRoot, before.ManagedPaths()[0].Destination().RelativePath()))
	codex := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"))
	claude := keepSettingFile(t, filepath.Join(paths.ManifestRoot, ".claude", "settings.json"))
	asset := excludedUnit(t, entity.KindHookAsset, "guard", "", target.ScopeProject, "")
	selection, err := desired.NewUnmanagedSet([]desired.ManagementUnit{asset})
	if err != nil {
		t.Fatal(err)
	}
	refused, err := PlanWrite(t.Context(), pathReleaseInput(t, paths, selection))
	if err == nil {
		refused.Close()
		t.Fatal("accepted asset-only release")
	}
	if !strings.Contains(err.Error(), "requires unmanaged project hook asset") || !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatalf("wanted a scoped dependency conflict without state changes, got %v", err)
	}

	unit := excludedUnit(t, entity.KindHook, "both", target.TargetCodex, target.ScopeProject, "")
	input := releaseSettings(t, paths, unit)
	input.TargetValues = []string{"codex"}
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{NativeFilesystem: &releaseInterruption{loseWitness: true}})
	if err == nil || result.RemainderAttempted || !strings.Contains(err.Error(), "witness reply lost") {
		t.Fatalf("expected interruption after release: %v", err)
	}
	recovery, err := workflowrecover.Plan(t.Context(), workflowrecover.PlanInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if _, err := workflowrecover.Execute(t.Context(), recovery, workflowrecover.ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	codex()
	claude()
	stable()
	after := loadApplyStatefile(t, paths.StatefilePath)
	rows := after.ManagedPaths()
	if len(rows) != 1 || !rows[0].RetainsInstallation() || !slices.Equal(after.PathIdentityTargets(rows[0]), []target.Target{target.TargetClaudeCode}) {
		t.Fatalf("expected a protected Claude installation: %+v", rows)
	}
	writeApplyFile(t, paths.ManifestPath, header)
	input = releaseSettings(t, paths, unit)
	input.TargetValues = []string{"claude-code"}
	applyPaths(t, input)
	codex()
	stable()
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("script still managed after last consumer left")
	}
}

func TestReleasedHookAssetLifetime(t *testing.T) {
	const assetTemplate = `
[hook_asset.guard]
scope='global'
kind='file'
source='guard.sh'
`
	const other = `
[[mcp_server]]
name='independent'
scope='global'
transport='stdio'
command='other'
`
	first := strings.Replace(hookA, "echo A", "sh {hook_file:guard} first", 1)
	second := strings.Replace(hookB, "echo B", "sh {hook_file:guard} second", 1)
	for _, last := range []string{"release both", "remove", "upgrade", "blocked departure"} {
		t.Run(last, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			source := filepath.Join(paths.ManifestRoot, "guard.sh")
			asset := strings.Replace(assetTemplate, "guard.sh", source, 1)
			writeApplyFile(t, source, "echo old\n")
			writeApplyFile(t, paths.ManifestPath, hookHeader+other+asset+first+second)
			relockPaths(t, paths)
			ordinary := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, ordinary)
			resolve := hostpath.NewResolverWithManagedDataRoot(paths.ManifestRoot, paths.DataDir)
			installed := func(retained bool) string {
				t.Helper()
				rows := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()
				if len(rows) != 1 || rows[0].RetainsInstallation() != retained {
					t.Fatalf("want one script with retained=%t; got %+v", retained, rows)
				}
				path, err := resolve.Resolve(rows[0].Destination())
				if err != nil {
					t.Fatal(err)
				}
				return path
			}
			old := installed(false)
			requireHookClaims(t, paths, 3)
			alpha := excludedUnit(t, entity.KindHook, "alpha", target.TargetCodex, target.ScopeGlobal, "")
			hooks := filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json")
			unchanged := keepSettingFile(t, hooks)
			checkOld := keepSettingFile(t, old)
			if last == "release both" {
				beta := excludedUnit(t, entity.KindHook, "beta", target.TargetCodex, target.ScopeGlobal, "")
				result := applyPaths(t, releaseSettings(t, paths, alpha, beta))
				if len(result.PathReleases) != 3 || !result.PathReleaseProgress.Retired() {
					t.Fatal("expected one release of both hooks and their script")
				}
				unchanged()
			} else {
				applyPaths(t, releaseSettings(t, paths, alpha))
				unchanged()
				if installed(true) != old {
					t.Fatal("shared script moved during release")
				}
				requireHookClaims(t, paths, 3)
				if last == "blocked departure" {
					writeApplyFile(t, paths.ManifestPath, hookHeader+other+asset+first)
					input := releaseSettings(t, paths, alpha)
					registerProjectInterference(t, paths, old, output.WholePathFootprint(), false)
					state := keepSettingFile(t, paths.StatefilePath)
					registry := keepSettingFile(t, paths.OwnershipRegistryPath)
					plan, err := PlanDryRun(t.Context(), input)
					if err != nil {
						t.Fatal(err)
					}
					defer plan.Close()
					if rows := plan.Reconciliation.ManagedPaths(); len(rows) != 1 || rows[0].Reason() != reconcile.ReasonOwnershipConflict || rows[0].MutatesState() {
						t.Fatalf("unqualified script handoff: %+v", rows)
					}
					if _, err := PlanWrite(t.Context(), input); err == nil {
						t.Fatal("accepted a script departure after a competing registration")
					}
					unchanged()
					checkOld()
					registry()
					state()
					return
				}
				if last == "upgrade" {
					writeApplyFile(t, source, "echo updated\n")
					applyPaths(t, releaseSettings(t, paths, alpha))
					next := installed(false)
					if next == old {
						t.Fatal("expected another content-addressed installation")
					}
					assertApplyFileContent(t, next, "echo updated\n")
					content, err := os.ReadFile(hooks)
					if err != nil || !strings.Contains(string(content), old) || !strings.Contains(string(content), next) {
						t.Fatalf("hook references after upgrade: %s, %v", content, err)
					}
					requireHookClaims(t, paths, 3)
					writeApplyFile(t, paths.ManifestPath, hookHeader+other+asset+first)
					applyPaths(t, releaseSettings(t, paths, alpha))
					if _, err := os.Stat(next); !os.IsNotExist(err) {
						t.Fatalf("ordinary replacement incorrectly retained: %v", err)
					}
				} else {
					writeApplyFile(t, paths.ManifestPath, hookHeader+other+asset+first)
					applyPaths(t, releaseSettings(t, paths, alpha))
				}
			}
			checkOld()
			requireHookClaims(t, paths, 1)
			state := loadApplyStatefile(t, paths.StatefilePath)
			if len(state.ManagedPaths()) != 0 || len(state.ManagedAggregates()) != 1 {
				t.Fatal("only the unrelated MCP setting should remain managed")
			}
		})
	}
}
