package apply

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestProviderRequalificationDefersApprovedHookAssetRetirement(t *testing.T) {
	root, manifest := writePiProviderMCPFixture(t)
	providerManifest, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, manifest, `
version = 1
targets = ["codex", "claude-code"]

[hook_asset.guard]
source = "guard.sh"
kind = "file"

[[hook]]
name = "protect"
event = "Stop"
command = "sh '{hook_file:guard}' --check"
`)
	const guard = "#!/bin/sh\ntrue\n"
	writeApplyFile(t, filepath.Join(root, "guard.sh"), guard)
	ctx := t.Context()
	lock := func() {
		t.Helper()
		if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: manifest}); err != nil {
			t.Fatal(err)
		}
	}
	lock()
	initial, err := PlanWrite(ctx, CommandInput{ManifestPath: manifest})
	defer initial.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(ctx, initial, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}

	statePath := filepath.Join(root, ".daem", "state.json")
	installedPaths := loadApplyStatefile(t, statePath).ManagedPaths()
	if len(installedPaths) != 1 {
		t.Fatalf("expected a single installed asset, got %d", len(installedPaths))
	}
	asset := installedPaths[0]
	assetPath := filepath.Join(root, asset.Destination().RelativePath())
	claudePath := filepath.Join(root, ".claude", "settings.json")
	previousClaude, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	drifted := strings.Replace(string(previousClaude), " --check", " --local", 1)
	if drifted == string(previousClaude) {
		t.Fatal("expected an installed Claude hook")
	}

	next := strings.Replace(string(providerManifest), `targets = ["pi"]`, `targets = ["pi", "codex", "claude-code"]`, 1)
	writeApplyFile(t, manifest, next+"\n[instructions.project]\nsource = 'instructions.md'\n")
	writeApplyFile(t, filepath.Join(root, "instructions.md"), "independent project instructions\n")
	lock()

	plan, err := PlanWrite(ctx, CommandInput{ManifestPath: manifest, ConflictPolicy: IgnoreConflicts})
	defer plan.Close()
	if err != nil {
		t.Fatal(err)
	}
	installs := 0
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{
		HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{
			Runner: func(_ context.Context, _ subprocess.CommandRequest) subprocess.CommandResult {
				installs++
				writePiProviderInstallation(t, root, "2.15.0")
				writeApplyFile(t, claudePath, drifted)
				return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
			},
		}),
	})
	if err != nil || installs != 1 || len(result.HostRouteAttempts) != 1 {
		t.Fatalf("provider attempts = %d (ran %d times), apply error = %v", len(result.HostRouteAttempts), installs, err)
	}
	if !slices.ContainsFunc(result.DeferredOutputs, func(row DeferredOutput) bool {
		return row.Late && row.Dependent && row.Decision.Subject() == asset.Subject()
	}) {
		t.Fatalf("the approved retirement was not deferred: %+v", result.DeferredOutputs)
	}

	if !slices.ContainsFunc(loadApplyStatefile(t, statePath).ManagedPaths(), asset.Equal) {
		t.Fatal("the deferred asset's management changed")
	}
	for file, expected := range map[string]string{
		assetPath: guard, claudePath: drifted, filepath.Join(root, "AGENTS.md"): "independent project instructions\n",
	} {
		actual, err := os.ReadFile(file)
		if err != nil || string(actual) != expected {
			t.Fatalf("%s = %q, want %q: %v", file, actual, expected, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".codex", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("independent Codex hook was not removed: %v", err)
	}
}
