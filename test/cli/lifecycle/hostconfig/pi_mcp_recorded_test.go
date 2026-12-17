package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

const piMCPWireContract = "pi-shared-mcp-stdio-v1"

const recordedAdapterRecipe = `
[[extension]]
id = "tools"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "npm:pi-mcp-adapter@^2.13.0" }
`

const piMCPPreferences = `
[[agent_config]]
id = "pi-mcp-preferences"
targets = ["pi"]
scope = "project"
path = "settings.json"
source = "./prefs.json"
ownership = "keys"
`

// testdata/pi-mcp was produced by 2c30eb28 with lock, apply --yes --manage-existing
// and status --check. Native and shared used their explicit backend; Adapter used
// omission and an already installed package. Only the temporary owner's path
// evidence is substituted. Start with the removed declaration key already gone.
func recordedPiMCPProject(t *testing.T, fixture string) mcpCLIProject {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nativefixture.RecoveryEnvironment(t, root, true)
	t.Setenv("PATH", t.TempDir())
	workspace := filepath.Join(root, "workspace")
	p := mcpCLIProject{root: workspace, manifestPath: filepath.Join(workspace, "daem.toml"), lockfilePath: filepath.Join(workspace, "daem.lock.toml")}
	manifest := strings.Replace(piMCPManifest("project"), "context7", "good", 1)
	config := fixture
	if strings.HasPrefix(fixture, "adapter") {
		manifest = strings.Replace(manifest, "\n[[mcp_server]]", recordedAdapterRecipe+"\n[[mcp_server]]", 1)
		testkit.WriteFile(t, workspace, ".pi/settings.json", `{"packages":["npm:pi-mcp-adapter@^2.13.0"]}`+"\n")
		testkit.WriteFile(t, workspace, ".pi/npm/node_modules/pi-mcp-adapter/package.json", `{"name":"pi-mcp-adapter","version":"2.15.0"}`+"\n")
	}
	if fixture == "native-settings" {
		config = "native"
		testkit.WriteFile(t, workspace, "prefs.json", `{"theme":"before"}`)
		// Establish the independent settings claim and document binding at this path.
		testkit.WriteFile(t, workspace, "daem.toml", "version = 1\ntargets = [\"pi\"]\n"+piMCPPreferences)
		runMCPLock(t, p)
		runMCPCLIExpect(t, 0, "seed settings ownership", "apply", "--yes", "--manifest", p.manifestPath)
		manifest += piMCPPreferences
	} else if fixture != "native-two" {
		testkit.WriteFile(t, workspace, "daem.lock.toml", recordedPiMCPFile(t, fixture+".lock.toml"))
	}
	testkit.WriteFile(t, workspace, "daem.toml", manifest)
	testkit.WriteFile(t, workspace, ".pi/mcp.json", recordedPiMCPFile(t, config+".mcp.json"))
	writeRecordedPiMCPState(t, p, fixture)
	return p
}

func recordedPiMCPFile(t *testing.T, name string) string {
	t.Helper()
	return string(testkit.ReadFile(t, filepath.Join("testdata", "pi-mcp", name)))
}

func writeRecordedPiMCPState(t *testing.T, p mcpCLIProject, fixture string) {
	t.Helper()
	statePath := filepath.Join(p.root, ".daem/state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	ref := testkit.MustObservedPathReference(t, statePath)
	quote := func(value string) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	state := strings.NewReplacer(
		`"$key"`, quote(ref.Identity().Key()),
		`"$semantics_witness"`, quote(ref.Identity().Witness()),
		`"$locator"`, quote(ref.Locator()),
		`"$manifest"`, quote(p.manifestPath),
	).Replace(recordedPiMCPFile(t, fixture+".state.json"))
	testkit.WriteFile(t, p.root, ".daem/state.json", strings.TrimSuffix(state, "\n"))
	if _, err := statefile.Load(t.Context(), statePath); err != nil {
		t.Fatal(err)
	}
}

func assertPiMCPSettled(t *testing.T, p mcpCLIProject) {
	t.Helper()
	statePath := filepath.Join(p.root, ".daem/state.json")
	state, err := statefile.LoadOptional(t.Context(), statePath)
	if err != nil {
		t.Fatal(err)
	}
	rows := state.ManagedAggregates()
	if len(rows) != 1 || rows[0].Subject().Key() != "good" || rows[0].Contribution().CodecContractID() != piMCPWireContract {
		t.Fatalf("unexpected surviving management: %+v", rows)
	}
	priorState := string(testkit.ReadFile(t, statePath))
	configPath := filepath.Join(p.root, ".pi/mcp.json")
	config := string(testkit.ReadFile(t, configPath))
	retry := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "settled retry", "apply", "--yes", "--json", "--manifest", p.manifestPath)))
	if retry.ActionCount != 0 || len(retry.HostRouteAttempts) != 0 {
		t.Fatalf("settled retry repeated work: %+v", retry)
	}
	runMCPCLIExpect(t, 0, "current entry", "status", "--check", "--manifest", p.manifestPath)
	testkit.AssertFileContent(t, configPath, config)
	testkit.AssertFileContent(t, statePath, priorState)
}

func TestPiMCPRecordedContractComparison(t *testing.T) {
	for _, test := range []struct{ fixture, contract string }{
		{"adapter", "pi-mcp-adapter-stdio-v1"}, {"native", "pi-native-mcp-stdio-v1"}, {"shared", piMCPWireContract},
	} {
		t.Run(test.fixture, func(t *testing.T) {
			p := recordedPiMCPProject(t, test.fixture)
			lock := string(testkit.ReadFile(t, p.lockfilePath))
			statePath := filepath.Join(p.root, ".daem/state.json")
			priorState := string(testkit.ReadFile(t, statePath))
			configPath := filepath.Join(p.root, ".pi/mcp.json")
			config := string(testkit.ReadFile(t, configPath))
			comparison := clijson.DecodeLock(t, []byte(runMCPCLIExpect(t, 0, "compare recorded lock", "lock", "--manifest", p.manifestPath, "--dry-run", "--json")))
			if comparison.PreviousStatus != "comparable" || comparison.ChangeCounts == nil {
				t.Fatalf("recorded lock not comparable: %+v", comparison)
			}
			if test.contract == piMCPWireContract {
				if comparison.HasChanges == nil || *comparison.HasChanges || comparison.ChangeCounts.Changed != 0 {
					t.Fatal("current format unexpectedly changed")
				}
				assertPiMCPSettled(t, p)
			} else {
				if comparison.ChangeCounts.Changed != 1 {
					t.Fatalf("unexpected lock delta: %+v", comparison)
				}
				var found bool
				for _, change := range comparison.SubjectChanges {
					if change.Subject.Name == "good" && change.Status == "changed" &&
						change.Before != nil && change.Before.Realization != nil && change.Before.Realization.AdapterContractVersion == test.contract &&
						change.After != nil && change.After.Realization != nil && change.After.Realization.AdapterContractVersion == piMCPWireContract {
						found = true
					}
				}
				if !found {
					t.Fatalf("missing stored-to-current contract change: %+v", comparison.SubjectChanges)
				}
				code, out, errOut := testkit.RunCapturedCLI("apply", "--manifest", p.manifestPath, "--yes", "--ignore")
				guidance := strings.ToLower(out + errOut)
				if code == 0 || !strings.Contains(guidance, "lock") || !strings.Contains(guidance, "pi") ||
					(!strings.Contains(guidance, "file") && !strings.Contains(guidance, "mcp.json")) ||
					(!strings.Contains(guidance, "package") && !strings.Contains(guidance, "extension")) {
					t.Fatalf("missing Pi relock guidance: %d %s", code, guidance)
				}
			}
			testkit.AssertFileContent(t, p.lockfilePath, lock)
			testkit.AssertFileContent(t, statePath, priorState)
			testkit.AssertFileContent(t, configPath, config)
		})
	}
}

func TestPiMCPRecordedLockRejectsInconsistentEvidence(t *testing.T) {
	p := recordedPiMCPProject(t, "adapter")
	lock := string(testkit.ReadFile(t, p.lockfilePath))
	if _, err := lockfile.Load(t.Context(), p.lockfilePath); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"pi-mcp-adapter-stdio.project.write_projection", "pi-shared-mcp-stdio.project.write_projection"},
		{"%22mcp-client%22", "%22unrelated%22"},
		{`codec_contract = "pi-mcp-adapter-stdio-v1"`, `codec_contract = "pi-shared-mcp-stdio-v1"`},
	} {
		damaged := strings.Replace(lock, pair[0], pair[1], 1)
		testkit.WriteFile(t, p.root, "daem.lock.toml", damaged)
		if _, err := lockfile.Load(t.Context(), p.lockfilePath); err == nil {
			t.Fatalf("accepted inconsistent evidence for %s", pair[0])
		}
		if code, out, errOut := runMCPCLI(t, "lock", "--manifest", p.manifestPath); code == 0 {
			t.Fatalf("rewrote inconsistent lock: %s %s", out, errOut)
		}
		testkit.AssertFileContent(t, p.lockfilePath, damaged)
	}
}

func TestPiMCPReleasedLockReplacementIsOpaque(t *testing.T) {
	p := newMCPCLIProject(t)
	legacy := readRepoFile(t, "internal", "realization", "lockfile", "testdata", "v0.7.2-mcp-order-and-skills.lock.toml")
	testkit.WriteFile(t, p.root, "daem.lock.toml", string(legacy))
	testkit.WriteFile(t, p.root, "daem.toml", piMCPManifest("project"))
	if _, err := lockfile.Load(t.Context(), p.lockfilePath); err != nil {
		t.Fatal(err)
	}
	preview := clijson.DecodeLock(t, []byte(runMCPCLIExpect(t, 0, "preview legacy replacement", "lock", "--dry-run", "--json", "--manifest", p.manifestPath)))
	if preview.PreviousStatus != "legacy" || preview.ChangeCounts != nil || len(preview.SubjectChanges) != 0 || !bytes.Equal(legacy, testkit.ReadFile(t, p.lockfilePath)) {
		t.Fatalf("opaque replacement compared or changed old data: %+v", preview)
	}
}

func TestPiMCPRecordedStateRejectsMismatchedCodec(t *testing.T) {
	p := recordedPiMCPProject(t, "adapter")
	statePath := filepath.Join(p.root, ".daem/state.json")
	prior := string(testkit.ReadFile(t, statePath))
	configPath := filepath.Join(p.root, ".pi/mcp.json")
	config := string(testkit.ReadFile(t, configPath))
	runMCPLock(t, p)
	for _, codec := range []string{"pi-native-mcp-stdio-v1", piMCPWireContract, "unknown-v1"} {
		corrupt := strings.Replace(prior, "pi-mcp-adapter-stdio-v1", codec, 1)
		testkit.WriteFile(t, p.root, ".daem/state.json", corrupt)
		if _, err := statefile.Load(t.Context(), statePath); err == nil {
			t.Fatalf("accepted mismatched codec %q", codec)
		}
		runMCPCLIExpect(t, 1, "reject damaged management without repair", "apply", "--yes", "--ignore", "--manifest", p.manifestPath, "--json")
		testkit.AssertFileContent(t, statePath, corrupt)
		testkit.AssertFileContent(t, configPath, config)
	}
}
