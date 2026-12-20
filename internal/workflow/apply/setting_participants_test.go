package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/reconcile"
	workflowlist "github.com/isty2e/daem/internal/workflow/list"
	workflowstatus "github.com/isty2e/daem/internal/workflow/status"
	"github.com/isty2e/daem/test/outputtest"
)

func TestWholeDepartureDoesNotReleaseItsAddressForAnotherKey(t *testing.T) {
	for _, scenario := range []string{"verified", "stale", "missing", "remove", "retire", "move alone"} {
		t.Run(scenario, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			const base = "version=1\ntargets=['codex']\n"
			file := func(name string) string {
				return "[[agent_config]]\nid='prefs'\npath='" + name + "'\nsource='preferences.toml'\nownership='document'\n"
			}
			writeApplyFile(t, paths.ManifestPath, base+file("prefs.toml"))
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			writeApplyFile(t, source, "model='first'\n")
			relockPaths(t, paths)
			applyPaths(t, input)
			old := filepath.Join(paths.ManifestRoot, ".codex", "prefs.toml")
			next := filepath.Join(filepath.Dir(old), "moved.toml")
			body := base
			if scenario != "remove" && scenario != "retire" {
				body += file("moved.toml")
			}
			if scenario != "move alone" {
				body += "[[agent_config]]\nid='additional'\npath='prefs.toml'\nsource='other.toml'\nownership='keys'\n"
				writeApplyFile(t, filepath.Join(paths.ManifestRoot, "other.toml"), "other=1\n")
			}
			writeApplyFile(t, paths.ManifestPath, body)
			relockPaths(t, paths)
			absent := func(name string) {
				t.Helper()
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected absent %s: %v", name, err)
				}
			}
			switch scenario {
			case "move alone":
				applyPaths(t, input)
				assertApplyFileContent(t, next, "model='first'\n")
				absent(old)
				return
			case "stale":
				writeApplyFile(t, source, "model='edited'\n")
			case "missing":
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			case "retire":
				if err := os.Remove(old); err != nil {
					t.Fatal(err)
				}
			}

			state, registry := keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)
			inventory, err := workflowlist.RunOutputs(t.Context(), workflowlist.Input{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			key, _ := output.NewKeyPath("other")
			blocked := false
			for _, item := range inventory.Inventory.Blocked() {
				if _, path, ok := item.AgentConfigKey(); ok && path == key && item.Reason() == reconcile.ReasonOwnershipConflict {
					blocked = true
				}
			}
			if !blocked {
				t.Errorf("inventory lost the recorded file's claim: %v", inventory.Inventory.Blocked())
			}
			status, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			rows := status.Reconciliation.Aggregates()
			if len(rows) != 1 || rows[0].Reason() != reconcile.ReasonOwnershipConflict {
				t.Errorf("status did not retain collision: %v", rows)
			}
			for _, policy := range []ConflictPolicy{StrictConflicts, IgnoreConflicts} {
				input.ConflictPolicy = policy
				if plan, err := PlanWrite(t.Context(), input); err == nil {
					plan.Close()
					t.Errorf("admitted overlapping work with policy %v", policy)
				}
			}
			if scenario == "retire" {
				absent(old)
			} else {
				assertApplyFileContent(t, old, "model='first'\n")
			}
			absent(next)
			state()
			registry()
		})
	}
}

func TestMissingBindingDoesNotReclassifySharedServer(t *testing.T) {
	for _, name := range []string{"config.toml", "alias/config.toml"} {
		t.Run(name, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			dir := filepath.Join(paths.ManifestRoot, ".codex")
			if name != "config.toml" {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(".", filepath.Join(dir, "alias")); err != nil {
					t.Fatal(err)
				}
			}
			manifest := "version=1\ntargets=['codex']\n[[mcp_server]]\nname='single'\nscope='project'\ntransport='stdio'\ncommand='existing-server'\n[[agent_config]]\nid='preferences'\npath='" + name + "'\nsource='preferences.toml'\nownership='keys'\n"
			writeApplyFile(t, paths.ManifestPath, manifest)
			relockPaths(t, paths)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			live := filepath.Join(dir, "config.toml")
			disturbSettingRegistration(t, paths, live, "missing binding")
			file, state, registry := keepSettingFile(t, live), keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)

			for _, edit := range []bool{false, true} {
				if edit {
					writeApplyFile(t, paths.ManifestPath, strings.Replace(manifest, "existing-server", "new-server", 1))
					relockPaths(t, paths)
				}
				status, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath})
				if err != nil {
					t.Fatal(err)
				}
				var server, setting bool
				for _, doc := range status.Reconciliation.Aggregates() {
					for _, projection := range doc.Projections() {
						for _, row := range projection.SubjectDecisions() {
							if row.Footprint() == outputtest.KeyFootprint(t, "model") {
								setting = row.Reason() == reconcile.ReasonOwnershipStateConflict
							} else {
								server = (!edit && row.IsNoOp()) || (edit && row.Reason() == reconcile.ReasonOwnershipStateConflict)
							}
						}
					}
				}
				if !server || !setting {
					t.Fatalf("edit=%t: valid server result=%t, binding conflict=%t", edit, server, setting)
				}
				if edit {
					input.ConflictPolicy = IgnoreConflicts
					if plan, err := PlanWrite(t.Context(), input); err == nil {
						plan.Close()
						t.Fatal("admitted mutation without a complete baseline")
					}
				}
			}
			file()
			state()
			registry()
		})
	}
}

func TestUnreadableProjectHookWithCompetingClaim(t *testing.T) {
	for _, key := range []string{"hooks", "other"} {
		t.Run(key, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			live := filepath.Join(paths.ManifestRoot, ".claude", "settings.json")
			writeApplyFile(t, live, "{}\n")
			writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['claude-code']\n[instructions.project]\nsource='instructions.md'\n"+strings.Replace(hookA, "global", "project", 1))
			relockPaths(t, paths)
			registerProjectInterference(t, paths, live, outputtest.KeyFootprint(t, key), false)
			restore := keepSettingFile(t, live)
			info, err := os.Stat(live)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(live, 0); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chmod(live, info.Mode().Perm()); err != nil {
					t.Fatal(err)
				}
				restore()
			}()
			if _, err := os.ReadFile(live); err == nil {
				t.Skip("reader can bypass mode bits")
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}

			result, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			want := reconcile.ReasonMissingLiveObservation
			if key == "hooks" {
				want = reconcile.ReasonOwnershipConflict
			}
			rows := result.Reconciliation.Aggregates()
			if len(rows) != 1 {
				t.Fatalf("hook documents: %d", len(rows))
			}
			if rows[0].Reason() != want {
				t.Fatalf("hook: %s, want %s", rows[0].Reason(), want)
			}
			list, err := workflowlist.RunOutputs(t.Context(), workflowlist.Input{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			blocked := list.Inventory.Blocked()
			if key == "hooks" && (len(blocked) != 1 || blocked[0].Reason() != want) || key != "hooks" && len(blocked) != 0 {
				t.Fatalf("hook ownership: %+v", blocked)
			}
			input := CommandInput{ManifestPath: paths.ManifestPath, ConflictPolicy: IgnoreConflicts}
			if key == "hooks" {
				if plan, err := PlanWrite(t.Context(), input); err == nil {
					plan.Close()
					t.Fatal("deferred a competing hook claim")
				}
			} else {
				applyPaths(t, input)
				assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, "CLAUDE.md"), "ordinary instructions\n")
			}
		})
	}
}
