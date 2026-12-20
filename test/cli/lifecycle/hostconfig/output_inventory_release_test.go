package cli_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

const (
	inventoryOther = `
[[mcp_server]]
name = "other"
targets = ["opencode"]
scope = "project"
transport = "stdio"
command = "other-server"
`
	inventoryPrefs = `
[[agent_config]]
id = "prefs"
targets = ["pi"]
scope = "project"
path = "prefs"
source = "./prefs.json"
syntax = "json"
ownership = "keys"
`
	excludeTheme = `
[[unmanaged]]
resources = ["agent-config/prefs"]
targets = ["pi"]
scope = "project"
keys = ["/theme"]
`
	excludePiServer = `
[[unmanaged]]
resources = ["mcp-server/context7"]
targets = ["pi"]
scope = "project"
`
)

type inventoryRow struct {
	Subject    string
	Path       string
	ResourceID string   `json:"resource_id"`
	Key        []string `json:"key_path"`
	Reason     string
	Detail     string
}

type inventoryReport struct {
	Version                     int `json:"schema_version"`
	ManagedCount                int `json:"managed_count"`
	UnmanagedCount              int `json:"unmanaged_count"`
	BlockedCount                int `json:"blocked_count"`
	Managed, Unmanaged, Blocked []inventoryRow
}

func inspectOutputs(t *testing.T, p mcpCLIProject, hostFiles []string, wantExit int, options ...string) string {
	t.Helper()
	paths, err := daempaths.Resolve(p.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	watched := append([]string{paths.ManifestPath, paths.LockfilePath, paths.StatefilePath, paths.OwnershipRegistryPath}, hostFiles...)
	before := nativefixture.SnapshotRecoveryPaths(t, watched...)
	args := append([]string{"list", "outputs", "--manifest", p.manifestPath}, options...)
	out := runMCPCLIExpect(t, wantExit, "inspect without releasing or adopting", args...)
	if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, watched...)) {
		t.Fatal("list outputs changed inputs, management or host files")
	}
	return out
}

func inventoryAt(t *testing.T, p mcpCLIProject, hostFiles []string, options ...string) inventoryReport {
	t.Helper()
	out := inspectOutputs(t, p, hostFiles, 0, append(options, "--json")...)
	var report inventoryReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Version != 9 || report.ManagedCount != len(report.Managed) || report.UnmanagedCount != len(report.Unmanaged) || report.BlockedCount != len(report.Blocked) {
		t.Fatalf("invalid inventory counts or version: %s", out)
	}
	return report
}

func inventorySubjects(rows []inventoryRow) []string {
	var ids []string
	for _, row := range rows {
		switch {
		case len(row.Key) != 0:
			ids = append(ids, row.Path+":"+strings.Join(row.Key, "/"))
		case row.ResourceID != "":
			ids = append(ids, row.ResourceID)
		default:
			ids = append(ids, row.Subject)
		}
	}
	return ids
}

func requireInventory(t *testing.T, got inventoryReport, managed, unmanaged, blocked []string) {
	t.Helper()
	if !slices.Equal(inventorySubjects(got.Managed), managed) || !slices.Equal(inventorySubjects(got.Unmanaged), unmanaged) || !slices.Equal(inventorySubjects(got.Blocked), blocked) {
		t.Fatalf("inventory = %+v; want managed %v, unmanaged %v, blocked %v", got, managed, unmanaged, blocked)
	}
}

func TestListOutputsPendingMCPRelease(t *testing.T) {
	p := newMCPCLIProject(t)
	testkit.WriteFile(t, p.root, "daem.toml", strings.Replace(piMCPManifest("project"), `["pi"]`, `["pi","opencode"]`, 1)+inventoryOther)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install", "apply", "--manifest", p.manifestPath, "--yes")
	hosts := []string{filepath.Join(p.root, ".pi/mcp.json"), filepath.Join(p.root, "opencode.json")}
	live := string(testkit.ReadFile(t, hosts[0]))
	const pi = "projection/pi.project.mcp-server/context7"
	const other = "projection/opencode.project.mcp-server/other"
	check := func(ids ...string) {
		t.Helper()
		requireInventory(t, inventoryAt(t, p, hosts), ids, nil, nil)
		out := inspectOutputs(t, p, hosts, 0)
		for _, id := range []string{pi, other} {
			if strings.Contains(out, id) != slices.Contains(ids, id) {
				t.Fatalf("expected %v in text report: %s", ids, out)
			}
		}
	}
	check(other, pi)
	unit := []string{"mcp-server", "context7", "--target", "pi", "--scope", "project", "--manifest", p.manifestPath}
	runMCPCLIExpect(t, 0, "exclude", append([]string{"unmanage"}, unit...)...)
	requireInventory(t, inventoryAt(t, p, hosts, "--target", "opencode"), []string{other}, nil, nil)
	requireInventory(t, inventoryAt(t, p, hosts, "--target", "pi"), []string{pi}, nil, nil)
	check(other, pi)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "assess release", "status", "--manifest", p.manifestPath, "--json")
	check(other, pi)
	runMCPCLIExpect(t, 0, "release", append([]string{"release", "--yes"}, unit...)...)
	check(other)
	testkit.AssertFileContent(t, hosts[0], live)
}

func TestListOutputsExclusionsOutliveRecords(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.RecoveryEnvironment(t, t.TempDir(), true)
	manifest := piMCPManifest("project") + inventoryPrefs
	testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"dark","model":"other"}`)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install", "apply", "--manifest", p.manifestPath, "--yes")
	hosts := []string{filepath.Join(p.root, ".pi/prefs"), filepath.Join(p.root, ".pi/mcp.json")}
	testkit.WriteFile(t, p.root, "daem.toml", manifest+excludeTheme+excludePiServer)
	runMCPCLIExpect(t, 1, "ordinary apply needs a current lock", "apply", "--yes", "--manifest", p.manifestPath, "--json")
	const pi = "projection/pi.project.mcp-server/context7"
	const model = ".pi/prefs:model"
	runMCPCLIExpect(t, 0, "release key", "release", "agent-config", "prefs", "--key", "/theme", "--manifest", p.manifestPath, "--yes")
	requireInventory(t, inventoryAt(t, p, hosts), []string{pi, model}, nil, nil)
	runMCPCLIExpect(t, 0, "release server", "release", "mcp-server", "context7", "--manifest", p.manifestPath, "--yes")
	before := inventoryAt(t, p, hosts)
	requireInventory(t, before, []string{model}, nil, nil)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	requireInventory(t, inventoryAt(t, p, hosts), []string{model}, []string{pi, ".pi/prefs:theme"}, nil)

	testkit.WriteFile(t, p.root, "daem.toml", manifest+excludeTheme+excludePiServer)
	runMCPLock(t, p)
	if err := os.Remove(filepath.Join(p.root, "prefs.json")); err != nil {
		t.Fatal(err)
	}
	if after := inventoryAt(t, p, hosts); !reflect.DeepEqual(before, after) {
		t.Fatalf("dropping only excluded supply changed inventory:\n%+v\n%+v", before, after)
	}
}

const inventoryHeader = "version = 1\ntargets = [\"pi\"]\n"

func TestListOutputsSelectsOnlyActiveFrozenKeys(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.RecoveryEnvironment(t, t.TempDir(), true)
	const source = `{"a/b":"literal","a":{"b":"nested"}}`
	testkit.WriteFile(t, p.root, "prefs.json", source)
	testkit.WriteFile(t, p.root, ".pi/prefs", source)
	manifest := inventoryHeader + inventoryPrefs
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPLock(t, p)
	if err := os.Remove(filepath.Join(p.root, "prefs.json")); err != nil {
		t.Fatal(err)
	}
	hosts := []string{filepath.Join(p.root, ".pi/prefs")}
	exclude := strings.Replace(excludeTheme, "/theme", "/a~1b", 1)
	testkit.WriteFile(t, p.root, "daem.toml", manifest+exclude)
	report := inventoryAt(t, p, hosts)
	if len(report.Unmanaged) != 1 || !slices.Equal(report.Unmanaged[0].Key, []string{"a", "b"}) {
		t.Fatalf("literal slash exclusion removed the wrong key: %+v", report)
	}
	for _, inactive := range []string{
		manifest + strings.Split(exclude, "keys =")[0],
		strings.Replace(manifest, `path = "prefs"`, `path = "elsewhere"`, 1),
		strings.Replace(manifest, `syntax = "json"`, `syntax = "jsonc"`, 1),
	} {
		testkit.WriteFile(t, p.root, "daem.toml", inactive)
		requireInventory(t, inventoryAt(t, p, hosts), nil, nil, nil)
	}
}

func TestListOutputsUsesOnlyActiveVerifiableNativeLocations(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.RecoveryEnvironment(t, t.TempDir(), true)
	config := strings.NewReplacer("project", "global", "./prefs.json", filepath.Join(p.root, "prefs.json")).Replace(inventoryPrefs)
	exclude := strings.Replace(excludeTheme, "project", "global", 1)
	manifest := inventoryHeader + config
	testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"blue"}`)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPLock(t, p)
	owner := filepath.Join(t.TempDir(), "daem.toml")
	testkit.WriteFile(t, filepath.Dir(owner), "daem.toml", manifest)
	runMCPCLIExpect(t, 0, "lock other workspace", "lock", "--manifest", owner)
	runMCPCLIExpect(t, 0, "establish foreign claim", "apply", "--manifest", owner, "--yes")
	hosts := []string{filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "prefs")}
	testkit.WriteFile(t, p.root, "daem.toml", manifest+exclude)
	requireInventory(t, inventoryAt(t, p, hosts), nil, nil, nil)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	report := inventoryAt(t, p, hosts)
	if len(report.Blocked) != 1 || report.Blocked[0].Reason != "ownership_conflict" || !slices.Equal(report.Blocked[0].Key, []string{"theme"}) {
		t.Fatalf("reactivation did not restore the foreign claim: %+v", report)
	}

	testkit.WriteFile(t, p.root, "not-a-directory", "x")
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, "not-a-directory"))
	testkit.WriteFile(t, p.root, "daem.toml", manifest+exclude)
	requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	// The previous root's claim does not describe the new location.
	requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)
	requirePlanReason(t, settingPlan(t, p, 1, "status", "--check"), "missing_live_observation")
}

func TestListOutputsWholeDocumentSelection(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.RecoveryEnvironment(t, t.TempDir(), true)
	whole := strings.Replace(inventoryPrefs, `ownership = "keys"`, `ownership = "document"`, 1)
	moved := strings.Replace(whole, `path = "prefs"`, `path = "new"`, 1)
	other := strings.NewReplacer(`id = "prefs"`, `id = "other"`, `path = "prefs"`, `path = "other"`).Replace(inventoryPrefs)
	manifest := inventoryHeader + whole + other
	testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"blue"}`)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPLock(t, p)
	hosts := []string{filepath.Join(p.root, ".pi/prefs"), filepath.Join(p.root, ".pi/other")}
	testkit.WriteFile(t, p.root, ".pi/other", `{"theme":"blue"}`)
	if err := os.MkdirAll(hosts[0], 0o700); err != nil {
		t.Fatal(err)
	}

	// A directory at the obsolete file makes any accidental read observable.
	for _, active := range []string{"", other, moved + other, inventoryPrefs + other} {
		testkit.WriteFile(t, p.root, "daem.toml", inventoryHeader+active)
		var unmanaged []string
		if active != "" {
			unmanaged = []string{".pi/other:theme"}
		}
		requireInventory(t, inventoryAt(t, p, hosts), nil, unmanaged, nil)
	}
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	requireInventory(t, inventoryAt(t, p, hosts), nil, []string{".pi/other:theme"}, nil)
	if err := os.Remove(hosts[0]); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.root, ".pi/prefs", `{"theme":"blue"}`)
	testkit.WriteFile(t, p.root, "daem.toml", inventoryHeader+inventoryPrefs+other)
	requireInventory(t, inventoryAt(t, p, hosts), nil, []string{".pi/other:theme"}, nil)

	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPCLIExpect(t, 0, "install whole file", "apply", "--manifest", p.manifestPath, "--manage-existing", "--yes")

	// With the original lock, only the local record still requires prefs.
	changes := []string{inventoryPrefs, moved}
	for _, next := range changes {
		testkit.WriteFile(t, p.root, "daem.toml", inventoryHeader+next+other)
		report := inventoryAt(t, p, hosts)
		requireInventory(t, report, []string{".pi/other:theme", "agent-config/prefs"}, nil, nil)
		if report.Managed[1].Path != ".pi/prefs" {
			t.Fatalf("lost the recorded file after changing prefs to %s: %+v", next, report)
		}
	}

	if err := os.Remove(hosts[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(hosts[0], 0o700); err != nil {
		t.Fatal(err)
	}
	for _, next := range changes {
		testkit.WriteFile(t, p.root, "daem.toml", inventoryHeader+next+other)
		requireInventory(t, inventoryAt(t, p, hosts), []string{".pi/other:theme", "agent-config/prefs"}, nil, nil)
	}
}

func TestListOutputsPendingKeyGrammarChange(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.RecoveryEnvironment(t, t.TempDir(), true)
	manifest := strings.Replace(inventoryHeader, `["pi"]`, `["pi","opencode"]`, 1) + inventoryPrefs + inventoryOther
	testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"blue"}`)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	runMCPLock(t, p)
	runMCPCLIExpect(t, 0, "install json", "apply", "--manifest", p.manifestPath, "--yes")
	next := strings.Replace(manifest, `syntax = "json"`, `syntax = "jsonc"`, 1)
	testkit.WriteFile(t, p.root, "daem.toml", next)
	runMCPLock(t, p)
	hosts := []string{filepath.Join(p.root, ".pi/prefs"), filepath.Join(p.root, "opencode.json")}
	inspectOutputs(t, p, hosts, 1, "--json")
	testkit.WriteFile(t, p.root, "daem.toml", next+excludeTheme)
	requireInventory(t, inventoryAt(t, p, hosts), []string{"projection/opencode.project.mcp-server/other", ".pi/prefs:theme"}, nil, nil)
}

const inventoryPiSibling = `
[[mcp_server]]
name = "new_srv"
targets = ["pi"]
scope = "project"
transport = "stdio"
command = "new-server"
`

func TestListOutputsSeparatesLegacyPiSiblings(t *testing.T) {
	const good = "projection/pi.project.mcp-server/good"
	const other = "projection/pi.project.mcp-server/new_srv"
	for _, fixture := range []string{"native", "adapter"} {
		t.Run(fixture, func(t *testing.T) {
			p := recordedPiMCPProject(t, fixture)
			manifest := string(testkit.ReadFile(t, p.manifestPath))
			header, _, _ := strings.Cut(manifest, "[[mcp_server]]")
			exclude := strings.Replace(excludePiServer, "context7", "good", 1)
			hosts := []string{filepath.Join(p.root, ".pi/mcp.json"), filepath.Join(p.root, ".pi/settings.json")}
			original := string(testkit.ReadFile(t, hosts[0]))
			testkit.WriteFile(t, p.root, "daem.toml", manifest+inventoryPiSibling)
			runMCPLock(t, p)
			testkit.WriteFile(t, p.root, "daem.toml", manifest+inventoryPiSibling+exclude)
			requireInventory(t, inventoryAt(t, p, hosts), []string{good}, nil, nil)

			withNew := strings.Replace(original, `"good":`, `"new_srv":{"command":"new-server"},"good":`, 1)
			testkit.WriteFile(t, p.root, ".pi/mcp.json", withNew)
			requireInventory(t, inventoryAt(t, p, hosts), []string{good}, []string{other}, nil)
			testkit.WriteFile(t, p.root, "daem.toml", header+inventoryPiSibling)
			runMCPLock(t, p)
			requireInventory(t, inventoryAt(t, p, hosts), []string{good}, []string{other}, nil)
			runMCPCLIExpect(t, 1, "cannot retire and add in one write", "apply", "--dry-run", "--manifest", p.manifestPath, "--json")

			testkit.WriteFile(t, p.root, "daem.toml", manifest+inventoryPiSibling+exclude)
			requireInventory(t, inventoryAt(t, p, hosts), []string{good}, []string{other}, nil)
			runMCPCLIExpect(t, 0, "release old entry", "release", "mcp-server", "good", "--manifest", p.manifestPath, "--yes")
			requireInventory(t, inventoryAt(t, p, hosts), nil, []string{other}, nil)
			testkit.AssertFileContent(t, hosts[0], withNew)
		})
	}
}

func TestListOutputsLegacyPiReleasePreservesForeignClaim(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.SetRecoveryEnvironment(t, t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	good := strings.Replace(piMCPManifest("global"), "context7", "good", 1)
	sibling := strings.Replace(inventoryPiSibling, "project", "global", 1)
	testkit.WriteFile(t, p.root, "daem.toml", good+sibling)
	testkit.WriteFile(t, home, ".pi/agent/mcp.json", recordedPiMCPFile(t, "native.mcp.json"))
	writeRecordedPiMCPState(t, p, "native-global")
	testkit.WriteActiveOwnershipClaim(t, p.manifestPath, "~/.pi/agent/mcp.json", "/mcpServers/good")

	owner := filepath.Join(t.TempDir(), "daem.toml")
	testkit.WriteFile(t, filepath.Dir(owner), "daem.toml", inventoryHeader+sibling)
	runMCPCLIExpect(t, 0, "lock sibling", "lock", "--manifest", owner)
	runMCPCLIExpect(t, 0, "install sibling elsewhere", "apply", "--manifest", owner, "--yes")

	files := []string{filepath.Join(home, ".pi/agent/mcp.json")}
	check := func(managed ...string) {
		t.Helper()
		report := inventoryAt(t, p, files)
		requireInventory(t, report, managed, nil, []string{"projection/pi.global.mcp-server/new_srv"})
		if row := report.Blocked[0]; row.Reason != "ownership_conflict" || !strings.Contains(row.Detail, owner) {
			t.Fatalf("expected sibling claim by %s, got %+v", owner, row)
		}
	}
	runMCPCLIExpect(t, 0, "exclude old entry", "unmanage", "mcp-server", "good", "--manifest", p.manifestPath)
	runMCPLock(t, p)
	check("projection/pi.global.mcp-server/good")
	runMCPCLIExpect(t, 0, "release old entry", "release", "mcp-server", "good", "--manifest", p.manifestPath, "--yes")
	check()
}

func TestListOutputsPreservesIndependentSettingsAcrossAliasFailure(t *testing.T) {
	p := newMCPCLIProject(t)
	nativefixture.SetRecoveryEnvironment(t, t.TempDir())
	const manifest = inventoryCodex + `
[[agent_config]]
id = "prefs"
path = "prefs.toml"
source = "source.toml"
ownership = "keys"

[[mcp_server]]
name = "search"
transport = "stdio"
command = "echo"
`
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	testkit.WriteFile(t, p.root, "source.toml", "model='example'\n")
	runMCPLock(t, p)
	testkit.WriteFile(t, p.root, ".codex/prefs.toml", "model='example'\n")
	link := filepath.Join(p.root, ".codex/config.toml")
	if err := os.Symlink("config.toml", link); err != nil {
		t.Fatal(err)
	}

	testkit.WriteFile(t, p.root, "daem.toml", manifest+`
[[unmanaged]]
resources = ["mcp-server/search"]
scope = "project"
targets = ["codex"]
`)
	files := []string{filepath.Join(p.root, ".codex/prefs.toml")}
	requireInventory(t, inventoryAt(t, p, files), nil, []string{".codex/prefs.toml:model"}, nil)
	testkit.WriteFile(t, p.root, "daem.toml", manifest)
	requireInventory(t, inventoryAt(t, p, files), nil, []string{".codex/prefs.toml:model"}, nil)
	requirePlanReason(t, settingPlan(t, p, 1, "status", "--check"), "missing_live_observation")
	if target, err := os.Readlink(link); err != nil || target != "config.toml" {
		t.Fatalf("alias changed: %q, %v", target, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.root, ".codex/config.toml", "[mcp_servers.search]\ncommand='echo'\n")
	requireInventory(t, inventoryAt(t, p, append(files, link)), nil, []string{"projection/codex.project.mcp-server/search", ".codex/prefs.toml:model"}, nil)
}

func TestListOutputsEmptySelectionStillRequiresAdmission(t *testing.T) {
	p := newMCPCLIProject(t)
	testkit.WriteFile(t, p.root, "daem.toml", piMCPManifest("project")+excludePiServer)
	requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)

	testkit.WriteFile(t, p.root, "daem.lock.toml", "[broken")
	out := inspectOutputs(t, p, nil, 1, "--json")
	clijson.FailureText(t, out, "", "list outputs", "operation", true)
	if err := os.Remove(p.lockfilePath); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(p.root, ".daem", "recovery", "active-operation")
	if err := os.MkdirAll(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	out = inspectOutputs(t, p, []string{marker}, 1, "--json")
	clijson.FailureText(t, out, "", "list outputs", "operation", true)
}
