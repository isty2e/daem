package cli_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit"
)

func TestPropertyApplyIgnoreAtEitherQualificationBoundary(t *testing.T) {
	type scenario struct {
		name, change, conflict         string
		selectCodex, missingBeforePlan bool
		keepCodex, keepClaude          bool
	}
	cases := []scenario{
		{name: "retire_both_codex_changed", conflict: "codex", keepCodex: true},
		{name: "retire_both_claude_changed", conflict: "claude", keepClaude: true},
		{name: "retire_both_asset_changed", conflict: "asset_drift"},
		{name: "retire_only_codex_retained_asset_changed", conflict: "asset_drift", selectCodex: true, keepClaude: true},
		{name: "retire_only_codex_retained_asset_deleted", conflict: "asset_deleted", selectCodex: true, keepClaude: true},
		{name: "absent_retirement_claude_changed", conflict: "claude", missingBeforePlan: true, keepClaude: true},
		{name: "replace_shared_asset_claude_changed", change: "replace", conflict: "claude", keepCodex: true, keepClaude: true},
	}
	for _, test := range cases {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/late=%t", test.name, late), func(t *testing.T) {
				root, manifest, old := installSharedGuard(t)
				codex := filepath.Join(root, ".codex", "hooks.json")
				claude := filepath.Join(root, ".claude", "settings.json")
				codexHost := string(testkit.ReadFile(t, codex))
				claudeHost := string(testkit.ReadFile(t, claude))
				oldContents := installedGuard
				oldMissing := test.missingBeforePlan

				const newScript = "#!/bin/sh\n: next\n"
				next := hookAssetDestination(root, "next", hookAssetHash(newScript, true))
				switch test.change {
				case "":
					writeSharedGuardInstruction(t, root, "version = 1\ntargets = ['codex','claude-code']\n")
				case "replace":
					testkit.WriteFile(t, root, "hooks/guard.sh", newScript)
					writeSharedGuardInstruction(t, root, hookAssetManifest("{hook_file:guard} --check"))
					next = hookAssetDestination(root, "guard", hookAssetHash(newScript, true))
				}
				runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

				if test.missingBeforePlan {
					if err := os.Remove(old); err != nil {
						t.Fatal(err)
					}
				}
				conflict := func() {
					t.Helper()
					switch test.conflict {
					case "codex":
						edited := strings.Replace(codexHost, " --check", " --host", 1)
						if edited == codexHost {
							t.Fatal("fixture did not edit the installed Codex value")
						}
						codexHost = edited
						testkit.WriteFile(t, filepath.Dir(codex), filepath.Base(codex), codexHost)
					case "claude":
						edited := strings.Replace(claudeHost, " --check", " --host", 1)
						if edited == claudeHost {
							t.Fatal("fixture did not edit the installed Claude value")
						}
						claudeHost = edited
						testkit.WriteFile(t, filepath.Dir(claude), filepath.Base(claude), claudeHost)
					case "asset_drift":
						oldContents = "#!/bin/sh\n: host retained edit\n"
						testkit.WriteFile(t, filepath.Dir(old), filepath.Base(old), oldContents)
					case "asset_deleted":
						oldMissing = true
						if err := os.Remove(old); err != nil {
							t.Fatal(err)
						}
					default:
						t.Fatal("bad conflict in fixture", test.conflict)
					}
				}
				if !late {
					conflict()
				}
				ctx := t.Context()
				input := applyworkflow.CommandInput{ManifestPath: manifest, ConflictPolicy: applyworkflow.IgnoreConflicts}
				if test.selectCodex {
					input.TargetValues = []string{"codex"}
				}
				approved, err := applyworkflow.PlanWrite(ctx, input)
				defer approved.Close()
				if err != nil {
					t.Fatalf("approval: %v", err)
				}
				if late {
					if len(approved.DeferredOutputs) != 0 {
						t.Fatalf("conflict appeared before its injection: %+v", approved.DeferredOutputs)
					}
					conflict()
				}
				result, err := applyworkflow.ExecuteWithOptions(ctx, approved, applyworkflow.ExecuteOptions{})
				if err != nil {
					_, fileErr := os.Stat(filepath.Join(root, "AGENTS.md"))
					t.Fatalf("execute: %v (independent AGENTS.md absent=%t)", err, errors.Is(fileErr, os.ErrNotExist))
				}
				if test.selectCodex {
					// Claude Code still uses the same file. Ending Codex's use has
					// no file action that a local edit could defer.
					if len(result.DeferredOutputs) != 0 {
						t.Fatalf("unrelated file conflict deferred work: %+v", result.DeferredOutputs)
					}
				} else if late {
					found := false
					for _, output := range result.DeferredOutputs {
						if path, ok := output.Decision.ManagedPath(); ok && output.Late {
							previous, exists := path.PreviousState()
							found = found || exists && previous.Destination().String() == hookAssetStatePath("guard", hookAssetHash(installedGuard, true))
						}
					}
					if !found {
						t.Fatalf("the approved asset effect was not reported as deferred: %+v", result.DeferredOutputs)
					}
				}
				testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
				if !test.selectCodex {
					testkit.AssertFileContent(t, filepath.Join(root, "CLAUDE.md"), "# Independent instructions\n")
				}
				if test.keepCodex {
					testkit.AssertFileContent(t, codex, codexHost)
				} else {
					testkit.AssertPathMissing(t, codex)
				}
				if test.keepClaude {
					testkit.AssertFileContent(t, claude, claudeHost)
				} else {
					testkit.AssertPathMissing(t, claude)
				}
				if oldMissing {
					testkit.AssertPathMissing(t, old)
				} else {
					testkit.AssertFileContent(t, old, oldContents)
				}
				oldDestination := hookAssetStatePath("guard", hookAssetHash(installedGuard, true))
				managed := false
				for _, row := range loadHookAssetState(t, root).ManagedPaths() {
					managed = managed || row.Destination().String() == oldDestination
				}
				if !managed {
					t.Fatalf("the ignored or still-referenced previous asset lost its management: %s", oldDestination)
				}
				if test.change == "replace" {
					testkit.AssertPathMissing(t, next)
				}
			})
		}
	}
}

func TestApplyIgnoreDoesNotTurnApprovedHookAssetRecordIntoFileCreation(t *testing.T) {
	root, manifest, assetPath := installSharedGuard(t)
	claudePath := filepath.Join(root, ".claude", "settings.json")
	previousClaude := string(testkit.ReadFile(t, claudePath))
	onlyClaude := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
		"targets = [\"codex\", \"claude-code\"]\ntimeout = 5",
		"targets = [\"claude-code\"]\ntimeout = 5", 1)
	writeSharedGuardInstruction(t, root, onlyClaude)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

	ctx := t.Context()
	plan, err := applyworkflow.PlanWrite(ctx, applyworkflow.CommandInput{
		ManifestPath: manifest, ConflictPolicy: applyworkflow.IgnoreConflicts,
	})
	defer plan.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(assetPath); err != nil {
		t.Fatal(err)
	}
	result, err := applyworkflow.ExecuteWithOptions(ctx, plan, applyworkflow.ExecuteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late {
		t.Fatalf("the asset was not deferred: %+v", result.DeferredOutputs)
	}
	testkit.AssertPathMissing(t, assetPath)
	testkit.AssertPathMissing(t, filepath.Join(root, ".codex", "hooks.json"))
	testkit.AssertFileContent(t, claudePath, previousClaude)
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
	assertGuardConsumers(t, root, installedGuard, []string{"claude-code"})
}
