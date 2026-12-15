package cli_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestStatusPreservesIndependentSourceChecks(t *testing.T) {
	for _, tc := range []struct {
		name, unavailable, blocked, reason string
		retire, returned                   bool
	}{
		{"instruction", "guide.md", "project", "missing_live_observation", false, false},
		{"setting", "preferences.toml", "preferences", "missing_live_observation", false, false},
		{"before deletion", "preferences.toml", "preferences", "missing_live_observation", true, false},
		{"returned before deletion", "preferences.toml", "preferences", "stale_lock", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, manifest := namedSourcePair(t, "preferences.toml")
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
			if tc.retire {
				testkit.WriteFile(t, root, "preferences.toml", "# No managed settings\n")
				nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
			}
			if tc.returned {
				testkit.WriteFile(t, root, "preferences.toml", "model='returned'\n")
			} else if err := os.Remove(filepath.Join(root, tc.unavailable)); err != nil {
				t.Fatal(err)
			}

			if tc.blocked == "preferences" && !tc.retire {
				report := nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--diff")
				if !strings.Contains(report, "key: model") || !strings.Contains(report, "configuration source") {
					t.Fatalf("missing source was not identified on the affected key: %s", report)
				}
			}

			for _, check := range []bool{false, true} {
				args := []string{"status", "--manifest", manifest, "--json"}
				wantExit := 0
				if check {
					args = append(args, "--check", "--target", "codex")
					wantExit = 1
				}
				code, stdout, stderr := testkit.RunCapturedCLI(args...)
				if code != wantExit || stderr != "" {
					t.Fatalf("status exit %d: %s%s", code, stdout, stderr)
				}
				plan := clijson.DecodePlan(t, []byte(stdout))
				if *plan.CheckClean || len(plan.Actions) != 2 {
					t.Fatalf("expected a nonclean report covering both sources: %s", stdout)
				}

				want := map[string]string{"project": "noop", "preferences": "noop"}
				want[tc.blocked] = "error"
				for _, row := range plan.Actions {
					name := row.Resource.Name
					if row.Kind != want[name] || (name == tc.blocked && row.Reason != tc.reason) ||
						(name == "preferences" && !slices.Equal(row.KeyPath, []string{"model"})) {
						t.Fatalf("unexpected source check for %s: %s", name, stdout)
					}
					delete(want, name)
				}
			}
		})
	}
}

func TestStatusBlocksOnlyTheUnverifiedOwnershipChange(t *testing.T) {
	for _, tc := range []struct{ before, after string }{
		{"document", "keys"},
		{"keys", "document"},
	} {
		t.Run(tc.before+" to "+tc.after, func(t *testing.T) {
			root := t.TempDir()
			nativefixture.SetRecoveryEnvironment(t, root)
			workspace := filepath.Join(root, "workspace")
			manifest := filepath.Join(workspace, "daem.toml")
			lock := func(mode string) {
				t.Helper()
				testkit.WriteFile(t, workspace, "daem.toml", "version=1\ntargets=['codex','claude-code']\n"+
					"[[agent_config]]\nid='preferences'\ntargets=['codex']\npath='extension/preferences.toml'\nsource='prefs.toml'\nownership='"+mode+"'\n"+
					"[[agent_config]]\nid='other'\ntargets=['claude-code']\npath='prefs.json'\nsource='other.json'\nownership='keys'\n")
				nativefixture.RunLifecycleCommand(t, "lock", "--manifest", manifest)
			}
			testkit.WriteFile(t, workspace, "prefs.toml", "model='selected'\n")
			testkit.WriteFile(t, workspace, "other.json", "{\"theme\":\"blue\"}\n")
			lock(tc.before)
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", manifest, "--yes")
			lock(tc.after)
			if err := os.Remove(filepath.Join(workspace, "prefs.toml")); err != nil {
				t.Fatal(err)
			}

			nativefixture.RunLifecycleCommand(t, "status", "--check", "--manifest", manifest, "--target", "claude-code")
			out := nativefixture.RunLifecycleCommand(t, "status", "--manifest", manifest, "--json")
			report := clijson.DecodePlan(t, []byte(out))
			if *report.CheckClean || len(report.NativeNarrowings) != 0 || len(report.Actions) != 3 {
				t.Fatalf("source failure lost an ownership participant: %s", out)
			}
			var other, file, key bool
			for _, row := range report.Actions {
				if row.Resource.Name == "other" && row.Kind == "noop" {
					other = true
					continue
				}
				if row.Resource.Name != "preferences" || row.Kind != "error" || row.Reason != "missing_live_observation" {
					t.Fatalf("unexpected ownership change with unavailable source: %s", out)
				}
				file = file || len(row.KeyPath) == 0
				key = key || slices.Equal(row.KeyPath, []string{"model"})
			}
			if !other || !file || !key {
				t.Fatalf("missing independent result, whole file or key: %s", out)
			}
		})
	}
}

func TestApplyExplainsStaleAgentConfigSourceForSelectedManifest(t *testing.T) {
	root := t.TempDir()
	nativefixture.SetRecoveryEnvironment(t, root)
	defaultProject := filepath.Join(root, "default-project")
	selectedProject := filepath.Join(root, "selected project")
	const manifest = "daem.toml"
	const source = "local-prefs-source.toml"
	const changed = "model = 'private-updated-value'\n"
	testkit.WriteFile(t, defaultProject, manifest, "version = 1\ntargets = ['codex']\n")
	testkit.WriteFile(t, selectedProject, manifest, `version = 1
targets = ['codex']

[[agent_config]]
id = 'a-unchanged'
path = 'unchanged.toml'
source = 'unchanged-source.toml'

[[agent_config]]
id = 'z-preferences'
path = 'prefs.toml'
source = 'local-prefs-source.toml'
`)
	testkit.WriteFile(t, selectedProject, "unchanged-source.toml", "model = 'stable-value'\n")
	testkit.WriteFile(t, selectedProject, source, "model = 'private-original-value'\n")

	t.Chdir(defaultProject)
	selector := filepath.Join("..", filepath.Base(selectedProject), manifest)
	selectedArgs := func(args ...string) []string { return append(args, "--manifest", selector) }
	nativefixture.RunLifecycleCommand(t, "lock")
	nativefixture.RunLifecycleCommand(t, selectedArgs("lock")...)
	nativefixture.RunLifecycleCommand(t, selectedArgs("apply", "--yes")...)

	paths, err := daempaths.Resolve(selector)
	if err != nil {
		t.Fatal(err)
	}
	defaultPaths, err := daempaths.Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(selectedProject, ".codex", "prefs.toml")
	protected := []string{
		live, filepath.Join(selectedProject, ".codex", "unchanged.toml"),
		paths.LockfilePath, paths.StatefilePath, paths.OwnershipRegistryPath, paths.RecoveryDir,
		defaultPaths.LockfilePath,
	}
	testkit.WriteFile(t, selectedProject, source, changed)
	before := nativefixture.SnapshotRecoveryPaths(t, protected...)

	const cause = "the lockfile no longer matches agent-config/z-preferences"
	const explicitAdvice = "from the same directory and environment, run daem lock --dry-run with the same --manifest argument. If the changes are expected, run daem lock with that argument, then preview apply again."
	for _, mode := range []struct{ flag, prefix string }{
		{"--dry-run", "apply preview failed: "}, {"--yes", "apply failed: "},
	} {
		t.Run(mode.flag, func(t *testing.T) {
			message := mode.prefix + cause
			code, stdout, stderr := testkit.RunCapturedCLI(selectedArgs("apply", mode.flag)...)
			if code != 1 || stdout != "" || stderr != message+"\nnext: "+explicitAdvice+"\n" {
				t.Fatalf("want a path-neutral human refusal with relock guidance: %d\n%s%s", code, stdout, stderr)
			}

			code, stdout, stderr = testkit.RunCapturedCLI(selectedArgs("apply", mode.flag, "--json")...)
			if code != 1 || stderr != "" {
				t.Fatalf("want the common operation failure in JSON: %d\n%s%s", code, stdout, stderr)
			}
			failure := clijson.DecodeFailure(t, stdout, "apply", "operation")
			if failure.Error.Message != message || len(failure.Guidance) != 1 || failure.Guidance[0].Kind != "instruction" || failure.Guidance[0].Message != explicitAdvice {
				t.Fatalf("JSON did not preserve the human cause and advice: %+v", failure)
			}
			if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
				t.Fatal("refused apply changed a managed output, lock, State, Registry or journal")
			}
		})
	}

	t.Run("implicit manifest with verbose evidence", func(t *testing.T) {
		t.Chdir(selectedProject)
		code, stdout, stderr := testkit.RunCapturedCLI("apply", "--dry-run", "--verbose")
		const implicitAdvice = "from the same directory and environment, run daem lock --dry-run. If the changes are expected, run daem lock, then preview apply again."
		const evidence = `apply failure evidence: "native source differs from its locked intent"`
		want := "apply preview failed: " + cause + "\nnext: " + implicitAdvice + "\n" + evidence + "\n"
		if code != 1 || stdout != "" || stderr != want {
			t.Fatalf("want one implicit-manifest instruction followed by existing verbose evidence: %d\n%s%s", code, stdout, stderr)
		}
	})

	if err := os.Remove(filepath.Join(selectedProject, source)); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := testkit.RunCapturedCLI(selectedArgs("apply", "--dry-run")...)
	if code != 1 || stdout != "" || strings.Contains(stderr, cause) || strings.Contains(stderr, "daem lock --dry-run") {
		t.Fatalf("an unreadable source must not be diagnosed as a stale lock: %d\n%s%s", code, stdout, stderr)
	}
	testkit.WriteFile(t, selectedProject, source, changed)

	nativefixture.RunLifecycleCommand(t, selectedArgs("lock", "--dry-run")...)
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
		t.Fatal("refusal or lock preview changed protected files")
	}
	nativefixture.RunLifecycleCommand(t, selectedArgs("lock")...)
	nativefixture.RunLifecycleCommand(t, selectedArgs("apply", "--yes")...)
	nativefixture.RunLifecycleCommand(t, selectedArgs("status", "--check")...)
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, live), changed, true)
	if got := nativefixture.SnapshotRecoveryPaths(t, defaultPaths.LockfilePath); got[defaultPaths.LockfilePath] != before[defaultPaths.LockfilePath] {
		t.Fatal("the repair changed the default project's lockfile")
	}
	testkit.AssertNoRecoveryArtifacts(t, selectedProject)
}
