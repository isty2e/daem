package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestPiMCPIndependentRelease(t *testing.T) {
	for _, test := range []struct {
		name, kind, id          string
		manual, lockless, apply bool
	}{
		{"old name without recipe or lock", "mcp-server", "my.demo", true, true, false},
		{"old name in apply", "mcp-server", "my.demo", true, false, true},
		{"old name policy edit", "mcp-server", "my.demo", false, false, false},
		{"package with stale lock", "extension", "tools", false, false, false},
		{"package without lock", "extension", "tools", false, true, false},
		{"package in apply", "extension", "tools", true, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := "adapter"
			server := test.kind == "mcp-server"
			if server {
				fixture = "adapter-two"
			}
			p := recordedPiMCPProject(t, fixture)
			before := map[string]string{}
			for _, file := range []string{".pi/mcp.json", ".pi/settings.json", ".pi/npm/node_modules/pi-mcp-adapter/package.json"} {
				path := filepath.Join(p.root, file)
				before[path] = string(testkit.ReadFile(t, path))
			}
			assertHostUnchanged := func() {
				t.Helper()
				for path, content := range before {
					testkit.AssertFileContent(t, path, content)
				}
			}
			statePath := filepath.Join(p.root, ".daem/state.json")
			oldState := string(testkit.ReadFile(t, statePath))
			oldLock := string(testkit.ReadFile(t, p.lockfilePath))
			if test.lockless {
				if err := os.Remove(p.lockfilePath); err != nil {
					t.Fatal(err)
				}
			}
			unit := []string{test.kind, test.id, "--target", "pi", "--scope", "project", "--manifest", p.manifestPath, "--json"}
			resource := test.kind + "/" + test.id
			text := string(testkit.ReadFile(t, p.manifestPath))
			if test.manual {
				testkit.WriteFile(t, p.root, "daem.toml", text+`
[[unmanaged]]
resources = ["`+resource+`"]
targets = ["pi"]
scope = "project"
`)
			} else {
				if server {
					_, recipe, _ := strings.Cut(text, "[[mcp_server]]")
					text += "\n[[mcp_server]]" + strings.Replace(recipe, "good", test.id, 1)
					testkit.WriteFile(t, p.root, "daem.toml", text)
				}
				policy := append([]string{"unmanage"}, unit...)
				for _, preview := range []bool{true, false} {
					args := policy
					if preview {
						args = append(args, "--dry-run")
					}
					result := clijson.DecodeManifestAuthoring(t, []byte(runMCPCLIExpect(t, 0, "exclude a single binding", args...)))
					if result.Host != "unchanged" || result.Management != "unchanged" || len(result.Changes) != 1 || result.Changes[0].ResourceID != resource || result.NeedsLock == nil || !*result.NeedsLock {
						t.Fatalf("expected policy edit requiring relock: %+v", result)
					}
					if preview {
						testkit.AssertFileContent(t, p.manifestPath, text)
					}
				}
			}
			assertHostUnchanged()
			testkit.AssertFileContent(t, statePath, oldState)
			if test.lockless {
				testkit.AssertPathMissing(t, p.lockfilePath)
			} else {
				testkit.AssertFileContent(t, p.lockfilePath, oldLock)
			}
			checkInventory := func(subjects ...string) {
				t.Helper()
				hosts := []string{filepath.Join(p.root, ".pi/mcp.json"), filepath.Join(p.root, ".pi/settings.json")}
				requireInventory(t, inventoryAt(t, p, hosts), subjects, nil, nil)
			}
			const good = "projection/pi.project.mcp-server/good"
			if server && !test.apply && !test.lockless {
				checkInventory(good, "projection/pi.project.mcp-server/my.demo")
			}
			if !server && !test.lockless && !test.apply {
				runMCPCLIExpect(t, 1, "old plan cannot release package and publish server", "apply", "--yes", "--json", "--manifest", p.manifestPath)
				testkit.AssertFileContent(t, statePath, oldState)
				assertHostUnchanged()
			}
			if !test.apply {
				release := append([]string{"release"}, unit...)
				preview := clijson.DecodePlan(t, []byte(runMCPCLIExpect(t, 0, "inspect handoff", append(release, "--dry-run")...)))
				if preview.Handoff == nil || !preview.Handoff.ChangeRequired || !slices.Equal(preview.Handoff.Resources, []string{resource}) {
					t.Fatalf("wrong handoff: %+v", preview)
				}
				testkit.AssertFileContent(t, statePath, oldState)
				for _, required := range []bool{true, false} {
					result := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "standalone handoff", append(release, "--yes")...)))
					if result.Handoff == nil || result.Handoff.ChangeRequired != required || len(result.HostRouteAttempts) != 0 || (!required && result.ActionCount != 0) {
						t.Fatalf("unexpected release: %+v", result)
					}
					assertHostUnchanged()
				}
				if test.lockless {
					testkit.AssertPathMissing(t, p.lockfilePath)
				} else {
					testkit.AssertFileContent(t, p.lockfilePath, oldLock)
				}
				if server && !test.lockless {
					checkInventory(good)
				}
				assertPiMCPReleaseState(t, statePath, server, "pi-mcp-adapter-stdio-v1")
			}
			runMCPLock(t, p)
			if server && test.apply {
				checkInventory(good, "projection/pi.project.mcp-server/my.demo")
			}
			locked := string(testkit.ReadFile(t, p.lockfilePath))
			if strings.Contains(locked, "mcp_provider_contribution") || strings.Contains(locked, "extension:tools") != server || strings.Contains(locked, "mcp_server:my.demo") {
				t.Fatalf("wrong selection after release: %s", locked)
			}
			result := clijson.DecodeApplyResult(t, []byte(runMCPCLIExpect(t, 0, "reconcile surviving server", "apply", "--manifest", p.manifestPath, "--yes", "--json")))
			if result.HasErrors || len(result.HostRouteAttempts) != 0 {
				t.Fatalf("release attempted package work: %+v", result)
			}
			assertPiMCPReleaseState(t, statePath, server, piMCPWireContract)
			assertPiMCPSettled(t, p)
			assertHostUnchanged()
		})
	}
}

func assertPiMCPReleaseState(t *testing.T, path string, keepPackage bool, contract string) {
	t.Helper()
	state, err := statefile.LoadOptional(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	rows := state.ManagedAggregates()
	wantClaims := 0
	if keepPackage {
		wantClaims = 1
	}
	if len(state.ManagedCarrierClaims()) != wantClaims || len(rows) != 1 || rows[0].Subject().Key() != "good" || string(rows[0].Contribution().CodecContractID()) != contract {
		t.Fatalf("handoff crossed authority: claims=%v aggregates=%v", state.ManagedCarrierClaims(), rows)
	}
}

func TestPiMCPPackageReleaseDoesNotTransferAClaim(t *testing.T) {
	const exclusion = `
[[unmanaged]]
resources = ["extension/tools"]
targets = ["pi"]
scope = "project"
`
	withoutPackage := func(p mcpCLIProject) string {
		return strings.Replace(string(testkit.ReadFile(t, p.manifestPath)), recordedAdapterRecipe, "", 1) + exclusion
	}
	replacement := strings.Replace(recordedAdapterRecipe, `id = "tools"`, `id = "replacement"`, 1)
	// Neither changing the extension ID nor spelling another compatible selector
	// frees this package for a new claim in the same release.
	different := strings.Replace(replacement, "^2.13.0", "2.15.0", 1)
	for _, test := range []struct{ name, recipe string }{{"exact", replacement}, {"different", different}} {
		t.Run("overlap/"+test.name, func(t *testing.T) {
			p := recordedPiMCPProject(t, "adapter")
			statePath := filepath.Join(p.root, ".daem/state.json")
			state := string(testkit.ReadFile(t, statePath))
			text := withoutPackage(p)
			testkit.WriteFile(t, p.root, "daem.toml", text+test.recipe)
			runMCPLock(t, p)
			runMCPCLIExpect(t, 1, "prevent a same-package takeover", "apply", "--yes", "--manage-existing", "--manifest", p.manifestPath, "--json")
			testkit.AssertFileContent(t, statePath, state)

			runMCPCLIExpect(t, 0, "release only the old ID with replacement locked", "release", "extension", "tools", "--target", "pi", "--scope", "project", "--manifest", p.manifestPath, "--yes", "--json")
			assertPiMCPReleaseState(t, statePath, false, "pi-mcp-adapter-stdio-v1")
		})
	}
	t.Run("separate adoption", func(t *testing.T) {
		p := recordedPiMCPProject(t, "adapter")
		text := withoutPackage(p)
		statePath := filepath.Join(p.root, ".daem/state.json")
		configPath := filepath.Join(p.root, ".pi/mcp.json")
		config := string(testkit.ReadFile(t, configPath))
		settingsPath := filepath.Join(p.root, ".pi/settings.json")
		settings := string(testkit.ReadFile(t, settingsPath))
		testkit.WriteFile(t, p.root, "daem.toml", text)
		runMCPCLIExpect(t, 0, "release by recorded ID", "release", "extension", "tools", "--target", "pi", "--scope", "project", "--manifest", p.manifestPath, "--yes", "--json")
		assertPiMCPReleaseState(t, statePath, false, "pi-mcp-adapter-stdio-v1")
		runMCPLock(t, p)
		runMCPCLIExpect(t, 0, "settle the server independently", "apply", "--yes", "--manifest", p.manifestPath, "--json")
		for _, test := range []struct {
			recipe string
			code   int
		}{{different, 1}, {replacement, 0}} {
			testkit.WriteFile(t, p.root, "daem.toml", text+test.recipe)
			runMCPLock(t, p)
			runMCPCLIExpect(t, test.code, "adoption requires exact stored source", "adopt", "extension", "replacement", "--manifest", p.manifestPath, "--yes", "--json")
			assertPiMCPReleaseState(t, statePath, test.code == 0, piMCPWireContract)
		}
		testkit.AssertFileContent(t, configPath, config)
		testkit.AssertFileContent(t, settingsPath, settings)
	})
}
