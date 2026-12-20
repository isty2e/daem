package cli_test

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	clipkg "github.com/isty2e/daem/internal/cli"
	daempaths "github.com/isty2e/daem/internal/paths"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestKeyUnitExchange(t *testing.T) {
	for _, tc := range []struct {
		scope, old, next, live string
	}{
		{"project", "tree=1", "tree.child=2", "tree=3"},
		{"global", "tree.child=1", "tree=2", ""},
		{"project", "tree.child=1", "tree=2", "tree=2"},
		{"global", "tree=1", "tree.child=2", "absent"},
	} {
		t.Run(tc.scope+"-"+tc.live, func(t *testing.T) {
			root, manifest := namedSourcePair(t, "preferences.toml")
			host := filepath.Join(root, ".codex")
			if tc.scope == "global" {
				host = os.Getenv("CODEX_HOME")
				content := strings.Replace(string(testkit.ReadFile(t, manifest)), "source='preferences.toml'", "scope='global'\nsource='"+filepath.Join(root, "preferences.toml")+"'", 1)
				testkit.WriteFile(t, root, "daem.toml", content)
			}
			testkit.WriteFile(t, root, "preferences.toml", tc.old+"\n")
			run := func(args ...string) string {
				return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
			}
			run("lock")
			run("apply", "--yes")
			live := filepath.Join(host, "config.toml")
			switch tc.live {
			case "absent":
				if err := os.Remove(live); err != nil {
					t.Fatal(err)
				}
			case "":
			default:
				testkit.WriteFile(t, host, "config.toml", tc.live+"\n")
			}

			testkit.WriteFile(t, root, "preferences.toml", tc.next+"\n")
			testkit.WriteFile(t, root, "guide.md", "changed\n")
			run("lock")
			paths, err := daempaths.Resolve(manifest)
			if err != nil {
				t.Fatal(err)
			}
			protected := []string{live, filepath.Join(root, "AGENTS.md"), paths.StatefilePath, paths.OwnershipRegistryPath, paths.RecoveryDir}
			before := nativefixture.SnapshotRecoveryPaths(t, protected...)
			report := run("status", "--json")
			keys := make(map[string]string)
			for _, row := range clijson.DecodePlan(t, []byte(report)).Actions {
				if len(row.KeyPath) > 0 {
					keys[strings.Join(row.KeyPath, "/")] = row.Reason
				}
			}
			if keys["tree"] != "destination_conflict" || keys["tree/child"] != "destination_conflict" {
				t.Fatalf("exchange: %v", keys)
			}
			exit := clipkg.RunWithOptions([]string{"apply", "--manifest", manifest}, clipkg.RunOptions{
				Context: t.Context(), Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
				StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
				ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
					t.Fatal("offered deferral or approval for an unsupported exchange")
					return "", io.EOF
				},
			})
			if exit != 1 {
				t.Fatalf("interactive exchange: exit %d", exit)
			}

			if code, out, errOut := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--ignore", "--yes"); code != 1 {
				t.Fatalf("exchange: %d %s%s", code, out, errOut)
			}
			if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
				t.Fatal("refused exchange changed files, management or recovery state")
			}
			run("apply", "--only", "instruction/project", "--yes")
			testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "changed\n")
		})
	}
}

func TestKeyExchangeSelectionAndSettlement(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	run := func(args ...string) string {
		t.Helper()
		return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
	}
	lock := func(content string) {
		t.Helper()
		testkit.WriteFile(t, root, "preferences.toml", content)
		run("lock")
	}
	lock("tree=1\n")
	run("apply", "--yes")
	lock("tree.child=2\nother=3\n")
	const config = "agent-config/preferences"
	preview := func(key string) string {
		t.Helper()
		code, out, errOut := testkit.RunCapturedCLI("apply", "--manifest", manifest, "--only", config, "--key", key, "--dry-run", "--json")
		if code != 1 {
			t.Fatalf("key %s: %d %s%s", key, code, out, errOut)
		}
		return out
	}
	clijson.DecodeFailure(t, preview("/tree"), "apply", "operation")
	plan := clijson.DecodePlan(t, []byte(preview("/tree/child")))
	if len(plan.Actions) != 1 || plan.Actions[0].Reason != "destination_conflict" {
		t.Fatalf("new key: %+v", plan.Actions)
	}
	run("apply", "--only", config, "--key", "/other", "--yes")
	lock("other=3\n")
	run("apply", "--only", config, "--yes")
	lock("tree.child=2\nother=3\n")
	run("apply", "--yes")
	run("status", "--check")

	// A local scalar now obstructs the managed child without changing its unit.
	testkit.WriteFile(t, root, ".codex/config.toml", "tree=7\nother=3\n")
	testkit.WriteFile(t, root, "guide.md", "updated\n")
	lock("tree.child=4\nother=3\n")
	result := clijson.DecodeApplyResult(t, []byte(run("apply", "--yes", "--ignore", "--json")))
	if len(result.DeferredOutputs) == 0 {
		t.Fatal("missing ordinary deferral")
	}
	testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "updated\n")
	testkit.AssertFileContent(t, filepath.Join(root, ".codex/config.toml"), "tree=7\nother=3\n")

	testkit.WriteFile(t, root, ".codex/config.toml", "other=3\n[tree]\nchild=2\n")
	lock("other=3\n")
	run("apply", "--yes")
	lock("tree=5\nother=3\n")
	plan = clijson.DecodePlan(t, []byte(run("status", "--json")))
	for _, row := range plan.Actions {
		if len(row.KeyPath) == 1 && row.KeyPath[0] == "tree" && row.Reason == "unmanaged_output_exists" {
			return
		}
	}
	t.Fatalf("empty table should remain unmanaged: %+v", plan.Actions)
}

func TestKeyDoesNotTransferBetweenDeclarations(t *testing.T) {
	root, manifest := namedSourcePair(t, "preferences.toml")
	run := func(args ...string) string {
		return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
	}
	run("apply", "--yes")
	before := string(testkit.ReadFile(t, manifest))
	testkit.WriteFile(t, root, "daem.toml", strings.Replace(before, "id='preferences'", "id='replacement'", 1))
	run("lock")
	plan := clijson.DecodePlan(t, []byte(run("status", "--json")))
	for _, row := range plan.Actions {
		if row.ResourceID == "agent-config/replacement" && row.Reason == "ownership_conflict" {
			return
		}
	}
	t.Fatalf("missing conflict with departing owner: %+v", plan.Actions)
}

func TestKeyMoveBetweenDocuments(t *testing.T) {
	for _, dest := range []string{"a.toml", "z.toml"} {
		t.Run(dest, func(t *testing.T) {
			root, manifest := namedSourcePair(t, "preferences.toml")
			run := func(args ...string) string {
				return nativefixture.RunLifecycleCommand(t, append(args, "--manifest", manifest)...)
			}
			run("apply", "--yes")
			old := filepath.Join(root, ".codex", "config.toml")
			before := string(testkit.ReadFile(t, old))
			testkit.WriteFile(t, root, "daem.toml", strings.Replace(string(testkit.ReadFile(t, manifest)), "config.toml", dest, 1))
			testkit.WriteFile(t, root, "preferences.toml", "model='independent'\nsibling=1\n")
			testkit.WriteFile(t, root, "guide.md", "changed\n")
			run("lock")
			check := func(prior, requested, sibling string) {
				t.Helper()
				report := run("status", "--json")
				reasons := make(map[string]string)
				for _, row := range clijson.DecodePlan(t, []byte(report)).Actions {
					if len(row.KeyPath) > 0 {
						reasons[filepath.Base(row.Destination)+"/"+row.KeyPath[0]] = row.Reason
					} else if row.Kind == "error" {
						t.Fatalf("independent instruction blocked: %+v", row)
					}
				}
				if reasons["config.toml/model"] != prior || reasons[dest+"/model"] != requested || reasons[dest+"/sibling"] != sibling {
					t.Fatalf("move: %v", reasons)
				}
			}
			check("destination_conflict", "destination_conflict", "aggregate_sibling_blocked")
			human := run("status", "--diff")
			if !strings.Contains(human, dest) || !strings.Contains(human, "config.toml") || strings.Count(human, "installed baseline: not recorded") != 2 {
				t.Fatalf("missing endpoint: %s", human)
			}
			for _, mode := range []string{"--dry-run", "--yes"} {
				code, out, errOut := testkit.RunCapturedCLI("apply", "--manifest", manifest, mode, "--ignore", "--json")
				if code != 1 {
					t.Fatalf("move: %d %s%s", code, out, errOut)
				}
				clijson.FailureText(t, out, errOut, "apply", "operation", true)
			}
			testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), "model='selected'\n")
			testkit.AssertFileContent(t, old, before)
			testkit.AssertPathMissing(t, filepath.Join(root, ".codex", dest))
			testkit.WriteFile(t, root, "preferences.toml", "model='changed'\nsibling=1\n")
			check("aggregate_lock_blocked", "stale_lock", "aggregate_lock_blocked")
			if err := os.Remove(filepath.Join(root, "preferences.toml")); err != nil {
				t.Fatal(err)
			}
			check("missing_live_observation", "missing_live_observation", "missing_live_observation")
		})
	}
}
