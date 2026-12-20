package qualification_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"

	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/testkit/journalfixture"
)

func TestRecoveryGlobalPathBindingCanonicalizesRootAliasesOnce(t *testing.T) {
	physicalRoot := t.TempDir()
	physicalRoot, err := filepath.EvalSymlinks(physicalRoot)
	if err != nil {
		t.Fatalf("canonicalize physical global root: %v", err)
	}
	aliasRoot := filepath.Join(t.TempDir(), "selected-home")
	if err := os.Symlink(physicalRoot, aliasRoot); err != nil {
		t.Fatalf("create global-root alias: %v", err)
	}
	destination, err := output.Parse("~/.claude.json")
	if err != nil {
		t.Fatal(err)
	}
	resolverCalls := 0
	resolver := func(output.Destination) (string, error) {
		resolverCalls++
		return filepath.Join(aliasRoot, ".claude.json"), nil
	}
	actions := []journalrecord.CaptureMutation{claudeRecoveryBaselineMutation(t, target.ScopeGlobal, "context7"), claudeRecoveryBaselineMutation(t, target.ScopeGlobal, "other")}
	if actions[0].ContentPath() == actions[1].ContentPath() {
		t.Fatal("fixture requires two different selected members")
	}

	bindings, err := journalqualification.CaptureGlobalPathBindings(actions, resolver, nil, nil)
	if err != nil {
		t.Fatalf("captureRecoveryGlobalPathBindings returned error: %v", err)
	}
	want := filepath.Join(physicalRoot, ".claude.json")
	persisted, err := bindings.Captured(target.ScopeGlobal, destination)
	if err != nil {
		t.Fatalf("persist global path binding: %v", err)
	}
	entry := journalfixture.GlobalEntry(t, destination, boundGlobalPathForTest(t, bindings, destination), persisted)
	if entry.GlobalPath() != want {
		t.Fatalf("captured global path = %q, want %q", entry.GlobalPath(), want)
	}
	if resolverCalls != 1 {
		t.Fatalf("capture resolver calls = %d, want 1 per logical destination", resolverCalls)
	}
	if got, err := bindings.Resolver(resolver)(destination); err != nil || got != want {
		t.Fatalf("bound resolver path = %q, %v, want %q", got, err, want)
	}
	if resolverCalls != 1 {
		t.Fatalf("bound resolver called ambient resolver; calls = %d, want 1", resolverCalls)
	}
	if err := journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry},
		resolver,
		nil,
		newRecoveryPathBudget(t),
	); err != nil {
		t.Fatalf("same physical root through an alias was rejected: %v", err)
	}
	exhausted := newRecoveryPathBudget(t)
	for exhausted.AdmitPathComponents(physicalwork.MaximumPhysicalPathDepth) == nil {
	}
	if err := journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry},
		resolver,
		nil,
		exhausted,
	); err == nil || !strings.Contains(err.Error(), "path-component work exceeds operation limit") {
		t.Fatalf("exhausted global path budget error = %v, want pre-observation rejection", err)
	}
	_, provenance, err := entry.GlobalBinding()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		kind rootedpath.FailureKind
	}{
		{name: "object", kind: rootedpath.FailureRootReplaced},
		{name: "mount", kind: rootedpath.FailureMountChanged},
	} {
		t.Run("rejects-forged-"+test.name+"-provenance", func(t *testing.T) {
			object, mount := provenance.ObjectFingerprint(), provenance.MountFingerprint()
			if test.name == "object" {
				object = differentRecoveryFingerprint(object)
			} else {
				mount = differentRecoveryFingerprint(mount)
			}
			forgedProvenance, err := rootedpath.NewAuthorityProvenance(provenance.PhysicalRoot(), object, mount)
			if err != nil {
				t.Fatal(err)
			}
			forged := journalfixture.GlobalEntry(t, destination, want, journalrecord.NewGlobalBinding(want, forgedProvenance))
			err = journalqualification.ValidateGlobalPathBindings(t.Context(), []journalrecord.PathEntry{forged}, resolver, nil, newRecoveryPathBudget(t))
			if !hasRootedPathFailureKind(err, test.kind) {
				t.Fatalf("forged %s provenance error = %v, want %s", test.name, err, test.kind)
			}
		})
	}
	conflictingPath := filepath.Join(physicalRoot, ".codex", "OTHER.md")
	conflicting := journalfixture.GlobalEntry(t, destination, conflictingPath, journalrecord.NewGlobalBinding(conflictingPath, provenance))
	if err := journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry, conflicting},
		resolver,
		nil,
		newRecoveryPathBudget(t),
	); err == nil || !strings.Contains(err.Error(), "inconsistent capture-time bindings") {
		t.Fatalf("inconsistent duplicate binding error = %v", err)
	}

	differentRoot := t.TempDir()
	err = journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry},
		func(output.Destination) (string, error) {
			return filepath.Join(differentRoot, ".claude.json"), nil
		},
		nil,
		newRecoveryPathBudget(t),
	)
	if err == nil || !strings.Contains(err.Error(), "root selection changed") {
		t.Fatalf("different physical root error = %v, want root-selection drift refusal", err)
	}
}

func TestCodexParentSelectorDoesNotRedirectAnOldLexicalGlobalBinding(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Win32 parent selection already has lexical semantics")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lexical, physical := filepath.Join(base, "codex"), filepath.Join(base, "physical", "codex")
	for _, path := range []string{lexical, physical, filepath.Join(base, "physical", "inner")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "root-link")
	if err := os.Symlink(filepath.Join(base, "physical", "inner"), link); err != nil {
		t.Skipf("directory symlinks are unavailable: %v", err)
	}
	oldRoot, err := rootedpath.CaptureRoot(lexical)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := oldRoot.Close(); err != nil {
			t.Error(err)
		}
	})
	authority, err := oldRoot.Authority()
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := authority.Provenance()
	if err != nil {
		t.Fatal(err)
	}
	destination, err := output.Parse("@codex-home/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(lexical, "config.toml")
	entry := journalfixture.GlobalEntry(t, destination, oldPath, journalrecord.NewGlobalBinding(oldPath, provenance))

	checkBinding := func(home string) error {
		t.Helper()
		t.Setenv("CODEX_HOME", home)
		paths, err := daempaths.Resolve(filepath.Join(base, "daem.toml"))
		if err != nil {
			t.Fatal(err)
		}

		budget := newRecoveryPathBudget(t)
		resolver := physicalhostpath.NewResolver(paths).ForBudget(budget).Resolve
		return journalqualification.ValidateGlobalPathBindings(t.Context(), []journalrecord.PathEntry{entry}, resolver, nil, budget)
	}
	err = checkBinding(link + "/../codex")
	if err == nil || !strings.Contains(err.Error(), "root selection changed") || !strings.Contains(err.Error(), "CODEX_HOME") {
		t.Fatal("the old lexical journal was redirected or lost repair guidance", err)
	}
	if err := checkBinding(lexical); err != nil {
		t.Fatal("selecting the original directory did not restore recovery admission", err)
	}
	for _, path := range []string{oldPath, filepath.Join(physical, "config.toml")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("binding validation created an output", path, err)
		}
	}
}

func TestRecoveryGlobalPathBindingPassesSharedBudgetIntoRetainedCapability(t *testing.T) {
	rootPath, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("canonicalize global root: %v", err)
	}
	hostPath := filepath.Join(rootPath, "config.toml")
	if err := os.WriteFile(hostPath, []byte("inside"), 0o600); err != nil {
		t.Fatalf("write global destination: %v", err)
	}
	destination, err := output.Parse("~/.codex/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	resolver := func(output.Destination) (string, error) { return hostPath, nil }
	captured, err := journalqualification.ObserveGlobalBinding(destination, resolver, nil)
	if err != nil {
		t.Fatalf("capture global path binding: %v", err)
	}
	persisted, err := captured.CaptureFacts()
	if err != nil {
		t.Fatalf("persist global path binding: %v", err)
	}
	root, bound, err := rootedpath.CaptureDestination(hostPath)
	if err != nil {
		t.Fatalf("capture retained global destination: %v", err)
	}
	defer root.Close()
	budget := newRecoveryPathBudget(t)
	sawSharedBudget := false
	err = journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{journalfixture.GlobalEntry(t, destination, captured.ResolvedPath(), persisted)},
		resolver,
		func(
			requested output.Destination,
			supplied rootedpath.PhysicalTraversalBudget,
		) (rootedpath.CommitCapability, bool, error) {
			if requested != destination {
				return nil, false, fmt.Errorf("unexpected destination %q", requested)
			}
			if supplied != budget {
				return nil, false, fmt.Errorf("recovery planning supplied a different path budget")
			}
			sawSharedBudget = true
			capability, acquireErr := root.AcquireBounded(
				bound,
				physicalwork.MaximumPhysicalPathDepth,
				supplied,
			)
			return capability, true, acquireErr
		},
		budget,
	)
	if err != nil {
		t.Fatalf("validate retained global path binding: %v", err)
	}
	if !sawSharedBudget {
		t.Fatal("retained capability resolver did not receive the shared planning budget")
	}
}

func differentRecoveryFingerprint(value string) string {
	replacement := byte('0')
	if value[len(value)-1] == replacement {
		replacement = '1'
	}
	return value[:len(value)-1] + string(replacement)
}

func TestRecoveryGlobalPathBindingRejectsSamePathRootReplacement(t *testing.T) {
	base := t.TempDir()
	selectedRoot := filepath.Join(base, "global-root")
	if err := os.Mkdir(selectedRoot, 0o700); err != nil {
		t.Fatalf("create selected global root: %v", err)
	}
	destination, err := output.Parse("~/.codex/AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	resolvedPath := filepath.Join(selectedRoot, ".codex", "AGENTS.md")
	resolver := func(output.Destination) (string, error) { return resolvedPath, nil }
	bindings, err := journalqualification.CaptureGlobalPathBindings(
		[]journalrecord.CaptureMutation{journalfixture.PathCapture(t, journalrecord.CaptureCreate, target.ScopeGlobal, destination, "", realization.PathProjectionDirectory)},
		resolver,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("capture global root provenance: %v", err)
	}
	persisted, err := bindings.Captured(target.ScopeGlobal, destination)
	if err != nil {
		t.Fatalf("persist global root provenance: %v", err)
	}

	movedRoot := filepath.Join(base, "moved-global-root")
	if err := os.Rename(selectedRoot, movedRoot); err != nil {
		t.Fatalf("move captured global root: %v", err)
	}
	if err := os.Mkdir(selectedRoot, 0o700); err != nil {
		t.Fatalf("create replacement global root: %v", err)
	}

	entry := journalfixture.GlobalEntry(t, destination, boundGlobalPathForTest(t, bindings, destination), persisted)
	err = journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry},
		resolver,
		nil,
		newRecoveryPathBudget(t),
	)
	if !hasRootedPathFailureKind(err, rootedpath.FailureRootReplaced) {
		t.Fatalf("same-path replacement error = %v, want %s", err, rootedpath.FailureRootReplaced)
	}
}

func TestRecoveryGlobalPathBindingAcceptsNewSameMountDescendantRoot(t *testing.T) {
	selectedRoot := filepath.Join(t.TempDir(), "global-root")
	if err := os.Mkdir(selectedRoot, 0o700); err != nil {
		t.Fatalf("create selected global root: %v", err)
	}
	destination, err := output.Parse("~/.config/daem/server.json")
	if err != nil {
		t.Fatal(err)
	}
	resolvedPath := filepath.Join(selectedRoot, "missing-parent", "server.json")
	resolver := func(output.Destination) (string, error) { return resolvedPath, nil }
	bindings, err := journalqualification.CaptureGlobalPathBindings(
		[]journalrecord.CaptureMutation{journalfixture.PathCapture(t, journalrecord.CaptureCreate, target.ScopeGlobal, destination, "", realization.PathProjectionDirectory)},
		resolver,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("capture global root provenance: %v", err)
	}
	persisted, err := bindings.Captured(target.ScopeGlobal, destination)
	if err != nil {
		t.Fatalf("persist global root provenance: %v", err)
	}
	physicalRoot, err := filepath.EvalSymlinks(selectedRoot)
	if err != nil {
		t.Fatalf("resolve selected global root: %v", err)
	}
	entry := journalfixture.GlobalEntry(t, destination, boundGlobalPathForTest(t, bindings, destination), persisted)
	_, provenance, err := entry.GlobalBinding()
	if err != nil {
		t.Fatal(err)
	}
	if provenance.PhysicalRoot() != physicalRoot {
		t.Fatalf(
			"capture root = %q, want nearest existing ancestor %q",
			provenance.PhysicalRoot(),
			physicalRoot,
		)
	}
	if err := os.Mkdir(filepath.Dir(resolvedPath), 0o700); err != nil {
		t.Fatalf("create same-mount destination parent: %v", err)
	}

	if err := journalqualification.ValidateGlobalPathBindings(
		t.Context(),
		[]journalrecord.PathEntry{entry},
		resolver,
		nil,
		newRecoveryPathBudget(t),
	); err != nil {
		t.Fatalf("new same-mount descendant root rejected: %v", err)
	}
}

func boundGlobalPathForTest(t *testing.T, bindings journalqualification.GlobalPathBindings, destination output.Destination) string {
	t.Helper()
	path, err := bindings.Resolver(func(output.Destination) (string, error) {
		t.Fatal("captured global destination has no retained binding")
		return "", nil
	})(destination)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
