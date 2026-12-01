//go:build darwin || linux

package relationhost

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	daempaths "github.com/isty2e/daem/internal/paths"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
)

func TestCodexObservationRetainsHomeOfUndeclaredClaim(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, actual := filepath.Join(root, "workspace"), filepath.Join(root, "actual")
	for _, dir := range []string{project, filepath.Join(actual, "nested")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(actual, "nested"), filepath.Join(project, "alias")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(actual, "config.toml")
	if err := os.WriteFile(config, []byte("[plugins.\"documents@official\"]\nenabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CODEX_HOME", "alias/..")
	input, key := codexClaimObservation(t, project)
	t.Setenv("CODEX_HOME", project)
	batch, err := Observe(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	current, ok := batch.Correlation(key)
	if !ok || current.State() != relationobserve.StateExactCorrelation {
		t.Fatalf("retained claim did not observe the plugin at its selected home: %s", current.State())
	}
	paths := batch.AuthorityPaths()
	if current.Namespace().Locator() != actual || len(paths) != 1 || paths[0].Path() != config {
		t.Fatalf("observed home %q and read paths %v did not identify %q", current.Namespace().Locator(), paths, config)
	}

	projection, err := batch.WithoutRetiring([]relationobserve.CorrelationKey{key})
	if err != nil {
		t.Fatal(err)
	}
	remaining, ok := projection.Correlation(key)
	if !ok || remaining.State() != relationobserve.StateMissing || !remaining.Namespace().Equal(current.Namespace()) {
		t.Fatal("retirement projection changed the namespace of the original observation")
	}
}

func TestCodexAssessmentPreservesOperationErrors(t *testing.T) {
	project := t.TempDir()
	t.Setenv("CODEX_HOME", project)
	input, _ := codexClaimObservation(t, project)

	input.ReadFile = func(context.Context, string, int64) ([]byte, bool, error) {
		return nil, false, context.DeadlineExceeded
	}
	if _, err := ObserveForAssessment(t.Context(), input); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read deadline became a plugin row: %v", err)
	}

	refusal := errors.New("operation traversal budget exhausted")
	input.PathBudget = refusedCodexTraversal{refusal}
	if _, err := ObserveForAssessment(t.Context(), input); !errors.Is(err, refusal) {
		t.Fatalf("shared budget refusal became a plugin row: %v", err)
	}
}

type refusedCodexTraversal struct{ cause error }

func (refusal refusedCodexTraversal) AdmitPathComponents(int) error { return refusal.cause }

func TestCodexObservationOfAnAbsentHome(t *testing.T) {
	project := t.TempDir()
	userHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", userHome)
	t.Setenv("CODEX_HOME", "")
	input, key := codexClaimObservation(t, project)
	batch, err := Observe(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(userHome, ".codex")
	correlation, ok := batch.Correlation(key)
	if !ok || correlation.State() != relationobserve.StateMissing || correlation.Namespace().Locator() != expected {
		t.Fatalf("expected a prospective namespace with no plugin, got %q (%s)", correlation.Namespace().Locator(), correlation.State())
	}
	if _, err := os.Lstat(expected); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("observation changed the default home: %v", err)
	}

	t.Setenv("CODEX_HOME", expected)
	input, _ = codexClaimObservation(t, project)
	if _, err := Observe(t.Context(), input); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an explicitly configured missing directory should be unavailable: %v", err)
	}
}

func codexClaimObservation(t *testing.T, root string) (Input, relationobserve.CorrelationKey) {
	t.Helper()
	manifest := filepath.Join(root, "daem.toml")
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(pathtest.Exact(filepath.Join(root, "state.json")), manifest)
	if err != nil {
		t.Fatal(err)
	}
	record := carrierfixture.CodexRecord(t, "documents")
	identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(record)
	if err != nil || !admitted {
		t.Fatalf("invalid Codex carrier fixture: %v", err)
	}
	request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := durablecarrier.NewManagedCarrierClaim(owner, identity, request, durablecarrier.ClaimProvenanceInstalledObserved)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := targetselection.ForAvailableTargets([]target.Target{target.TargetCodex}, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := relationobserve.NewCorrelationKey(identity.RelationSubject(), identity.ExpectedRelation())
	if err != nil {
		t.Fatal(err)
	}
	return Input{Paths: paths, ManagedCarrierClaims: []durablecarrier.ManagedCarrierClaim{claim}, Selection: selection}, key
}
