package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/statefile"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/test/testkit"
)

func TestCodexLegacyPendingRemovalStaysIntactInAnEmptyHome(t *testing.T) {
	fixture := newCodexRemovalLifecycleFixture(t)
	fixture.install(t)
	fixture.removeDeclaration(t)
	code, _, _ := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		return subprocess.CommandResult{Started: true, HasExitCode: true}
	})
	if code == 0 {
		t.Fatal("expected interrupted removal without host effects")
	}

	paths, err := daempaths.Resolve(fixture.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	state, err := statefile.Load(t.Context(), paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	facts := state.PendingCarrierRemovals()
	if len(facts) != 1 {
		t.Fatalf("expected one write-ahead removal: %v", facts)
	}
	located := facts[0]
	claim, err := durablecarrier.NewManagedCarrierClaim(located.Owner(), located.Identity(), located.Claim().InstallRequest(), located.Claim().Provenance())
	if err != nil {
		t.Fatal(err)
	}
	pending, err := durablecarrier.NewPendingCarrierRemoval(claim, located.RemoveRequest(), located.EffectPostconditions(), located.EffectBaselines())
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := durable.NewSnapshot(durable.SnapshotInput{
		PendingCarrierRemovals: []durablecarrier.PendingCarrierRemoval{pending},
	})
	if err != nil {
		t.Fatal(err)
	}
	stateBytes, err := statefile.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.StatefilePath, stateBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Remove(t.Context(), located.Claim()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Upsert(t.Context(), claim, testkit.MustObservedPathReference(t, paths.StatefilePath)); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(fixture.root, "empty-home")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", other)

	exit, report, diagnostics := fixture.runApplyWithRunner(t, func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
		t.Fatal("legacy pending removal invoked another home")
		return subprocess.CommandResult{}
	})
	if exit != 1 || diagnostics != "" || !strings.Contains(report, "block_location") {
		t.Fatalf("legacy pending removal exit=%d report=%s diagnostics=%s", exit, report, diagnostics)
	}
	state, err = statefile.Load(t.Context(), paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	current := state.PendingCarrierRemovals()
	if len(current) != 1 || !current[0].ExactEqual(pending) {
		t.Fatalf("wrong-home absence rewrote the pending removal: %v", current)
	}
	claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath)
	if len(claims) != 1 || !claims[0].ExactEqual(claim) {
		t.Fatalf("wrong-home absence retired the legacy claim: %v", claims)
	}
	fixture.assertSelectedPresent(t)
}
