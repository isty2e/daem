package nativeconfig

import (
	"os"
	"path/filepath"
	"testing"

	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	managedhostpath "github.com/isty2e/daem/internal/output/hostpath/managed"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	lockgenerate "github.com/isty2e/daem/internal/workflow/lock/generate"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

func TestNativeKeyPlanningRetainsSuppliedSourceEpoch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex-home"))

	manifest := filepath.Join(root, "daem.toml")
	if err := os.WriteFile(manifest, []byte(`version = 1
targets = ["codex"]

[[agent_config]]
id = "preferences"
scope = "project"
path = "config.toml"
source = "./preferences.toml"
ownership = "keys"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	environment, paths, err := declarationmanifest.LoadSelected(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := targetselection.ForAvailableTargets(environment.Targets(), nil)
	if err != nil {
		t.Fatal(err)
	}

	lockSource := func(content string) lock.File {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "preferences.toml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		generated, err := lockgenerate.Build(t.Context(), lockgenerate.Input{
			Paths: paths, Environment: environment, NativeDocumentLimits: DocumentLimits(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return generated.Snapshot()
	}

	before := lockSource("model = 'first'\n")
	supplied, err := ResolveSourceEpoch(t.Context(), paths, environment, before, selection)
	if err != nil {
		t.Fatal(err)
	}
	after := lockSource("model = 'second'\n")

	assess := func(sourceEpoch *lockobserve.SourceEpoch) (readiness.Assessment, error) {
		t.Helper()
		persistenceEpoch, err := LoadPersistenceEpoch(t.Context(), paths)
		if err != nil {
			t.Fatal(err)
		}
		return Assess(t.Context(), readiness.Input{
			Context:          reconcile.ContextInspect,
			Paths:            paths,
			Environment:      environment,
			Lockfile:         after,
			Resolver:         managedhostpath.Resolver(paths, nil).Resolve,
			Selection:        selection,
			SourceEpoch:      sourceEpoch,
			PersistenceEpoch: &persistenceEpoch,
		})
	}

	stale, err := assess(&supplied)
	if err == nil {
		t.Fatal("assessment accepted the supplied old source")
	}
	if len(stale.NativeSources) != 0 || len(stale.Reconciliation.Aggregates()) != 0 {
		t.Fatal("stale source refusal returned a partial native assessment")
	}

	current, err := ResolveSourceEpoch(t.Context(), paths, environment, after, selection)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := assess(&current)
	if err != nil {
		t.Fatalf("assessment with current source: %v", err)
	}
	if len(fresh.NativeSources) != 1 {
		t.Fatalf("current assessment has %d native sources, want 1", len(fresh.NativeSources))
	}
}
