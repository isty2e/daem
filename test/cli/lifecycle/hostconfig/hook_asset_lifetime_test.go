package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

const installedGuard = "#!/bin/sh\n: old\n"

func TestApplyKeepsSharedHookAssetReplacementTogether(t *testing.T) {
	root, manifest, oldPath := installSharedGuard(t)
	const newGuard = "#!/bin/sh\n: new\n"
	nextPath := hookAssetDestination(root, "guard", hookAssetHash(newGuard, true))
	claude := filepath.Join(root, ".claude", "settings.json")
	codex := filepath.Join(root, ".codex", "hooks.json")
	beforeClaude := string(testkit.ReadFile(t, claude))
	beforeCodex := string(testkit.ReadFile(t, codex))
	statePath := filepath.Join(root, ".daem", "state.json")
	beforeState := string(testkit.ReadFile(t, statePath))

	testkit.WriteFile(t, root, "hooks/guard.sh", newGuard)
	writeSharedGuardInstruction(t, root, hookAssetManifest("{hook_file:guard} --check"))
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)

	out, refusal := runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 1)
	if !strings.Contains(out+refusal, "installed hooks on claude-code") {
		t.Fatalf("refusal did not identify the other consumer: %s%s", out, refusal)
	}
	testkit.AssertFileContent(t, statePath, beforeState)
	testkit.AssertPathMissing(t, filepath.Join(root, "AGENTS.md"))

	out, _ = runHookAssetCLI(t, []string{"apply", "--target", "codex", "--ignore", "--yes", "--json", "--manifest", manifest}, 0)
	result := clijson.DecodeApplyResult(t, []byte(out))
	reasons := make(map[string]string)
	for _, row := range result.DeferredOutputs {
		reasons[row.Resource.Kind] = row.Reason
	}
	if result.ActionCount != 1 || len(result.DeferredOutputs) != 2 ||
		reasons["hook_asset"] != "hook_asset_in_use" || reasons["hook"] != "depends_on_conflict" {
		t.Fatalf("only the independent instruction should apply: %s", out)
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
	testkit.AssertFileContent(t, claude, beforeClaude)
	testkit.AssertFileContent(t, codex, beforeCodex)
	testkit.AssertFileContent(t, oldPath, installedGuard)
	testkit.AssertPathMissing(t, nextPath)
	assertGuardConsumers(t, root, installedGuard, []string{"claude-code", "codex"})

	runHookAssetCLI(t, []string{"apply", "--yes", "--manifest", manifest}, 0)
	testkit.AssertPathMissing(t, oldPath)
	testkit.AssertFileContent(t, nextPath, newGuard)
	for _, hook := range []string{claude, codex} {
		if !strings.Contains(string(testkit.ReadFile(t, hook)), nextPath) {
			t.Fatalf("%s did not switch to the new asset", hook)
		}
	}
	state := loadHookAssetState(t, root)
	testkit.AssertManagedPathStateMissing(t, state, entity.KindHookAsset, "guard", "project",
		hookAssetStatePath("guard", hookAssetHash(installedGuard, true)))
	assertGuardConsumers(t, root, newGuard, []string{"claude-code", "codex"})
}

func TestApplyRetainsAssetUsedByEarlierDeferredHook(t *testing.T) {
	for _, scenario := range []struct {
		name          string
		legacy, alias bool
	}{
		{name: "successive selections"},
		{name: "older consumer record", legacy: true},
		{name: "same workspace through an alias", alias: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root, manifest, asset := installSharedGuard(t)
			claude := filepath.Join(root, ".claude", "settings.json")
			baseline := string(testkit.ReadFile(t, claude))
			host := strings.Replace(baseline, " --check", " --host", 1)
			testkit.WriteFile(t, filepath.Dir(claude), filepath.Base(claude), host)
			codexOnly := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
				"targets = [\"codex\", \"claude-code\"]\ntimeout = 5", "targets = [\"codex\"]\ntimeout = 5", 1)
			testkit.WriteFile(t, root, "daem.toml", codexOnly)
			runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
			runHookAssetCLI(t, []string{"apply", "--ignore", "--yes", "--manifest", manifest}, 0)
			testkit.AssertFileContent(t, claude, host)
			testkit.AssertFileContent(t, asset, installedGuard)
			assertGuardConsumers(t, root, installedGuard, []string{"claude-code", "codex"})
			if scenario.legacy {
				writeOldGuardConsumerRecord(t, root)
			}

			writeSharedGuardInstruction(t, root, "version = 1\ntargets = ['codex','claude-code']\n")
			runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
			if scenario.alias {
				link := filepath.Join(t.TempDir(), "linked-project")
				if err := os.Symlink(root, link); err != nil {
					t.Fatal(err)
				}
				manifest = filepath.Join(link, "daem.toml")
			}
			runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 0)
			testkit.AssertPathMissing(t, filepath.Join(root, ".codex", "hooks.json"))
			testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "# Independent instructions\n")
			testkit.AssertFileContent(t, claude, host)
			testkit.AssertFileContent(t, asset, installedGuard)
			assertGuardConsumers(t, root, installedGuard, []string{"claude-code"})
			if scenario.legacy {
				writeOldGuardConsumerRecord(t, root)
			}

			// Restoring the recorded hook value permits its normal removal.
			testkit.WriteFile(t, filepath.Dir(claude), filepath.Base(claude), baseline)
			runHookAssetCLI(t, []string{"apply", "--target", "claude-code", "--yes", "--manifest", manifest}, 0)
			testkit.AssertPathMissing(t, claude)
			if scenario.legacy {
				// A second old record has an unselected part, not a confirmed user.
				testkit.AssertFileContent(t, asset, installedGuard)
				assertGuardConsumers(t, root, installedGuard, []string{"codex"})
				runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 0)
			}
			testkit.AssertPathMissing(t, asset)
			state := loadHookAssetState(t, root)
			if len(state.ManagedAggregates()) != 0 {
				t.Fatal("the last installed hook was not retired")
			}
			testkit.AssertManagedPathStateMissing(t, state, entity.KindHookAsset, "guard", "project",
				hookAssetStatePath("guard", hookAssetHash(installedGuard, true)))
		})
	}
}

func installSharedGuard(t *testing.T) (root, manifest, path string) {
	t.Helper()
	root = t.TempDir()
	manifest = filepath.Join(root, "daem.toml")
	path = hookAssetDestination(root, "guard", hookAssetHash(installedGuard, true))
	testkit.WriteFile(t, root, "hooks/guard.sh", installedGuard)
	testkit.WriteFile(t, root, "daem.toml", hookAssetManifest("{hook_file:guard} --check"))
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--yes", "--manifest", manifest}, 0)
	testkit.AssertFileContent(t, path, installedGuard)
	return root, manifest, path
}

func writeSharedGuardInstruction(t *testing.T, root, manifest string) {
	t.Helper()
	testkit.WriteFile(t, root, "guide.md", "# Independent instructions\n")
	testkit.WriteFile(t, root, "daem.toml", manifest+"\n[instructions.project]\nsource='guide.md'\n")
}

func assertGuardConsumers(t *testing.T, root, script string, consumers []string) {
	t.Helper()
	testkit.AssertManagedPathState(t, loadHookAssetState(t, root), entity.KindHookAsset, "guard",
		consumers, "project", hookAssetStatePath("guard", hookAssetHash(script, true)),
		string(artifact.InstalledFileHash([]byte(script))), "file")
}

func writeOldGuardConsumerRecord(t *testing.T, root string) {
	t.Helper()
	snapshot := loadHookAssetState(t, root)
	paths := snapshot.ManagedPaths()
	index := slices.IndexFunc(paths, func(path durable.ManagedPathState) bool {
		id, backed := topologyprojection.EntityID(path.Subject())
		return backed && id.Kind() == entity.KindHookAsset && id.Name() == "guard"
	})
	if index < 0 {
		t.Fatal("expected a guard asset baseline")
	}
	before := paths[index]
	codexOnly, err := durable.NewManagedPathState(before.Subject(), []target.Target{target.TargetCodex}, before.Scope(),
		before.Destination(), before.ContentHash(), before.ContentKind(), before.PermissionPolicy(), before.FileMode())
	if err != nil {
		t.Fatal(err)
	}
	paths[index] = codexOnly
	snapshot, err = snapshot.WithManagedPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	content, err := statefile.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".daem", "state.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
}
