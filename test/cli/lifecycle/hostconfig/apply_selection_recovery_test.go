package cli_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestApplyRecoveryPreservesLaterEditToUnselectedKey(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"named selection", []string{"--only", "agent-config/preferences", "--key", "/model"}},
		{"deferred conflict", []string{"--ignore"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testApplyRecoveryPreservesUnselectedKey(t, tc.flags)
		})
	}
}

func testApplyRecoveryPreservesUnselectedKey(t *testing.T, flags []string) {
	t.Helper()
	fixture := nativefixture.NewRecoveryFixture(t, "existing")
	workspace := filepath.Dir(fixture.Manifest)

	testkit.WriteFile(t, workspace, "preferences.toml", "model='before-model'\nappearance='declared'\n")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "apply", "--yes")

	host := "model='before-model'\nappearance='before-apply'\n"
	testkit.WriteFile(t, workspace, ".codex/config.toml", host)
	testkit.WriteFile(t, workspace, "preferences.toml", "model='after-model'\nappearance='declared'\n")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
	before := nativefixture.SnapshotRecoveryPaths(t, fixture.Paths.StatefilePath)

	selected := append([]string{"apply", "--yes"}, flags...)
	code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "host", selected...)
	if code != nativefixture.RecoveryExit || !strings.Contains(stderr, nativefixture.RecoveryReceipt(fixture.Destination)) {
		t.Fatalf("selected apply did not reach host publication: %d\n%s%s", code, stdout, stderr)
	}
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination),
		"model='after-model'\nappearance='before-apply'\n", true)
	if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, fixture.Paths.StatefilePath)) {
		t.Fatal("interrupted apply unexpectedly committed managed state")
	}

	later := "model='after-model'\nappearance='after-interruption'\n"
	testkit.WriteFile(t, workspace, ".codex/config.toml", later)
	preview := append([]string{"apply", "--dry-run", "--json"}, flags...)
	code, stdout, stderr = nativefixture.InvokeRecoveryCommand(t, fixture, "none", preview...)
	if code != 1 || stderr != "" {
		t.Fatalf("preview did not honor the interrupted operation: %d\n%s%s", code, stdout, stderr)
	}
	clijson.DecodeFailure(t, stdout, "apply", "operation")
	code, stdout, stderr = nativefixture.InvokeRecoveryCommand(t, fixture, "none", append(selected, "--json")...)
	if code != 1 || stderr != "" {
		t.Fatalf("write did not honor the interrupted operation: %d\n%s%s", code, stdout, stderr)
	}
	clijson.DecodeFailure(t, stdout, "apply", "operation")
	testkit.AssertFileContent(t, fixture.Destination, later)

	nativefixture.RequireRecoveryDryRun(t, fixture, "needs_rollback")
	nativefixture.RunRecoveryCommand(t, fixture, "none", "recover", "--yes")
	nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, fixture.Destination),
		"model='before-model'\nappearance='after-interruption'\n", true)
	if !reflect.DeepEqual(before, nativefixture.SnapshotRecoveryPaths(t, fixture.Paths.StatefilePath)) {
		t.Fatal("recovery changed the installed baselines")
	}

	nativefixture.RunRecoveryCommand(t, fixture, "none", selected...)
	requireApplySelectionDrift(t, fixture.Manifest, "appearance")
}
