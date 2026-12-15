package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	clipresent "github.com/isty2e/daem/internal/cli/present"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/execcheck"
)

func TestRunUnmanageThenReleaseExtensionGivesUpExactGlobalClaimAndRetainsHostState(t *testing.T) {
	fixture := writeCLIClaudeGlobalExtensionCarrierLockFixture(t)
	writeCLIClaudeGlobalManagedCarrierState(t, fixture)
	hostRoot, retainedFiles := writeCLIUnmanageHostInventory(t)
	t.Setenv("CLAUDE_CONFIG_DIR", hostRoot)
	canary := execcheck.New(t, "claude")
	statefilePath := filepath.Join(fixture.root, ".daem", "state.json")
	stateBefore := testkit.ReadFile(t, statefilePath)
	manifestBefore := testkit.ReadFile(t, fixture.manifestPath)
	lockfileBefore := testkit.ReadFile(t, fixture.lockfilePath)
	if claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath); len(claims) != 1 {
		t.Fatalf("claims before unmanage = %#v, want one", claims)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"unmanage", "extension", "context7-global",
		"--manifest", fixture.manifestPath,
		"--target", "claude-code",
		"--scope", "global",
		"--dry-run",
		"--json",
	}, &stdout, &stderr)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("dry-run exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	dryRun := clijson.DecodeManifestAuthoring(t, stdout.Bytes())
	assertCLIUnmanageJSON(t, dryRun, "dry-run", "proposed", "would_write")
	testkit.AssertFileContent(t, fixture.manifestPath, string(manifestBefore))
	testkit.AssertFileContent(t, fixture.lockfilePath, string(lockfileBefore))
	testkit.AssertFileContent(t, statefilePath, string(stateBefore))
	if claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath); len(claims) != 1 {
		t.Fatalf("claims after dry-run = %#v, want one", claims)
	}
	assertRetainedClaudePluginFiles(t, hostRoot, retainedFiles)
	execcheck.AssertClean(t, canary, "unmanage dry-run")

	stdout.Reset()
	stderr.Reset()
	exitCode = testkit.RunVerboseCLI([]string{
		"unmanage", "extension", "context7-global",
		"--manifest", fixture.manifestPath,
		"--target", "claude-code",
		"--scope", "global",
		"--json",
	}, &stdout, &stderr)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("write exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	written := clijson.DecodeManifestAuthoring(t, stdout.Bytes())
	assertCLIUnmanageJSON(t, written, "write", "written", "written")
	normalized, err := declarationmanifest.Decode(testkit.ReadFile(t, fixture.manifestPath))
	if err != nil {
		t.Fatalf("decode manifest after unmanage: %v", err)
	}
	if len(normalized.Extensions()) != 1 || len(normalized.ManagedExtensions()) != 0 {
		t.Fatal("exclusion did not preserve the inactive extension")
	}
	locked, err := lockfile.Load(t.Context(), fixture.lockfilePath)
	if err != nil {
		t.Fatalf("load lockfile after unmanage: %v", err)
	}
	if len(locked.Locked.Subjects()) != 0 {
		t.Fatalf("locked subjects after unmanage = %#v, want none", locked.Locked.Subjects())
	}
	assertUnmanageSnapshotUnchanged(t, statefilePath, stateBefore)
	releaseGlobalExtension(t, fixture.manifestPath)
	if claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath); len(claims) != 0 {
		t.Fatalf("claims after unmanage = %#v, want none", claims)
	}
	assertRetainedClaudePluginFiles(t, hostRoot, retainedFiles)
	execcheck.AssertClean(t, canary, "unmanage write")
}

func TestRunUnmanageExtensionReleasesClaimAfterManualManifestOmission(t *testing.T) {
	fixture := writeCLIClaudeGlobalExtensionCarrierLockFixture(t)
	writeCLIClaudeGlobalManagedCarrierState(t, fixture)
	hostRoot, retainedFiles := writeCLIUnmanageHostInventory(t)
	t.Setenv("CLAUDE_CONFIG_DIR", hostRoot)
	canary := execcheck.New(t, "claude")
	statefilePath := filepath.Join(fixture.root, ".daem", "state.json")
	stateBefore := testkit.ReadFile(t, statefilePath)

	manualManifest := "version = 1\ntargets = [\"claude-code\"]\n"
	testkit.WriteFile(t, fixture.root, "daem.toml", manualManifest)
	runExtensionAuthoringLock(t, fixture.manifestPath, fixture.lockfilePath)
	manifestBefore := testkit.ReadFile(t, fixture.manifestPath)
	lockfileBefore := testkit.ReadFile(t, fixture.lockfilePath)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"unmanage", "extension", "context7-global",
		"--manifest", fixture.manifestPath,
		"--target", "claude-code",
		"--scope", "global",
		"--json",
	}, &stdout, &stderr)
	if exitCode != 0 || stderr.Len() != 0 {
		t.Fatalf("write exitCode=%d stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	written := clijson.DecodeManifestAuthoring(t, stdout.Bytes())
	assertCLIUnmanageJSON(t, written, "write", "written", "unchanged")
	if bytes.Equal(testkit.ReadFile(t, fixture.manifestPath), manifestBefore) {
		t.Fatal("did not record explicit exclusion")
	}
	releaseGlobalExtension(t, fixture.manifestPath)
	testkit.AssertFileContent(t, fixture.lockfilePath, string(lockfileBefore))
	assertUnmanageSnapshotUnchanged(t, statefilePath, stateBefore)
	if claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath); len(claims) != 0 {
		t.Fatalf("claims after manual-omission unmanage = %#v, want none", claims)
	}
	assertRetainedClaudePluginFiles(t, hostRoot, retainedFiles)
	execcheck.AssertClean(t, canary, "manual-omission unmanage")
}

func assertUnmanageSnapshotUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	previous, err := statefile.DecodePersistedFacts(t.Context(), before)
	if err != nil {
		t.Fatal(err)
	}
	current, err := statefile.Load(t.Context(), path)
	if err != nil || !current.Equal(previous) {
		t.Fatal("unmanage changed logical State", err)
	}
}

func assertCLIUnmanageJSON(
	t *testing.T,
	payload clipresent.ManifestAuthoringJSONOutput,
	mode string,
	policy, lockStatus string,
) {
	t.Helper()
	if payload.Command != "unmanage" ||
		payload.Mode != mode ||
		payload.Operation != "unmanage" ||
		len(payload.Changes) != 1 {
		t.Fatalf("payload = %#v, want one %s unmanage change", payload, mode)
	}
	change := payload.Changes[0]
	if change.ResourceID != "extension/context7-global" ||
		change.Resource.Kind != "extension" ||
		change.Resource.Name != "context7-global" ||

		change.Target != "claude-code" ||
		change.Scope != "global" {
		t.Fatalf("change = %#v, want exact global unmanage result", change)
	}
	if payload.Management != "unchanged" || payload.Host != "unchanged" || payload.Policy != policy || payload.Lockfile == nil || payload.Lockfile.Status != lockStatus {
		t.Fatalf("policy changed local management or misreported declarations: %+v", payload)
	}
}

func releaseGlobalExtension(t *testing.T, manifest string) {
	t.Helper()
	before := testkit.ReadFile(t, manifest)
	for _, flag := range []string{"--dry-run", "--yes"} {
		if len(loadCLIGlobalCarrierClaims(t, manifest)) != 1 {
			t.Fatal("lost the claim before approval")
		}
		code, out, errOut := testkit.RunCapturedCLI("release", "extension", "context7-global", "--manifest", manifest, flag, "--json")
		if code != 0 || errOut != "" || !strings.Contains(out, "context7-global") {
			t.Fatalf("release %s: %d %s %s", flag, code, out, errOut)
		}
		testkit.AssertFileContent(t, manifest, string(before))
	}
}

func writeCLIUnmanageHostInventory(t *testing.T) (string, map[string]string) {
	t.Helper()
	hostRoot := filepath.Join(t.TempDir(), "claude-host")
	files := map[string]string{
		"plugins/installed_plugins.json":               `{"version":2,"plugins":{"context7":[]}}`,
		"plugins/cache/context7/package.json":          `{"name":"context7","version":"1.0.0"}`,
		"plugins/data/context7/retained-state.json":    `{"keep":true}`,
		"credentials/context7.json":                    `{"token":"must-stay"}`,
		"trust/context7.json":                          `{"approved":true}`,
		"sessions/context7/current/session-state.json": `{"session":"host-owned"}`,
	}
	for path, content := range files {
		testkit.WriteFile(t, hostRoot, path, content)
	}
	return hostRoot, files
}

func TestRunUnmanageExtensionAlreadyAbsentLeavesAllOwnersUnchanged(t *testing.T) {
	fixture := writeCLIClaudeGlobalExtensionCarrierLockFixture(t)
	testkit.WriteFile(
		t,
		fixture.root,
		"daem.toml",
		"version = 1\ntargets = [\"claude-code\"]\n",
	)
	runExtensionAuthoringLock(t, fixture.manifestPath, fixture.lockfilePath)
	manifestBefore := testkit.ReadFile(t, fixture.manifestPath)
	lockfileBefore := testkit.ReadFile(t, fixture.lockfilePath)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := testkit.RunVerboseCLI([]string{
		"unmanage", "extension", "context7-global",
		"--manifest", fixture.manifestPath,
		"--target", "claude-code",
		"--scope", "global",
	}, &stdout, &stderr)
	if exitCode != 0 || !strings.Contains(stdout.String(), "policy written") {
		t.Fatalf("explicit exclusion refused: %d %s", exitCode, stderr.String())
	}
	after := testkit.ReadFile(t, fixture.manifestPath)
	if bytes.Equal(manifestBefore, after) {
		t.Fatal("missing policy")
	}
	code, message, problem := testkit.RunCapturedCLI("release", "extension/context7-global", "--manifest", fixture.manifestPath, "--yes")
	if code != 0 || !strings.Contains(message, "No local management changes needed") {
		t.Fatalf("no-op release: %d %s %s", code, message, problem)
	}
	testkit.AssertFileContent(t, fixture.manifestPath, string(after))
	testkit.AssertFileContent(t, fixture.lockfilePath, string(lockfileBefore))
	if claims := loadCLIGlobalCarrierClaims(t, fixture.manifestPath); len(claims) != 0 {
		t.Fatalf("claims after already-absent unmanage = %#v, want none", claims)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, ".daem", "state.json")); !os.IsNotExist(err) {
		t.Fatalf("statefile stat error = %v, want absent", err)
	}
}
