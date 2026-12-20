//go:build darwin || linux

package cli_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	clipkg "github.com/isty2e/daem/internal/cli"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
	"github.com/isty2e/daem/test/ownershiptest"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

type nativeDocumentTransitionFixture struct {
	nativefixture.RecoveryFixture
	workspace, source, declaration, original, retained, changed, released string
	syntax                                                                configdocument.Syntax
}

func newNativeDocumentTransitionFixture(t *testing.T, selected target.Target, scope target.Scope) nativeDocumentTransitionFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.SetRecoveryEnvironment(t, root)
	f := nativeDocumentTransitionFixture{workspace: filepath.Join(root, "workspace"), syntax: configdocument.TOML, original: "# original whole file\nfoo = 1\n# released value\nbar = 2", retained: "foo=1\n", changed: "foo=3\nnew=4\n", released: "bar=2\n"}
	name := "prefs.toml"
	hostRoot := filepath.Join(f.workspace, ".codex")
	if scope == target.ScopeGlobal {
		hostRoot = os.Getenv("CODEX_HOME")
	}
	if selected == target.TargetPi {
		name = "prefs.jsonc"
		hostRoot = filepath.Join(f.workspace, ".pi")
		if scope == target.ScopeGlobal {
			hostRoot = os.Getenv("PI_CODING_AGENT_DIR")
		}
		f.syntax = configdocument.JSONC
		f.original = "{\n  // original whole file\n  \"foo\": 1,\n  // released value\n  \"bar\": 2,\n}\n"
		f.retained, f.changed, f.released = `{"foo":1}`, `{"foo":3,"new":4}`, `{"bar":2}`
	}
	f.Manifest = filepath.Join(f.workspace, "daem.toml")
	f.Destination = filepath.Join(hostRoot, name)
	f.source = filepath.Join(f.workspace, "source"+filepath.Ext(name))
	f.Paths, err = daempaths.Resolve(f.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	f.declaration = fmt.Sprintf("version=1\ntargets=[%q]\n[[agent_config]]\nid='prefs'\ntargets=[%q]\nscope=%q\npath=%q\nsource=%q\nownership=", selected, selected, scope, name, f.source)
	testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.original)
	f.writeMode(t, "document")
	return f
}

func (f nativeDocumentTransitionFixture) writeMode(t *testing.T, mode string) {
	t.Helper()
	testkit.WriteFile(t, f.workspace, "daem.toml", f.declaration+fmt.Sprintf("%q\n", mode))
}

func (f nativeDocumentTransitionFixture) applyWhole(t *testing.T) {
	t.Helper()
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes", "--json")
	testkit.AssertFileContent(t, f.Destination, f.original)
	snapshot, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
	if err != nil || len(snapshot.ManagedPaths()) != 1 {
		t.Fatal("real whole producer did not persist its native baseline", err)
	}
	declaration, err := declarationmanifest.Decode(testkit.ReadFile(t, f.Manifest))
	if err != nil {
		t.Fatal(err)
	}
	config := declaration.AgentConfigs()[0]
	expected, err := aggregate.AgentConfigDocumentSubject(config.ID(), config.Target(), config.Scope())
	if err != nil || snapshot.ManagedPaths()[0].Subject() != expected || snapshot.ManagedPaths()[0].ContentHash() != artifact.HashFileContent([]byte(f.original)) {
		t.Fatal("real producer lost canonical placement identity or actual hash", err)
	}
	nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
}

func (f nativeDocumentTransitionFixture) narrow(t *testing.T, fragment string) {
	t.Helper()
	f.writeMode(t, "keys")
	testkit.WriteFile(t, f.workspace, filepath.Base(f.source), fragment)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
}

func TestNativeDocumentRealProducerThenKeyNarrowing(t *testing.T) {
	// Each transition variant keeps both grammars and claim scopes.
	// Recovery cases below cover the crossed root placements.
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		scope := target.ScopeProject
		if selected == target.TargetPi {
			scope = target.ScopeGlobal
		}

		t.Run(string(selected)+"/"+string(scope), func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, selected, scope)
			f.applyWhole(t)
			f.narrow(t, f.changed)
			preview := clijson.DecodePlan(t, []byte(nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--dry-run", "--json")))
			if preview.ActionCount != 0 || len(preview.NativeNarrowings) != 1 || preview.NativeNarrowings[0].DesiredKeyCount != 2 || !preview.NativeNarrowings[0].ValuesOmitted {
				t.Fatalf("narrowing preview lost its public action: %+v", preview)
			}
			applied := clijson.DecodeApplyResult(t, []byte(nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes", "--json")))
			if applied.ActionCount != 1 || len(applied.NativeNarrowings) != 1 || applied.NativeNarrowings[0] != preview.NativeNarrowings[0] {
				t.Fatalf("ownership narrowing was not reported as its actual action: %+v", applied)
			}
			content := testkit.ReadFile(t, f.Destination)
			nativefixture.RequireSharedValues(t, f.syntax, content, f.changed, true)
			nativefixture.RequireSharedValues(t, f.syntax, content, f.released, true)
			snapshot, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
			if err != nil || len(snapshot.ManagedPaths()) != 0 || len(snapshot.ManagedAggregates()) != 2 {
				t.Fatal("narrowing lost key state or retained whole ownership", err)
			}
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			if !bytes.Equal(content, testkit.ReadFile(t, f.Destination)) {
				t.Fatal("repeat apply rewrote narrowed content")
			}
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeDocumentNarrowingInteractiveConfirmation(t *testing.T) {
	for _, test := range []struct {
		name              string
		selection         string
		keyCount          int
		approveAndReapply bool
	}{
		{name: "changed-values", selection: `{"foo":3,"new":4}`, keyCount: 2, approveAndReapply: true},
		{name: "matching-keys", selection: `{"foo":1}`, keyCount: 1},
		{name: "empty-selection", selection: `{}`, keyCount: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetPi, target.ScopeProject)
			f.applyWhole(t)
			f.narrow(t, test.selection)

			preview := clijson.DecodePlan(t, []byte(nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--dry-run", "--json")))
			if preview.HasErrors || len(preview.NativeNarrowings) != 1 || preview.NativeNarrowings[0].DesiredKeyCount != test.keyCount {
				t.Fatalf("expected an admitted narrowing with %d keys: %+v", test.keyCount, preview)
			}
			companionRows := len(preview.Actions) + len(preview.DelegateActions) + len(preview.RelationActions) +
				len(preview.RelationOrders) + len(preview.CarrierAdoptions) + len(preview.CarrierAbsences)
			if companionRows != 0 {
				t.Fatalf("expected no companion action supplying confirmation: %+v", preview)
			}

			before := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
			atConfirmation := func(disclosure string) {
				if !strings.Contains(disclosure, preview.NativeNarrowings[0].Destination) || !strings.Contains(disclosure, "document -> keys") {
					t.Fatalf("ownership transition not disclosed before confirmation: %s", disclosure)
				}
				if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
					t.Fatal("narrowing changed the document or durable evidence before confirmation")
				}
			}
			runApply := func(answer string, onRead func(string)) (exit, reads int, diagnostic string) {
				var stdout, stderr bytes.Buffer
				exit = clipkg.RunWithOptions([]string{"apply", "--manifest", f.Manifest}, clipkg.RunOptions{
					Context: t.Context(), Stdin: strings.NewReader(answer + "\n"), Stdout: &stdout, Stderr: &stderr,
					StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
					ReadConfirmationLine: func(_ context.Context, input io.Reader, _ int) (string, error) {
						reads++
						if onRead != nil {
							onRead(stdout.String())
						}
						return bufio.NewReader(input).ReadString('\n')
					},
				})
				return exit, reads, stderr.String()
			}

			if exit, reads, stderr := runApply("no", atConfirmation); exit != 1 || reads != 1 || !strings.Contains(stderr, "apply canceled") {
				t.Fatalf("declining narrowing: exit=%d, confirmation reads=%d, stderr=%s", exit, reads, stderr)
			}
			if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
				t.Fatal("declining narrowing changed the document or durable evidence")
			}

			if !test.approveAndReapply {
				return
			}
			if exit, reads, stderr := runApply("yes", nil); exit != 0 || reads != 1 {
				t.Fatalf("approving narrowing: exit=%d, confirmation reads=%d, stderr=%s", exit, reads, stderr)
			}
			content := testkit.ReadFile(t, f.Destination)
			nativefixture.RequireSharedValues(t, f.syntax, content, test.selection, true)
			nativefixture.RequireSharedValues(t, f.syntax, content, f.released, true)
			snapshot, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
			if err != nil || len(snapshot.ManagedPaths()) != 0 || len(snapshot.ManagedAggregates()) != test.keyCount {
				t.Fatal("confirmed narrowing did not replace whole ownership with key records", err)
			}

			settled := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
			if exit, reads, stderr := runApply("no", nil); exit != 0 || reads != 0 {
				t.Fatalf("repeating settled apply: exit=%d, confirmation reads=%d, stderr=%s", exit, reads, stderr)
			}
			if !reflect.DeepEqual(settled, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
				t.Fatal("repeating settled apply changed the document or durable evidence")
			}
		})
	}
}

func TestNativeDocumentPreparedWholePipeline(t *testing.T) {
	t.Run("removal", func(t *testing.T) {
		f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
		f.applyWhole(t)
		testkit.WriteFile(t, f.workspace, "daem.toml", "version=1\ntargets=['codex']\n")
		nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
		prepared, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: f.Manifest})
		if err != nil {
			t.Fatal(err)
		}
		defer prepared.Close()
		result, err := applyworkflow.ExecuteWithOptions(t.Context(), prepared, applyworkflow.ExecuteOptions{})
		if err != nil {
			t.Fatalf("execute whole removal: %v; result=%+v", err, result)
		}
		testkit.AssertPathMissing(t, f.Destination)
	})
	f := newNativeDocumentTransitionFixture(t, target.TargetPi, target.ScopeProject)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	prepared, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: f.Manifest})
	if err != nil {
		t.Fatal("prepare whole", err)
	}
	defer prepared.Close()
	result, err := applyworkflow.ExecuteWithOptions(t.Context(), prepared, applyworkflow.ExecuteOptions{})
	if err != nil {
		t.Fatalf("execute whole: %v; started=%t", err, result.ExecutionAttempted)
	}
	testkit.AssertFileContent(t, f.Destination, f.original)
	f.narrow(t, f.changed)
	narrowing, err := applyworkflow.PlanWrite(t.Context(), applyworkflow.CommandInput{ManifestPath: f.Manifest})
	if err != nil {
		t.Fatal("prepare narrowing", err)
	}
	defer narrowing.Close()
	result, err = applyworkflow.ExecuteWithOptions(t.Context(), narrowing, applyworkflow.ExecuteOptions{})
	if err != nil {
		t.Fatalf("execute narrowing: %v; started=%t", err, result.ExecutionAttempted)
	}
}

func TestNativeDocumentNarrowingRecoveryUsesRealWholeBaseline(t *testing.T) {
	// Each phase covers both formats and scopes. The command-prefix test crosses all placements.
	for _, test := range []struct {
		target   target.Target
		scope    target.Scope
		boundary string
	}{
		{target.TargetCodex, target.ScopeGlobal, "host"},
		{target.TargetPi, target.ScopeProject, "host"},
		{target.TargetCodex, target.ScopeProject, "state"},
		{target.TargetPi, target.ScopeGlobal, "state"},
	} {
		t.Run(fmt.Sprintf("%s/%s/%s", test.target, test.scope, test.boundary), func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, test.target, test.scope)
			f.original, f.changed = "[prefs]", "[prefs]\nfoo=3\n[new]\nvalue=4\n"
			if test.target == target.TargetPi {
				f.original, f.changed = `{"prefs":{}}`, `{"prefs":{"foo":3},"new":{"value":4}}`
			}
			testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.original)
			f.applyWhole(t)
			before := testkit.ReadFile(t, f.Paths.StatefilePath)
			f.narrow(t, f.changed)

			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, test.boundary, "apply", "--yes")
			if code != nativefixture.RecoveryExit {
				t.Fatalf("real narrowing did not reach %s publication: %d %s %s", test.boundary, code, stdout, stderr)
			}
			current := testkit.ReadFile(t, f.Destination)
			nativefixture.RequireSharedValues(t, f.syntax, current, f.changed, true)
			info, err := os.Stat(f.Destination)
			if err != nil {
				t.Fatal(err)
			}
			const editedMode = 0o640
			if test.boundary == "host" {
				if err := os.Chmod(f.Destination, editedMode); err != nil {
					t.Fatal(err)
				}
			}

			nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--dry-run")
			nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
			if test.boundary == "host" {
				testkit.AssertFileContent(t, f.Destination, f.original)
				nativefixture.RequireSharedMode(t, f.Destination, editedMode)
				if !bytes.Equal(before, testkit.ReadFile(t, f.Paths.StatefilePath)) {
					t.Fatal("rollback changed the actual persisted whole baseline")
				}

				f.writeMode(t, "document")
				testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.original)
				nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
				nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
				f.narrow(t, f.changed)
			} else {
				after, err := os.Stat(f.Destination)
				if err != nil || !os.SameFile(info, after) || !bytes.Equal(current, testkit.ReadFile(t, f.Destination)) {
					t.Fatal("finalization replayed host publication", err)
				}
				snapshot, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
				if err != nil || len(snapshot.ManagedPaths()) != 0 || len(snapshot.ManagedAggregates()) != 2 {
					t.Fatal("finalization lost the committed key ownership", err)
				}
			}

			settled := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
			nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", "recover", "--yes")
			if !reflect.DeepEqual(settled, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
				t.Fatal("repeat recovery changed a settled operation")
			}
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeDocumentNarrowingReleasedEditsAndThirdValues(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		for _, third := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/third=%t", selected, third), func(t *testing.T) {
				f := newNativeDocumentTransitionFixture(t, selected, target.ScopeGlobal)
				f.applyWhole(t)
				f.narrow(t, f.changed)
				code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "host", "apply", "--yes")
				if code != nativefixture.RecoveryExit {
					t.Fatalf("no real interruption: %d %s %s", code, stdout, stderr)
				}
				values := map[string]int{"foo": 3, "bar": 9, "new": 4}
				if third {
					values["foo"] = 99
				}
				content := []byte(fmt.Sprintf("# external released edit\nfoo=%d\nbar=9\nnew=4\n", values["foo"]))
				if selected == target.TargetPi {
					content, _ = json.Marshal(values)
					content = append([]byte("// external released edit\n"), content...)
				}
				if err := os.WriteFile(f.Destination, content, 0o600); err != nil {
					t.Fatal(err)
				}
				if third {
					before := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
					for _, args := range [][]string{{"recover", "--dry-run"}, {"recover", "--yes"}} {
						code, _, _ := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", args...)
						if code == 0 {
							t.Fatal("third retained value was accepted")
						}
					}
					if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
						t.Fatal("refused recovery changed durable evidence")
					}
					return
				}
				nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
				restored := testkit.ReadFile(t, f.Destination)
				nativefixture.RequireSharedValues(t, f.syntax, restored, f.retained, true)
				nativefixture.RequireSharedValues(t, f.syntax, restored, map[bool]string{true: `{"bar":9}`, false: "bar=9\n"}[selected == target.TargetPi], true)
				if !bytes.Contains(restored, []byte("external released edit")) {
					t.Fatal("released comment was overwritten")
				}
				settled := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
				nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", "recover", "--yes")
				if !reflect.DeepEqual(settled, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
					t.Fatal("repeat recovery changed settled released edits")
				}
			})
		}
	}
}

func TestNativeDocumentNarrowingNoNewCustody(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		scope := target.ScopeProject
		if selected == target.TargetPi {
			scope = target.ScopeGlobal
		}

		for _, variant := range []string{"matching-retained", "capture-required", "empty-release"} {
			t.Run(fmt.Sprintf("%s/%s/%s", selected, scope, variant), func(t *testing.T) {
				f := newNativeDocumentTransitionFixture(t, selected, scope)
				f.applyWhole(t)
				external := strings.Replace(f.original, "bar = 2", "bar = 9", 1)
				if selected == target.TargetPi {
					external = strings.Replace(f.original, `"bar": 2`, `"bar": 9`, 1)
				}
				if err := os.WriteFile(f.Destination, []byte(external), 0o600); err != nil {
					t.Fatal(err)
				}
				desired := f.retained
				if variant == "capture-required" {
					desired = f.changed
				}
				if variant == "empty-release" {
					desired = ""
					if selected == target.TargetPi {
						desired = `{}`
					}
				}
				f.narrow(t, desired)
				if variant == "capture-required" {
					before := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
					code, _, _ := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", "apply", "--yes")
					if code == 0 || !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
						t.Fatal("capture-required narrowing modified host or ownership")
					}
					f.narrow(t, f.retained)
				}
				nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
				testkit.AssertFileContent(t, f.Destination, external)
				snapshot, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
				count := 1
				if variant == "empty-release" {
					count = 0
				}
				if err != nil || len(snapshot.ManagedPaths()) != 0 || len(snapshot.ManagedAggregates()) != count {
					t.Fatal("scope release lost its exact state partition", err)
				}
				nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
				nativefixture.RunLifecycleCommand(t, "list", "outputs", "--manifest", f.Manifest, "--json")
				testkit.AssertNoRecoveryArtifacts(t, f.workspace)
			})
		}
	}
}

func TestNativeDocumentWholeUpdateAndRemoval(t *testing.T) {
	selected := target.TargetCodex
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(selected)+"/"+string(scope), func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, selected, scope)
			f.applyWhole(t)
			updated := f.original + "\n# changed whole source\n"
			testkit.WriteFile(t, f.workspace, filepath.Base(f.source), updated)
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			testkit.AssertFileContent(t, f.Destination, updated)
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
			nativefixture.RunLifecycleCommand(t, "list", "outputs", "--manifest", f.Manifest, "--json")
			testkit.WriteFile(t, f.workspace, "daem.toml", fmt.Sprintf("version=1\ntargets=[%q]\n", selected))
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			testkit.AssertPathMissing(t, f.Destination)
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
		})
	}
}

func TestNativeDocumentNarrowingReturnedErrors(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		for _, boundary := range []string{"return-error", "cancel", "return-state-error"} {
			t.Run(string(selected)+"/"+boundary, func(t *testing.T) {
				f := newNativeDocumentTransitionFixture(t, selected, target.ScopeGlobal)
				f.original, f.changed = "[prefs]", "[prefs]\nfoo=3\n[new]\nvalue=4\n"
				if selected == target.TargetPi {
					f.original, f.changed = `{"prefs":{}}`, `{"prefs":{"foo":3},"new":{"value":4}}`
				}
				testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.original)
				f.applyWhole(t)
				before := testkit.ReadFile(t, f.Paths.StatefilePath)
				f.narrow(t, f.changed)
				code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, boundary, "apply", "--yes")
				if code == 0 || code == nativefixture.RecoveryExit {
					t.Fatalf("expected returned failure: %d %s %s", code, stdout, stderr)
				}

				afterState := boundary == "return-state-error"
				hostPublished := strings.Contains(stderr, nativefixture.RecoveryReceipt(f.Destination))
				statePublished := strings.Contains(stderr, nativefixture.RecoveryReceipt(f.Paths.StatefilePath))
				if !hostPublished || statePublished != afterState {
					t.Fatalf("%s: confirmed host=%t state=%t, want host=true state=%t: %s", boundary, hostPublished, statePublished, afterState, stderr)
				}

				if afterState {
					nativefixture.RequireSharedValues(t, f.syntax, testkit.ReadFile(t, f.Destination), f.changed, true)
					nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
				} else {
					testkit.AssertFileContent(t, f.Destination, f.original)
					if !bytes.Equal(before, testkit.ReadFile(t, f.Paths.StatefilePath)) {
						t.Fatal("compensation changed the actual whole baseline")
					}
				}
				testkit.AssertNoRecoveryArtifacts(t, f.workspace)
			})
		}
	}
}

func TestWholeDocumentUpdateRecoveryPreservesUserPermissions(t *testing.T) {
	for _, initial := range []os.FileMode{0o600, 0o740} {
		t.Run(fmt.Sprintf("%04o", initial), func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
			f.applyWhole(t)
			if err := os.Chmod(f.Destination, initial); err != nil {
				t.Fatal(err)
			}
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check")
			testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.changed)
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			code, out, diagnostic := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "host", "apply", "--yes")
			if code != nativefixture.RecoveryExit {
				t.Fatalf("did not reach host publication: %d %s %s", code, out, diagnostic)
			}
			journals, err := filepath.Glob(filepath.Join(f.Paths.RecoveryDir, "*", "journal.json"))
			if err != nil || len(journals) != 1 {
				t.Fatalf("expected one interrupted journal: %v, %v", journals, err)
			}
			var header struct{ Version int }
			if err := json.Unmarshal(testkit.ReadFile(t, journals[0]), &header); err != nil {
				t.Fatal(err)
			}
			wantVersion := 17
			if initial != 0o600 {
				wantVersion = 22
			}
			if header.Version != wantVersion {
				t.Fatalf("journal format %d for existing mode %04o; want %d", header.Version, initial, wantVersion)
			}
			testkit.AssertFileContent(t, f.Destination, f.changed)
			if info, err := os.Stat(f.Destination); err != nil || info.Mode().Perm() != initial {
				t.Fatalf("update changed the live permissions: %v, %v", info, err)
			}

			recoverAfterPreview := func(change func()) error {
				t.Helper()
				plan, err := recoverworkflow.Plan(t.Context(), recoverworkflow.PlanInput{ManifestPath: f.Manifest})
				if err != nil {
					t.Fatal(err)
				}
				defer plan.Close()
				change()
				_, err = recoverworkflow.Execute(t.Context(), plan, recoverworkflow.ExecuteOptions{})
				return err
			}
			if err := recoverAfterPreview(func() {
				if err := os.WriteFile(f.Destination, []byte("# user edit\n"), initial); err != nil {
					t.Fatal(err)
				}
			}); err == nil {
				t.Fatal("recovery accepted bytes edited after preview")
			}
			testkit.AssertFileContent(t, f.Destination, "# user edit\n")
			if err := os.WriteFile(f.Destination, []byte(f.changed), initial); err != nil {
				t.Fatal(err)
			}
			if err := recoverAfterPreview(func() {
				replacement := f.Destination + ".replacement"
				if err := os.WriteFile(replacement, []byte(f.changed), initial); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(replacement, f.Destination); err != nil {
					t.Fatal(err)
				}
			}); err == nil {
				t.Fatal("recovery accepted a different file with identical bytes after preview")
			}
			nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--dry-run")
			testkit.AssertFileContent(t, f.Destination, f.changed)
			if err := recoverAfterPreview(func() {
				if err := os.Chmod(f.Destination, 0o444); err != nil {
					t.Fatal(err)
				}
			}); err != nil {
				t.Fatalf("recovery refused a permission-only change after preview: %v", err)
			}
			testkit.AssertFileContent(t, f.Destination, f.original)
			if info, err := os.Stat(f.Destination); err != nil || info.Mode().Perm() != 0o444 {
				t.Fatalf("rollback lost current permissions: %v, %v", info, err)
			}
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check")
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeDocumentWholeRecovery(t *testing.T) {
	selected := target.TargetCodex
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		for _, remove := range []bool{false, true} {
			for _, boundary := range []string{"host", "state"} {
				t.Run(fmt.Sprintf("%s/%s/remove=%t/%s", selected, scope, remove, boundary), func(t *testing.T) {
					f := newNativeDocumentTransitionFixture(t, selected, scope)
					checkpoint := boundary
					var beforeState []byte
					if remove {
						f.applyWhole(t)
						if err := os.Chmod(f.Destination, 0o744); err != nil {
							t.Fatal(err)
						}
						beforeState = testkit.ReadFile(t, f.Paths.StatefilePath)
						testkit.WriteFile(t, f.workspace, "daem.toml", fmt.Sprintf("version=1\ntargets=[%q]\n", selected))
						nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
						if boundary == "host" {
							checkpoint = "host-removal"
						}
					} else {
						nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
					}
					code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, checkpoint, "apply", "--yes")
					if code != nativefixture.RecoveryExit {
						t.Fatalf("whole command did not reach actual publication: %d %s %s", code, stdout, stderr)
					}
					published, publishErr := os.Stat(f.Destination)
					if remove && !errors.Is(publishErr, os.ErrNotExist) || !remove && publishErr != nil {
						t.Fatal("wrong published whole image", publishErr)
					}
					nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--dry-run")
					nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
					if boundary == "host" {
						if remove {
							testkit.AssertFileContent(t, f.Destination, f.original)
							if info, err := os.Stat(f.Destination); err != nil || info.Mode().Perm() != 0o744 {
								t.Fatalf("recreated document lost its before mode: %v, %v", info, err)
							}
							if !bytes.Equal(beforeState, testkit.ReadFile(t, f.Paths.StatefilePath)) {
								t.Fatal("whole removal rollback changed its persisted baseline")
							}
						} else {
							testkit.AssertPathMissing(t, f.Destination)
						}
					} else {
						if remove {
							testkit.AssertPathMissing(t, f.Destination)
						} else {
							after, err := os.Stat(f.Destination)
							if err != nil || !os.SameFile(published, after) {
								t.Fatal("whole finalization replayed publication", err)
							}
							testkit.AssertFileContent(t, f.Destination, f.original)
						}
					}
					nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
					nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
					testkit.AssertNoRecoveryArtifacts(t, f.workspace)
				})
			}
		}
	}
}

func TestNativeDocumentRollbackLeavesDisjointPermissionProtection(t *testing.T) {
	f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "host", "apply", "--yes")
	if code != nativefixture.RecoveryExit {
		t.Fatalf("native Apply did not reach host publication: %d %s %s", code, stdout, stderr)
	}
	testkit.AssertFileContent(t, f.Destination, f.original)
	safety := ownershiptest.ArmPermissionRecovery(t, f.Paths, ".pi/settings.json")

	nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--dry-run")
	nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
	testkit.AssertPathMissing(t, f.Destination)
	testkit.AssertNoRecoveryArtifacts(t, f.workspace)
	if rows, err := safety.Store.LoadPendingProtections(t.Context()); err != nil || len(rows) != 1 || !rows[0].Equal(safety.Protection) {
		t.Fatal("native rollback did not preserve the other document's protection", err)
	}
	if info, err := os.Stat(safety.Documents[0]); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatal("native rollback changed protected file permissions", err)
	}
}

func TestNativeAbsentWholeRetirementRecovery(t *testing.T) {
	for _, boundary := range []string{"before-state", "state"} {
		t.Run(boundary, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeGlobal)
			f.applyWhole(t)
			if err := os.Remove(f.Destination); err != nil {
				t.Fatal(err)
			}
			testkit.WriteFile(t, f.workspace, "daem.toml", "version=1\ntargets=['codex']\n")
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			before := nativefixture.SnapshotRecoveryPaths(t, f.Destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath)
			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, boundary, "apply", "--yes")
			if code != nativefixture.RecoveryExit {
				t.Fatalf("could not interrupt retirement at %s: %d %s %s", boundary, code, stdout, stderr)
			}
			testkit.AssertPathMissing(t, f.Destination)
			if boundary == "state" {
				nativefixture.RequireRecoveryDryRun(t, f.RecoveryFixture, "needs_finalize")
				testkit.WriteFile(t, filepath.Dir(f.Destination), filepath.Base(f.Destination), "new setting from the agent\n")
				evidence := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
				code, stdout, stderr := testkit.RunCapturedCLI("recover", "--manifest", f.Manifest, "--yes")
				if code == 0 || !reflect.DeepEqual(evidence, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
					t.Fatalf("recovery did not preserve the reappearing file and pending records: %d %s %s", code, stdout, stderr)
				}
				if err := os.Remove(f.Destination); err != nil {
					t.Fatal(err)
				}
			} else {
				nativefixture.RequireRecoveryDryRun(t, f.RecoveryFixture, "clean_before")
			}

			nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
			testkit.AssertPathMissing(t, f.Destination)
			if boundary == "before-state" {
				if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, f.Destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath)) {
					t.Fatal("recovery changed unchanged Before state or ownership")
				}
				nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			}
			nativefixture.RequireLifecycleMetadataForScope(t, f.Manifest, false, target.ScopeGlobal)
			nativefixture.RequireLifecycleClean(t, nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json"))
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func (f nativeDocumentTransitionFixture) moveWhole(t *testing.T, selected target.Target, scope target.Scope, path string) {
	t.Helper()
	testkit.WriteFile(t, f.workspace, "daem.toml", fmt.Sprintf(`version=1
targets=[%q]
[[agent_config]]
id='prefs'
scope=%q
path=%q
source=%q
ownership='document'
`, selected, scope, path, f.source))
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
}

func TestNativeMissingWholeMovesToSelectedPlacement(t *testing.T) {
	for _, move := range []struct {
		name     string
		selected target.Target
		scope    target.Scope
		path     string
	}{
		{name: "path", selected: target.TargetCodex, scope: target.ScopeProject, path: "sub/prefs.toml"},
		{name: "scope", selected: target.TargetCodex, scope: target.ScopeGlobal, path: "prefs.toml"},
		{name: "agent", selected: target.TargetClaudeCode, scope: target.ScopeProject, path: "prefs.toml"},
	} {
		t.Run(move.name, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
			f.applyWhole(t)
			if err := os.Remove(f.Destination); err != nil {
				t.Fatal(err)
			}
			oldDirectory := filepath.Dir(f.Destination)
			if move.scope == target.ScopeGlobal {
				if err := os.Remove(oldDirectory); err != nil {
					t.Fatal(err)
				}
			}
			f.moveWhole(t, move.selected, move.scope, move.path)
			directory := oldDirectory
			if move.scope == target.ScopeGlobal {
				directory = os.Getenv("CODEX_HOME")
			} else if move.selected == target.TargetClaudeCode {
				directory = filepath.Join(f.workspace, ".claude")
			}
			destination := filepath.Join(directory, filepath.FromSlash(move.path))
			protected := []string{f.Destination, destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath, f.Paths.RecoveryDir}
			before := nativefixture.SnapshotRecoveryPaths(t, protected...)
			if move.selected != target.TargetCodex {
				code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", f.Manifest, "--yes", "--verbose", "--target", "codex")
				if code != 1 || !strings.Contains(stdout+stderr, "reason=missing_output") {
					t.Fatalf("selecting only the old agent should not retire its management: %d\n%s%s", code, stdout, stderr)
				}
				if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
					t.Fatal("selecting only the old agent changed files or management records")
				}
			}

			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--dry-run", "--diff")
			if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
				t.Fatal("preview changed files or management records")
			}
			applied := nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			if move.selected == target.TargetCodex {
				want := fmt.Sprintf("agent-config/prefs  codex (%s)\n    output: created at new location\n    previous record: retired (output already absent)", move.scope)
				if !strings.Contains(applied, want) {
					t.Fatalf("completed move hid creation or previous record retirement:\n%s", applied)
				}
				if move.scope == target.ScopeGlobal && !strings.Contains(applied, "previous location: codex (project)") {
					t.Fatalf("completed move hid the scope of the retired record:\n%s", applied)
				}
			}
			testkit.AssertPathMissing(t, f.Destination)
			if move.scope == target.ScopeGlobal {
				testkit.AssertPathMissing(t, oldDirectory)
			}
			testkit.AssertFileContent(t, destination, f.original)
			nativefixture.RequireSharedMode(t, destination, 0o600)
			state, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
			if err != nil || len(state.ManagedPaths()) != 1 {
				t.Fatal("move did not record exactly one destination", err)
			}
			nativefixture.RequireLifecycleMetadataForScope(t, f.Manifest, true, move.scope)
			nativefixture.RequireLifecycleClean(t, nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json"))
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeAbsentWholeMoveRecovery(t *testing.T) {
	for _, boundary := range []string{"host", "state"} {
		t.Run(boundary, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeGlobal)
			f.applyWhole(t)
			if err := os.Remove(f.Destination); err != nil {
				t.Fatal(err)
			}
			f.moveWhole(t, target.TargetCodex, target.ScopeProject, "prefs.toml")
			destination := filepath.Join(f.workspace, ".codex", "prefs.toml")
			recovery := f.RecoveryFixture
			recovery.Destination = destination
			before := nativefixture.SnapshotRecoveryPaths(t, f.Destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath)

			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, recovery, boundary, "apply", "--yes")
			if code != nativefixture.RecoveryExit {
				t.Fatalf("did not interrupt the move at %s: %d %s %s", boundary, code, stdout, stderr)
			}
			testkit.AssertFileContent(t, destination, f.original)
			testkit.AssertPathMissing(t, f.Destination)
			if boundary == "host" {
				testkit.WriteFile(t, filepath.Dir(f.Destination), filepath.Base(f.Destination), f.original)
				protected := []string{f.Destination, destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath, f.Paths.RecoveryDir}
				interrupted := nativefixture.SnapshotRecoveryPaths(t, protected...)
				code, stdout, stderr := testkit.RunCapturedCLI("recover", "--manifest", f.Manifest, "--yes")
				if code != 1 || !reflect.DeepEqual(interrupted, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
					t.Fatalf("recovery did not preserve the reappearing old file: %d\n%s%s", code, stdout, stderr)
				}
				if err := os.Remove(f.Destination); err != nil {
					t.Fatal(err)
				}
			}
			nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
			testkit.AssertPathMissing(t, f.Destination)
			if boundary == "host" {
				testkit.AssertPathMissing(t, destination)
				if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, f.Destination, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath)) {
					t.Fatal("rollback did not preserve the old managed row and claim")
				}
				nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			}
			testkit.AssertFileContent(t, destination, f.original)
			nativefixture.RequireLifecycleMetadata(t, f.Manifest, true)
			nativefixture.RequireLifecycleClean(t, nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json"))
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeAbsentWholeMoveRefusesAnInadmissibleDestination(t *testing.T) {
	for _, name := range []string{"unmanaged file", "alias of old path"} {
		t.Run(name, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
			f.applyWhole(t)
			if err := os.Remove(f.Destination); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Dir(f.Destination)
			path := "new.toml"
			if name == "unmanaged file" {
				testkit.WriteFile(t, directory, path, "unmanaged = true\n")
			} else {
				if err := os.Symlink(".", filepath.Join(directory, "alias")); err != nil {
					t.Fatal(err)
				}
				path = "alias/prefs.toml"
			}
			f.moveWhole(t, target.TargetCodex, target.ScopeProject, path)
			protected := []string{f.Destination, filepath.Join(directory, filepath.FromSlash(path)), f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath, f.Paths.RecoveryDir}
			before := nativefixture.SnapshotRecoveryPaths(t, protected...)
			for _, flag := range []string{"--dry-run", "--yes"} {
				args := []string{"apply", "--manifest", f.Manifest, flag}
				if name == "alias of old path" && flag == "--dry-run" {
					args = append(args, "--json")
				}
				code, stdout, stderr := testkit.RunCapturedCLI(args...)
				if code != 1 || !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, protected...)) {
					t.Fatalf("%s reached the inadmissible destination: %d\n%s%s", flag, code, stdout, stderr)
				}
				if name == "alias of old path" {
					text := stderr
					if flag == "--dry-run" {
						plan := clijson.DecodePlan(t, []byte(stdout))
						conflict := clijson.FindPlanDiagnostic(t, plan, "destination_conflict", "error", "agent-config/prefs", "codex")
						text = conflict.Detail + " " + conflict.NextStep
					}
					if !strings.Contains(text, "same configuration destination") || !strings.Contains(text, "keep the original path") {
						t.Fatalf("%s did not explain that the move only changes the path spelling: %s", flag, text)
					}
				}
			}
		})
	}
}

func TestNativeApplyRejectsOverlappingWholeAndKeyChangesInPreview(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		missing bool
		alias   bool
	}{
		{name: "missing whole file", missing: true},
		{name: "missing whole file through an alias", missing: true, alias: true},
		{name: "present whole file"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
			f.applyWhole(t)
			if scenario.missing {
				if err := os.Remove(f.Destination); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Base(f.Destination)
			if scenario.alias {
				if err := os.Symlink(".", filepath.Join(filepath.Dir(f.Destination), "alias")); err != nil {
					t.Fatal(err)
				}
				path = "alias/" + path
			}
			testkit.WriteFile(t, f.workspace, "new.toml", "notify = true\n")
			testkit.WriteFile(t, f.workspace, "daem.toml", fmt.Sprintf(`version=1
targets=['codex']
[[agent_config]]
id='new'
path=%q
source='new.toml'
`, path))
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			before := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)

			code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", f.Manifest, "--dry-run", "--json")
			if code != 1 {
				t.Fatalf("preview admitted conflicting whole and key changes: %d\n%s%s", code, stdout, stderr)
			}
			plan := clijson.DecodePlan(t, []byte(stdout))
			conflict := clijson.FindPlanDiagnostic(t, plan, "destination_conflict", "error", "agent-config/prefs", "codex")
			if !plan.HasErrors || plan.Fingerprint != "" || !strings.Contains(conflict.Detail, "same configuration file") {
				t.Fatalf("preview did not explain or block the overlap: %s", stdout)
			}
			advice := conflict.NextStep
			if !strings.Contains(advice, "daem lock") {
				t.Fatalf("preview did not tell the user to relock when separating the changes: %s", advice)
			}
			if scenario.missing && strings.Contains(advice, "deletes the existing managed file") {
				t.Fatalf("preview warned of deleting a file that is already absent: %s", advice)
			}
			if !scenario.missing && (!strings.Contains(advice, "restore the original declaration") || !strings.Contains(strings.ToLower(advice), "remove the competing key declaration") || !strings.Contains(advice, "deletes the existing managed file")) {
				t.Fatalf("preview did not distinguish preserving the file from deleting it: %s", advice)
			}

			code, stdout, stderr = testkit.RunCapturedCLI("apply", "--manifest", f.Manifest, "--yes")
			if code != 1 || !strings.Contains(stderr, conflict.Detail) || !strings.Contains(stderr, advice) {
				t.Fatalf("apply did not report the same overlap: %d\n%s%s", code, stdout, stderr)
			}
			if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
				t.Fatal("refused overlap changed the output, State, ownership or recovery evidence")
			}
		})
	}
}

func TestNativeApplyReportsTwoWholeFileOperationsAtOneDestination(t *testing.T) {
	f := newNativeDocumentTransitionFixture(t, target.TargetCodex, target.ScopeProject)
	nativeRoot := filepath.Dir(f.Destination)
	if err := os.MkdirAll(nativeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(nativeRoot, "alias")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, f.workspace, "daem.toml", fmt.Sprintf(`version=1
targets=['codex']
agent_config=[
  {id='one', path='prefs.toml', source=%[1]q, ownership='document'},
  {id='two', path='alias/prefs.toml', source=%[1]q, ownership='document'},
]
`, f.source))
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	before := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)

	code, stdout, stderr := testkit.RunCapturedCLI("apply", "--manifest", f.Manifest, "--dry-run", "--json")
	if code != 1 {
		t.Fatalf("preview admitted multiple whole-file operations: %d\n%s%s", code, stdout, stderr)
	}
	failure := clijson.DecodeFailure(t, stdout, "apply", "operation")
	if !strings.Contains(failure.Error.Message, "whole-file operations resolve to the same") || len(failure.Guidance) != 1 {
		t.Fatalf("preview did not explain the duplicate whole-file placement: %+v", failure)
	}
	if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
		t.Fatal("refused overlap changed the output, State, ownership or recovery evidence")
	}
}

func prepareNativeKeyToWholeFixture(t *testing.T, selected target.Target, scope target.Scope) nativeDocumentTransitionFixture {
	t.Helper()
	f := newNativeDocumentTransitionFixture(t, selected, scope)
	testkit.WriteFile(t, filepath.Dir(f.Destination), filepath.Base(f.Destination), f.original)
	if err := os.Chmod(f.Destination, 0o600); err != nil {
		t.Fatal(err)
	}
	f.narrow(t, f.retained)
	nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes", "--manage-existing")
	before, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
	if err != nil || len(before.ManagedPaths()) != 0 || len(before.ManagedAggregates()) != 1 {
		t.Fatal("real keyed producer did not establish the adoption baseline", err)
	}
	testkit.AssertFileContent(t, f.Destination, f.original)
	testkit.WriteFile(t, f.workspace, filepath.Base(f.source), string(testkit.ReadFile(t, f.Destination)))
	f.writeMode(t, "document")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	return f
}

func TestNativeDocumentKeyToWholeMatchingAdoption(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		scope := target.ScopeProject
		if selected == target.TargetPi {
			scope = target.ScopeGlobal
		}

		t.Run(string(selected)+"/"+string(scope), func(t *testing.T) {
			f := prepareNativeKeyToWholeFixture(t, selected, scope)
			before, err := os.Stat(f.Destination)
			if err != nil {
				t.Fatal(err)
			}
			preview := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--dry-run", "--manage-existing")
			if !reflect.DeepEqual(preview, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
				t.Fatal("whole adoption preview changed host or management evidence")
			}
			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", "apply", "--yes", "--manage-existing", "--verbose")
			if code != 0 {
				t.Fatalf("matching whole adoption failed: %d %s %s", code, stdout, stderr)
			}
			after, err := os.Stat(f.Destination)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("record-only adoption rewrote the host file or permissions", err)
			}
			testkit.AssertFileContent(t, f.Destination, f.original)
			stateBytes := testkit.ReadFile(t, f.Paths.StatefilePath)
			state, err := statefile.DecodePersistedFacts(t.Context(), stateBytes)
			if err != nil || len(state.ManagedAggregates()) != 0 || len(state.ManagedPaths()) != 1 || state.ManagedPaths()[0].ContentHash() != artifact.HashFileContent([]byte(f.original)) {
				t.Fatal("whole adoption lost its actual baseline or retained key ownership", err)
			}
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check", "--json")
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes")
			if !bytes.Equal(stateBytes, testkit.ReadFile(t, f.Paths.StatefilePath)) {
				t.Fatal("whole adoption retry changed its completed state")
			}
			testkit.AssertNoRecoveryArtifacts(t, f.workspace)
		})
	}
}

func TestNativeDocumentKeyToWholeRefusesUnsafeAdoption(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		scope := target.ScopeProject
		if selected == target.TargetPi {
			scope = target.ScopeGlobal
		}

		for _, fault := range []string{"no consent", "different bytes", "stale lock", "missing file", "retarget"} {
			t.Run(string(selected)+"/"+string(scope)+"/"+fault, func(t *testing.T) {
				f := prepareNativeKeyToWholeFixture(t, selected, scope)
				other := filepath.Join(filepath.Dir(f.Destination), "other"+filepath.Ext(f.Destination))
				switch fault {
				case "stale lock":
					testkit.WriteFile(t, filepath.Dir(f.Destination), filepath.Base(f.Destination), f.changed)
					testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.changed)
				case "different bytes":
					testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.original+"\n")
					nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
				case "missing file":
					if err := os.Remove(f.Destination); err != nil {
						t.Fatal(err)
					}
				case "retarget":
					testkit.WriteFile(t, filepath.Dir(other), filepath.Base(other), f.original)
					if err := os.Chmod(other, 0o600); err != nil {
						t.Fatal(err)
					}
					f.declaration = strings.Replace(f.declaration, filepath.Base(f.Destination), filepath.Base(other), 1)
					f.writeMode(t, "document")
					nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
				}
				before := nativefixture.SnapshotRecoveryPaths(t, f.Destination, other, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath, f.Paths.RecoveryDir)
				args := []string{"apply", "--yes", "--json"}
				if fault != "no consent" {
					args = append(args, "--manage-existing")
				}
				code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, "none", args...)
				if code == 0 || !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, f.Destination, other, f.Paths.StatefilePath, f.Paths.OwnershipRegistryPath, f.Paths.RecoveryDir)) {
					t.Fatalf("unsafe adoption was accepted or had effects: %d %s %s", code, stdout, stderr)
				}
			})
		}
	}
}

func TestNativeDocumentKeyToWholePreservesMatchingCurrentDrift(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		scope := target.ScopeProject
		if selected == target.TargetPi {
			scope = target.ScopeGlobal
		}

		t.Run(string(selected)+"/"+string(scope), func(t *testing.T) {
			f := prepareNativeKeyToWholeFixture(t, selected, scope)
			testkit.WriteFile(t, filepath.Dir(f.Destination), filepath.Base(f.Destination), f.changed)
			if err := os.Chmod(f.Destination, 0o744); err != nil {
				t.Fatal(err)
			}
			testkit.WriteFile(t, f.workspace, filepath.Base(f.source), f.changed)
			nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
			before, err := os.Stat(f.Destination)
			if err != nil {
				t.Fatal(err)
			}
			nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes", "--manage-existing")
			after, err := os.Stat(f.Destination)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("matching current drift was overwritten during whole adoption", err)
			}
			testkit.AssertFileContent(t, f.Destination, f.changed)
			nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check")
		})
	}
}

func TestNativeDocumentKeyToWholeRecovery(t *testing.T) {
	for _, selected := range []target.Target{target.TargetCodex, target.TargetPi} {
		for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
			for _, boundary := range []string{"before-state", "state"} {
				t.Run(string(selected)+"/"+string(scope)+"/"+boundary, func(t *testing.T) {
					f := prepareNativeKeyToWholeFixture(t, selected, scope)
					beforeState := testkit.ReadFile(t, f.Paths.StatefilePath)
					original, err := os.Stat(f.Destination)
					if err != nil {
						t.Fatal(err)
					}
					code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, f.RecoveryFixture, boundary, "apply", "--yes", "--manage-existing")
					if code != nativefixture.RecoveryExit {
						t.Fatalf("adoption did not reach state boundary: %d %s %s", code, stdout, stderr)
					}
					if boundary == "before-state" && !bytes.Equal(beforeState, testkit.ReadFile(t, f.Paths.StatefilePath)) {
						t.Fatal("pre-state crash committed the whole baseline")
					}
					crashed, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
					if err != nil {
						t.Fatal(err)
					}
					beforeRecovery := nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)
					nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--dry-run")
					if !reflect.DeepEqual(beforeRecovery, nativefixture.SnapshotRecoveryEvidence(t, f.RecoveryFixture)) {
						t.Fatal("adoption recovery dry-run changed retained evidence")
					}
					nativefixture.RunLifecycleCommand(t, "recover", "--manifest", f.Manifest, "--yes")
					state, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
					if err != nil || boundary == "before-state" && (len(state.ManagedPaths()) != 0 || len(state.ManagedAggregates()) != 1) || boundary == "state" && (len(state.ManagedPaths()) != 1 || len(state.ManagedAggregates()) != 0) {
						t.Fatal("adoption recovery confused key/whole commit phases", err)
					}
					if !state.Equal(crashed) {
						t.Fatal("record-only recovery changed the complete committed state")
					}
					after, err := os.Stat(f.Destination)
					if err != nil || !os.SameFile(original, after) || original.Mode() != after.Mode() || !original.ModTime().Equal(after.ModTime()) {
						t.Fatal("adoption recovery replayed a host write", err)
					}
					testkit.AssertFileContent(t, f.Destination, f.original)
					nativefixture.RunLifecycleCommand(t, "apply", "--manifest", f.Manifest, "--yes", "--manage-existing")
					nativefixture.RunLifecycleCommand(t, "status", "--manifest", f.Manifest, "--check")
					testkit.AssertNoRecoveryArtifacts(t, f.workspace)
				})
			}
		}
	}
}

func TestApplyIgnoreDefersWholeAdoptionAndRetainsKeyManagement(t *testing.T) {
	f := prepareNativeKeyToWholeFixture(t, target.TargetCodex, target.ScopeProject)
	before, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
	if err != nil {
		t.Fatal(err)
	}
	manifest := string(testkit.ReadFile(t, f.Manifest))
	testkit.WriteFile(t, f.workspace, "daem.toml", manifest+"\n[instructions.project]\nsource = \"guide.md\"\n")
	testkit.WriteFile(t, f.workspace, "guide.md", "# Independent\n")
	nativefixture.RunLifecycleCommand(t, "lock", "--manifest", f.Manifest)
	nativefixture.RunLifecycleCommand(t, "apply", "--ignore", "--yes", "--manifest", f.Manifest)

	testkit.AssertFileContent(t, filepath.Join(f.workspace, "AGENTS.md"), "# Independent\n")
	testkit.AssertFileContent(t, f.Destination, f.original)
	after, err := statefile.DecodePersistedFacts(t.Context(), testkit.ReadFile(t, f.Paths.StatefilePath))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.ManagedAggregates(), after.ManagedAggregates()) {
		t.Fatal("deferring whole adoption changed the managed keys")
	}
}
