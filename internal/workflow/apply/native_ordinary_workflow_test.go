package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/subprocess"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestNativePiOrdinarySuffixUsesOnePreEffectReservation(t *testing.T) {
	root, manifest, _ := nativePiPackageSuffixFixture(t, "", false)
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	reservations := 0
	result, err := executeWithDependencies(t.Context(), prepared, ExecuteOptions{HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{})}, executeDependencies{
		reserveForwardEffects: func(authority recoverygate.EffectAuthority, structure operationplan.EffectStructure, demand operationplan.Demand) (*recoverygate.ForwardEffectAuthority, error) {
			reservations++
			if _, err := os.Stat(filepath.Join(root, ".pi", "settings.json")); !os.IsNotExist(err) {
				t.Fatal("containing reservation followed a native effect", err)
			}
			return authority.ReserveForwardEffectStructure(structure, demand)
		},
	})
	if err != nil || reservations != 1 || result.ActionCount != 2 {
		t.Fatalf("mixed suffix reservation=%d actions=%d: %v", reservations, result.ActionCount, err)
	}
	if content, err := os.ReadFile(filepath.Join(root, "AGENTS.md")); err != nil || string(content) != "ordinary suffix\n" {
		t.Fatal("reserved suffix was not executed", err)
	}
}

func nativePiPackageSuffixFixture(t *testing.T, afterInstall string, globalInstructions bool) (root, manifest, globalOutput string) {
	t.Helper()
	storage, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(storage, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(storage, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(storage, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(storage, "state"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(storage, "pi"))
	root = filepath.Join(storage, "workspace")
	bin := filepath.Join(storage, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nset -eu\nif [ \"$1\" = --version ]; then printf '1.0.2\\n'; exit 0; fi\n[ \"$1\" = install ] && [ \"$2\" = 'git:github.com/acme/pi-tools@v1' ] && [ \"$3\" = -l ] || exit 91\n[ ! -e AGENTS.md ] || exit 92\nprintf '%s\\n' '{\"theme\":\"native-test\",\"packages\":[\"git:github.com/acme/pi-tools@v1\"]}' > .pi/settings.json\n"
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(script+afterInstall), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	manifest = filepath.Join(root, "daem.toml")
	files := map[string]string{
		"daem.toml":       "version=1\ntargets=['pi']\n[instructions.project]\nsource='./instructions.md'\n[[agent_config]]\nid='preferences'\npath='settings.json'\nsource='./preferences.json'\nownership='keys'\n[[extension]]\nid='tools'\ncarrier='pi-package'\ntargets=['pi']\nscope='project'\nsource={host_source='git:github.com/acme/pi-tools@v1'}\n",
		"instructions.md": "ordinary suffix\n", "preferences.json": `{"theme":"native-test"}`,
	}
	globalOutput = filepath.Join(home, ".pi", "agent", "AGENTS.md")
	if globalInstructions {
		source := filepath.Join(root, "global.md")
		files["global.md"] = "global instructions\n"
		files["daem.toml"] += fmt.Sprintf("\n[instructions.global]\nsource = %q\n", source)
		files["daem.toml"] += "\n[[skill]]\nname = 'independent'\nsource = { path = 'skill', mode = 'vendor' }\ntargets = ['pi']\n"
		files["skill/SKILL.md"] = "---\nname: independent\ndescription: Independent output\n---\n"
	}
	for path, content := range files {
		writeApplyFile(t, filepath.Join(root, path), content)
	}
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	return root, manifest, globalOutput
}

func TestNativePiSuffixDefersMCPConflictAfterPackageInstall(t *testing.T) {
	const outside = `{"mcpServers":{"context7":{"command":"local-command","args":[]}}}`
	root, manifest, _ := nativePiPackageSuffixFixture(t, "printf '%s' '"+outside+"' > .pi/mcp.json\n", false)
	content, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, manifest, string(content)+`
[[mcp_server]]
name = "context7"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "node"
args = ["server.js"]
`)
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, ConflictPolicy: IgnoreConflicts})
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	result, err := ExecuteWithOptions(t.Context(), prepared, ExecuteOptions{HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{})})
	if err != nil || len(result.HostRouteAttempts) != 1 || len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late {
		t.Fatalf("attempts=%d deferrals=%v: %v", len(result.HostRouteAttempts), result.DeferredOutputs, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, ".pi", "mcp.json")); err != nil || string(got) != outside {
		t.Fatalf("deferred MCP config changed: %s %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "AGENTS.md")); err != nil || string(got) != "ordinary suffix\n" {
		t.Fatalf("independent suffix missing: %s %v", got, err)
	}
}

func TestNativePiSuffixRequalifiesNewConflicts(t *testing.T) {
	for _, tc := range []struct {
		name          string
		policy        ConflictPolicy
		choice        ConflictChoice
		wantPrompts   int
		wantDeferrals int
	}{
		{"ignore applies a separate output", IgnoreConflicts, StopForConflicts, 0, 1},
		{"ask again if a second conflict appears while confirming", OfferConflicts, DeferShownConflicts, 2, 2},
		{"ignore all further conflicts after confirmation", OfferConflicts, IgnoreNewConflicts, 1, 2},
		{"stop without undoing the installation", OfferConflicts, StopForConflicts, 1, 0},
		{"strict still refuses", StrictConflicts, StopForConflicts, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const external = "created during install\n"
			root, manifest, global := nativePiPackageSuffixFixture(t, "printf 'created during install\\n' > AGENTS.md\n", true)
			project := filepath.Join(root, "AGENTS.md")
			prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, ConflictPolicy: tc.policy})
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()
			if len(prepared.DeferredOutputs) != 0 {
				t.Fatal("there should be no conflict until the install runs")
			}

			prompts, reservations := 0, 0
			result, err := executeWithDependencies(t.Context(), prepared, ExecuteOptions{
				HostRouteExecutor: subprocess.NewCommandExecutor(subprocess.CommandOptions{}),
				PlanWasDisclosed:  tc.policy == OfferConflicts,
				ResolveNewConflicts: func(_ context.Context, newly []DeferredOutput) (ConflictChoice, error) {
					prompts++
					if len(newly) != 1 || !newly[0].Late {
						t.Fatalf("unexpected conflict batch: %v", newly)
					}
					if prompts == 1 && tc.choice != StopForConflicts {
						writeApplyFile(t, global, external)
					}
					return tc.choice, nil
				},
			}, executeDependencies{
				reserveForwardEffects: func(authority recoverygate.EffectAuthority, structure operationplan.EffectStructure, demand operationplan.Demand) (*recoverygate.ForwardEffectAuthority, error) {
					reservations++
					return authority.ReserveForwardEffectStructure(structure, demand)
				},
			})

			if reservations != 1 || len(result.HostRouteAttempts) != 1 ||
				result.HostRouteAttempts[0].Reason() != durableattempt.HostRouteReasonObservedPresent {
				t.Fatalf("reservation=%d attempts=%v: %v", reservations, result.HostRouteAttempts, err)
			}
			if got, readErr := os.ReadFile(project); readErr != nil || string(got) != external {
				t.Fatalf("conflicting project instructions changed: %q: %v", got, readErr)
			}
			if prompts != tc.wantPrompts || len(result.DeferredOutputs) != tc.wantDeferrals {
				t.Fatalf("prompts=%d deferrals=%d: %v", prompts, len(result.DeferredOutputs), err)
			}
			if tc.wantDeferrals == 0 {
				if err == nil || (tc.policy == OfferConflicts && !errors.Is(err, context.Canceled)) {
					t.Fatalf("expected refusal after settlement, got %v", err)
				}
				if _, err := os.Stat(global); !os.IsNotExist(err) {
					t.Fatalf("continued with the independent output after refusing: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, ".pi", "skills", "independent", "SKILL.md")); err != nil {
				t.Fatalf("the independent skill was not applied: %v", err)
			}
			want := "global instructions\n"
			if tc.wantDeferrals == 2 {
				want = external
			}
			if got, err := os.ReadFile(global); err != nil || string(got) != want {
				t.Fatalf("global instructions = %q, want %q: %v", got, want, err)
			}
		})
	}
}

func TestNativeOrdinaryFirstApplyUsesOneWorkflow(t *testing.T) {
	storage := t.TempDir()
	t.Setenv("HOME", filepath.Join(storage, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(storage, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(storage, "codex"))
	root := filepath.Join(storage, "workspace")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "daem.toml")
	files := map[string]string{
		"daem.toml":        "version=1\ntargets=['codex']\n[instructions.project]\nsource='./instructions.md'\n[[agent_config]]\nid='preferences'\npath='config.toml'\nsource='./preferences.toml'\nownership='keys'\n",
		"instructions.md":  "ordinary instructions\n",
		"preferences.toml": "model='native-test'\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	planned, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), planned, ExecuteOptions{})
	if err != nil {
		t.Fatalf("mixed first Apply attempted=%t actions=%d: %+v", result.ExecutionAttempted, result.ActionCount, err)
	}
	for _, path := range []string{"AGENTS.md", filepath.Join(".codex", "config.toml")} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatal("mixed output was not published", path, err)
		}
	}

	if err := os.WriteFile(filepath.Join(root, "instructions.md"), []byte("updated ordinary instructions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: manifest}); err != nil {
		t.Fatal(err)
	}
	planned, err = PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatal(err)
	}
	result, err = ExecuteWithOptions(t.Context(), planned, ExecuteOptions{})
	if err != nil {
		t.Fatalf("ordinary update with current keys attempted=%t actions=%d: %+v", result.ExecutionAttempted, result.ActionCount, err)
	}

	planned, err = PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
	if err != nil {
		t.Fatalf("current mixed plan: %+v", err)
	}
	result, err = ExecuteWithOptions(t.Context(), planned, ExecuteOptions{})
	if err != nil {
		t.Fatalf("current mixed execution attempted=%t: %+v", result.ExecutionAttempted, err)
	}
	if result.ActionCount != 0 {
		t.Fatalf("current mixed execution reported %d actions", result.ActionCount)
	}
}
