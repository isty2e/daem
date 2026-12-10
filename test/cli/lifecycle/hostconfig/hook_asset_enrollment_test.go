package cli_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestApplyHookAssetEnrollment(t *testing.T) {
	for _, test := range []struct {
		name         string
		replaceAsset bool
		lateHook     bool
		wantEnrolled bool
	}{
		{name: "replacement with disjoint previous targets", replaceAsset: true},
		{name: "deferred new hook"},
		{name: "hook admitted", wantEnrolled: true},
		{name: "late conflict", lateHook: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := filepath.Join(root, "daem.toml")
			const next = "#!/bin/sh\n: next\n"
			manifestBoth := hookAssetManifest("{hook_file:guard} --check")
			manifestClaude := strings.Replace(manifestBoth,
				"targets = [\"codex\", \"claude-code\"]\ntimeout = 5",
				"targets = [\"claude-code\"]\ntimeout = 5", 1)
			testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
			testkit.WriteFile(t, root, "daem.toml", manifestClaude)
			runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
			runHookAssetCLI(t, []string{"apply", "--manifest", manifest, "--yes"}, 0)
			installedAsset := hookAssetDestination(root, "guard", hookAssetHash(installedGuard, true))
			claudeOutput := filepath.Join(root, ".claude", "settings.json")
			claudeBefore := testkit.ReadFile(t, claudeOutput)

			writeSharedGuardInstruction(t, root, manifestBoth)
			if test.replaceAsset {
				testkit.WriteFile(t, root, "hooks/guard.sh", next)
			}
			runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
			codexHooks := filepath.Join(root, ".codex", "hooks.json")
			const localHook = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"printf local"}]}]}}`
			if !test.wantEnrolled && !test.lateHook && !test.replaceAsset {
				testkit.WriteFile(t, filepath.Dir(codexHooks), filepath.Base(codexHooks), localHook)
			}

			deferredKinds := make(map[string]int)
			if test.lateHook {
				ctx := t.Context()
				plan, err := applyworkflow.PlanWrite(ctx, applyworkflow.CommandInput{
					ManifestPath: manifest, TargetValues: []string{"codex"}, ConflictPolicy: applyworkflow.IgnoreConflicts,
				})
				defer plan.Close()
				if err != nil || len(plan.DeferredOutputs) != 0 {
					t.Fatalf("approval before the hook conflict: deferrals=%v error=%v", plan.DeferredOutputs, err)
				}
				testkit.WriteFile(t, filepath.Dir(codexHooks), filepath.Base(codexHooks), localHook)
				result, err := applyworkflow.ExecuteWithOptions(ctx, plan, applyworkflow.ExecuteOptions{})
				if err != nil {
					t.Fatal(err)
				}
				for _, deferred := range result.DeferredOutputs {
					if !deferred.Late {
						t.Fatalf("new conflict should be reported as late: %+v", deferred)
					}
					if _, asset := deferred.Decision.ManagedPath(); asset {
						deferredKinds[string(entity.KindHookAsset)]++
					} else {
						deferredKinds[string(entity.KindHook)]++
					}
				}
			} else {
				out, _ := runHookAssetCLI(t, []string{"apply", "--manifest", manifest, "--target", "codex", "--ignore", "--yes", "--json"}, 0)
				for _, deferred := range clijson.DecodeApplyResult(t, []byte(out)).DeferredOutputs {
					deferredKinds[deferred.Resource.Kind]++
				}
			}
			testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
			testkit.AssertFileContent(t, claudeOutput, string(claudeBefore))
			testkit.AssertFileContent(t, installedAsset, installedGuard)

			hookKind, assetKind := string(entity.KindHook), string(entity.KindHookAsset)
			wantDeferrals := make(map[string]int)
			switch {
			case test.replaceAsset:
				testkit.AssertPathMissing(t, codexHooks)
				testkit.AssertPathMissing(t, hookAssetDestination(root, "guard", hookAssetHash(next, true)))
				wantDeferrals[hookKind], wantDeferrals[assetKind] = 1, 1
			case test.wantEnrolled:
				if got := string(testkit.ReadFile(t, codexHooks)); !strings.Contains(got, installedAsset+" --check") {
					t.Fatalf("the admitted Codex hook did not use the asset: %s", got)
				}
			default:
				testkit.AssertFileContent(t, codexHooks, localHook)
				wantDeferrals[hookKind] = 1
				if test.lateHook {
					wantDeferrals[assetKind] = 1
				}
			}
			if !maps.Equal(deferredKinds, wantDeferrals) {
				t.Fatalf("deferred outputs = %v, want %v", deferredKinds, wantDeferrals)
			}

			wantConsumers := []string{"claude-code"}
			if test.wantEnrolled {
				wantConsumers = append(wantConsumers, "codex")
			}
			assertGuardConsumers(t, root, installedGuard, wantConsumers)
		})
	}
}
