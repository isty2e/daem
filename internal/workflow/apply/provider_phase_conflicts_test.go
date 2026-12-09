package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestExecuteProviderOutputConflictAfterSettlement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		policy  ConflictPolicy
		choice  ConflictChoice
		prompts int
	}{
		{"ignore without prompting", IgnoreConflicts, StopForConflicts, 0},
		{"confirm twice as conflicts appear", OfferConflicts, DeferShownConflicts, 2},
		{"ignore all further conflicts after confirming", OfferConflicts, IgnoreNewConflicts, 1},
		{"stop with the provider already installed", OfferConflicts, StopForConflicts, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, manifest := writePiProviderMCPFixture(t)
			raw, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			writeApplyFile(t, manifest, string(raw)+"\n[instructions.project]\nsource = \"./instructions.md\"\n")
			writeApplyFile(t, filepath.Join(root, "instructions.md"), "declared instructions\n")
			repeat := tc.policy == OfferConflicts && tc.choice != StopForConflicts
			home := filepath.Join(t.TempDir(), "home")
			t.Setenv("HOME", home)
			globalInstructions := filepath.Join(home, ".pi", "agent", "AGENTS.md")
			if repeat {
				source := filepath.Join(root, "global.md")
				writeApplyFile(t, source, "declared global instructions\n")
				raw, err := os.ReadFile(manifest)
				if err != nil {
					t.Fatal(err)
				}
				writeApplyFile(t, manifest, string(raw)+fmt.Sprintf("\n[instructions.global]\nsource = %q\n", source))
			}
			if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
				t.Fatal(err)
			}
			instructions := filepath.Join(root, "AGENTS.md")
			mcpConfig := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
			prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, ConflictPolicy: tc.policy})
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()
			if len(prepared.DeferredOutputs) != 0 {
				t.Fatal("the conflict should not exist in the first plan")
			}

			const foreign = "instructions created outside daem\n"
			installs, prompts, reservations := 0, 0, 0
			result, err := executeWithDependencies(t.Context(), prepared, ExecuteOptions{
				PlanWasDisclosed: tc.policy == OfferConflicts,
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
					Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
						installs++
						writePiProviderInstallation(t, root, "2.15.0")
						writeApplyFile(t, instructions, foreign)
						return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
					},
				}),
				ResolveNewConflicts: func(_ context.Context, conflicts []DeferredOutput) (ConflictChoice, error) {
					prompts++
					if len(conflicts) != 1 || !conflicts[0].Late {
						t.Fatalf("the confirmation did not identify the late output: %v", conflicts)
					}
					if _, err := os.Stat(mcpConfig); !os.IsNotExist(err) {
						t.Fatalf("MCP config was touched before confirming: %v", err)
					}
					if repeat && prompts == 1 {
						writeApplyFile(t, globalInstructions, foreign)
					}
					return tc.choice, nil
				},
			}, executeDependencies{
				reserveForwardEffects: func(authority recoverygate.EffectAuthority, schedule operationplan.EffectStructure, demand operationplan.Demand) (*recoverygate.ForwardEffectAuthority, error) {
					reservations++
					if installs != 0 {
						t.Fatal("provider ran before the forward reservation")
					}
					return authority.ReserveForwardEffectStructure(schedule, demand)
				},
			})

			if installs != 1 || reservations != 1 || len(result.HostRouteAttempts) != 1 || !result.UncompensatedEffectsAttempted {
				t.Fatalf("settled prefix: installs=%d reservations=%d attempts=%d partial=%t: %v",
					installs, reservations, len(result.HostRouteAttempts), result.UncompensatedEffectsAttempted, err)
			}
			content, readErr := os.ReadFile(instructions)
			if readErr != nil || string(content) != foreign {
				t.Fatalf("the late conflict was overwritten: %q, %v", content, readErr)
			}
			if tc.policy == OfferConflicts && tc.choice == StopForConflicts {
				if !errors.Is(err, context.Canceled) || prompts != 1 || len(result.DeferredOutputs) != 0 {
					t.Fatalf("stopping should preserve the attempt without claiming a deferral: prompts=%d: %v", prompts, err)
				}
				if _, err := os.Stat(mcpConfig); !os.IsNotExist(err) {
					t.Fatalf("MCP config was written after stopping: %v", err)
				}
				return
			}
			expectedDeferrals := 1
			if repeat {
				expectedDeferrals = 2
				content, readErr := os.ReadFile(globalInstructions)
				if readErr != nil || string(content) != foreign {
					t.Fatalf("the conflict that arrived during consent was overwritten: %q, %v", content, readErr)
				}
			}
			if err != nil || prompts != tc.prompts || len(result.DeferredOutputs) != expectedDeferrals ||
				slices.ContainsFunc(result.DeferredOutputs, func(row DeferredOutput) bool { return !row.Late }) || result.ActionCount != 1 {
				t.Fatalf("remaining apply: prompts=%d actions=%d deferrals=%d: %v", prompts, result.ActionCount, len(result.DeferredOutputs), err)
			}
			if _, err := os.Stat(mcpConfig); err != nil {
				t.Fatalf("independent MCP config was not applied: %v", err)
			}
		})
	}
}

func TestExecuteDefersOnlyMCPOutputAfterInstallingProvider(t *testing.T) {
	root, manifest := writePiProviderMCPFixture(t)
	config := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	const outside = `{"mcpServers":{"context7":{"command":"local-command","args":[]}}}` + "\n"
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, ConflictPolicy: IgnoreConflicts})
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	installs := 0
	result, err := ExecuteWithOptions(t.Context(), prepared, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				installs++
				writePiProviderInstallation(t, root, "2.15.0")
				writeApplyFile(t, config, outside)
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil || installs != 1 || len(result.HostRouteAttempts) != 1 ||
		result.ActionCount != 0 || len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late {
		t.Fatalf("provider-only success with a deferred consumer: installs=%d actions=%d deferrals=%d: %v",
			installs, result.ActionCount, len(result.DeferredOutputs), err)
	}
	content, err := os.ReadFile(config)
	if err != nil || string(content) != outside {
		t.Fatalf("deferred MCP config changed: %q: %v", content, err)
	}
}
