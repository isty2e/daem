package cli_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

const (
	codexProjectHeader = "version=1\ntargets=['codex']\n"
	codexProjectGuide  = "[instructions.project]\nsource='guide.md'\n"
)

func codexSettings(scope, path, mode, source string) string {
	return "[[agent_config]]\nid='prefs'\nscope='" + scope + "'\npath='" + path + "'\nsource='" + source + "'\nownership='" + mode + "'\n"
}

func denySettingRead(t *testing.T, live string) func() {
	t.Helper()
	info, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(live, 0); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		t.Helper()
		if err := os.Chmod(live, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.ReadFile(live); !errors.Is(err, os.ErrPermission) {
		restore()
		if err != nil {
			t.Fatal(err)
		}
		t.Skip("test user can read mode 000 files")
	}
	return restore
}

func settingPlan(t *testing.T, project mcpCLIProject, code int, args ...string) clijson.Plan {
	t.Helper()
	out := runMCPCLIExpect(t, code, "inspect settings", append(args, "--manifest", project.manifestPath, "--json")...)
	return clijson.DecodePlan(t, []byte(out))
}

func requirePlanReason(t *testing.T, plan clijson.Plan, reason string) {
	t.Helper()
	for _, action := range plan.Actions {
		if action.Reason == reason {
			return
		}
	}
	t.Fatalf("no %s action: %+v", reason, plan.Actions)
}

func TestPhysicalRoleBlocksOnlyItsReservedKey(t *testing.T) {
	p := newMCPCLIProject(t)
	root := filepath.Join(p.root, "shared")
	t.Setenv("CODEX_HOME", root)
	t.Setenv("PI_CODING_AGENT_DIR", root)
	body := `{"extensions":["fixture"],"theme":"dark"}`
	testkit.WriteFile(t, p.root, "extra.json", body)
	testkit.WriteFile(t, root, "extra.json", body)
	if err := os.Symlink("extra.json", filepath.Join(root, "settings.json")); err != nil {
		t.Skip(err)
	}
	testkit.WriteFile(t, p.root, "daem.toml", codexProjectHeader+codexSettings("global", "extra.json", "keys", filepath.Join(p.root, "extra.json"))+"syntax='json'\n")
	runMCPLock(t, p)
	plan := settingPlan(t, p, 1, "status", "--check")
	want := map[string]string{"extensions": "destination_conflict", "theme": "unmanaged_output_exists"}
	for _, action := range plan.Actions {
		key := strings.Join(action.KeyPath, "/")
		if expected, ok := want[key]; !ok || expected != action.Reason {
			t.Fatalf("unexpected assessment: %+v", action)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing checks: %v", want)
	}
	host := filepath.Join(root, "extra.json")
	report := inventoryAt(t, p, []string{host})
	if len(report.Blocked) != 0 || len(report.Unmanaged) != 2 {
		t.Fatalf("physical write restriction leaked into inventory: %+v", report)
	}
	if rc, _, _ := runMCPCLI(t, "apply", "--manifest", p.manifestPath, "--manage-existing", "--yes", "--ignore"); rc != 1 {
		t.Fatal("adoption and deferral overrode a physical role")
	}
	testkit.AssertFileContent(t, host, body)
}

func TestUntrustedDocumentReferentIsNotReadOrAdopted(t *testing.T) {
	p := newMCPCLIProject(t)
	outside := t.TempDir()
	const body = "model='outside'\n"
	testkit.WriteFile(t, outside, "prefs.toml", body)
	testkit.WriteFile(t, p.root, "prefs.toml", body)
	testkit.WriteFile(t, p.root, "guide.md", "independent\n")
	testkit.WriteFile(t, p.root, "daem.toml", codexProjectHeader+codexProjectGuide+codexSettings("project", "prefs.toml", "keys", "prefs.toml"))
	runMCPLock(t, p)
	if err := os.MkdirAll(filepath.Join(p.root, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(outside, "prefs.toml")
	if err := os.Symlink(host, filepath.Join(p.root, ".codex", "prefs.toml")); err != nil {
		t.Skip(err)
	}
	plan := settingPlan(t, p, 0, "status")
	requirePlanReason(t, plan, "destination_conflict")
	requirePlanReason(t, plan, "missing_output")
	requireInventory(t, inventoryAt(t, p, []string{host}), nil, nil, nil)
	runMCPCLIExpect(t, 1, "refuse outside document", "apply", "--manifest", p.manifestPath, "--manage-existing", "--yes", "--json")
	testkit.AssertPathMissing(t, filepath.Join(p.root, "AGENTS.md"))
}

func TestProtectedFileCannotSupplyDiffOrOccupancy(t *testing.T) {
	p := newMCPCLIProject(t)
	root := filepath.Join(p.root, ".codex")
	t.Setenv("CODEX_HOME", root)
	testkit.WriteFile(t, p.root, "extra.json", `{"account":"requested"}`)
	testkit.WriteFile(t, root, "auth.json", `{"account":"private-live-value"}`)
	testkit.WriteFile(t, p.root, "daem.toml", codexProjectHeader+codexSettings("project", "auth.json", "keys", "extra.json")+"syntax='json'\n")
	runMCPLock(t, p)
	requirePlanReason(t, settingPlan(t, p, 0, "status"), "destination_conflict")
	out := runMCPCLIExpect(t, 0, "protected diff", "status", "--diff", "--manifest", p.manifestPath)
	if strings.Contains(out, "private-live-value") {
		t.Fatal("disclosed protected content")
	}
	testkit.WriteFile(t, p.root, "extra.json", `{"account":"private-live-value"}`)
	runMCPLock(t, p)
	requireInventory(t, inventoryAt(t, p, []string{filepath.Join(root, "auth.json")}), nil, nil, nil)
}

func TestAliasedScopeChangeIsNotACompetingOwner(t *testing.T) {
	p := newMCPCLIProject(t)
	selected := filepath.Join(p.root, ".pi", "agent")
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(p.root, "other"))
	testkit.WriteFile(t, p.root, "extra.json", `{"theme":"dark"}`)
	lock := func(scope, path, source string) {
		t.Helper()
		testkit.WriteFile(t, p.root, "daem.toml", "version=1\ntargets=['pi']\n"+codexSettings(scope, path, "keys", source))
		runMCPLock(t, p)
	}
	lock("project", "agent/settings.json", "extra.json")
	runMCPCLIExpect(t, 0, "install project setting", "apply", "--manifest", p.manifestPath, "--yes")
	t.Setenv("PI_CODING_AGENT_DIR", selected)
	lock("global", "settings.json", filepath.Join(p.root, "extra.json"))
	plan := settingPlan(t, p, 1, "status", "--check")
	if len(plan.Actions) != 2 {
		t.Fatalf("missing transfer endpoints: %+v", plan.Actions)
	}
	for _, action := range plan.Actions {
		if action.Reason != "destination_conflict" {
			t.Fatalf("reported a different owner or permitted transfer at %s: %s (%s)", action.Scope, action.Reason, action.Detail)
		}
	}
}

func TestUnavailableConfigurationAddressIsLocal(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		for _, mode := range []string{"keys", "document"} {
			t.Run(scope+"/"+mode, func(t *testing.T) {
				p := newMCPCLIProject(t)
				config := "prefs.toml"
				if mode == "keys" {
					config = "config.toml"
				}
				source := filepath.Join(p.root, "prefs.toml")
				testkit.WriteFile(t, p.root, "prefs.toml", "model='local'\napproval_policy='never'\n")
				manifest := "version=1\ntargets=['codex','opencode']\n[[mcp_server]]\nname='other'\ntargets=['opencode']\nscope='project'\ntransport='stdio'\ncommand='node'\n" + codexSettings(scope, config, mode, source) + "targets=['codex']\n"
				testkit.WriteFile(t, p.root, "daem.toml", manifest)
				runMCPLock(t, p)
				link := filepath.Join(p.root, ".codex")
				if scope == "global" {
					link = filepath.Join(p.root, "bad-root")
					t.Setenv("CODEX_HOME", link)
				}
				if err := os.Symlink(filepath.Base(link), link); err != nil {
					t.Skip(err)
				}
				plan := settingPlan(t, p, 0, "status")
				want := 1
				if mode == "keys" {
					want = 2
				}
				other := false
				for _, action := range plan.Actions {
					switch {
					case action.ResourceID == "agent-config/prefs" && action.Reason == "missing_live_observation":
						want--
					case action.Target == "opencode" && action.Reason == "missing_output":
						other = true
					default:
						t.Fatalf("unexpected action: %+v", action)
					}
				}
				if !other || want != 0 {
					t.Fatalf("incomplete assessment: %+v", plan.Actions)
				}
				report := inventoryAt(t, p, nil)
				if len(report.Blocked)+len(report.Unmanaged) != 0 {
					t.Fatalf("unproved occupancy: %+v", report)
				}
				if rc, _, _ := runMCPCLI(t, "apply", "--manifest", p.manifestPath, "--dry-run", "--ignore"); rc == 0 {
					t.Fatal("unavailable setting was authorized")
				}
			})
		}
	}
}

func TestUnreadableProjectSettingStillChecksOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, owned, requested, mode string
		disjoint                     bool
	}{
		{"same key", "model", "model='local'", "keys", false},
		{"disjoint", "model_provider", "model='local'", "keys", true},
		{"later competitor", "model_provider", "model='local'\nmodel_provider='local'", "keys", false},
		{"earlier competitor", "model", "model='local'\nmodel_provider='local'", "keys", false},
		{"whole", "model", "model='local'", "document", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := newMCPCLIProject(t), newMCPCLIProject(t)
			root := filepath.Join(a.root, ".codex")
			name := "config.toml"
			if tc.mode == "document" {
				name = "prefs.toml"
			}
			live := filepath.Join(root, name)
			t.Setenv("CODEX_HOME", root)
			testkit.WriteFile(t, b.root, "daem.toml", codexProjectHeader+codexSettings("global", name, "keys", filepath.Join(b.root, "prefs.toml")))
			testkit.WriteFile(t, b.root, "prefs.toml", tc.owned+"='global'\n")
			runMCPLock(t, b)
			runMCPCLIExpect(t, 0, "register key", "apply", "--manifest", b.manifestPath, "--yes")

			t.Setenv("CODEX_HOME", filepath.Join(a.root, "other"))
			testkit.WriteFile(t, a.root, "guide.md", "independent\n")
			testkit.WriteFile(t, a.root, "daem.toml", codexProjectHeader+codexProjectGuide+codexSettings("project", name, tc.mode, "prefs.toml"))
			testkit.WriteFile(t, a.root, "prefs.toml", tc.requested+"\n")
			runMCPLock(t, a)
			before := testkit.ReadFile(t, live)
			if !tc.disjoint {
				requirePlanReason(t, settingPlan(t, a, 1, "status", "--check"), "ownership_conflict")
			}
			restore := denySettingRead(t, live)
			plan := settingPlan(t, a, 1, "status", "--check")
			report := inventoryAt(t, a, nil)
			guide := filepath.Join(a.root, "AGENTS.md")
			if tc.disjoint {
				requirePlanReason(t, plan, "missing_live_observation")
				requireInventory(t, report, nil, nil, nil)
				runMCPCLIExpect(t, 0, "defer only failed read", "apply", "--manifest", a.manifestPath, "--yes", "--ignore")
				if got := string(testkit.ReadFile(t, guide)); got != "independent\n" {
					t.Fatalf("guide: %q", got)
				}
			} else {
				requirePlanReason(t, plan, "ownership_conflict")
				if strings.Contains(tc.requested, "\n") {
					requirePlanReason(t, plan, "missing_live_observation")
				}
				if len(report.Blocked) != 1 || report.Blocked[0].Reason != "ownership_conflict" || len(report.Unmanaged) != 0 {
					t.Fatalf("inventory: %+v", report)
				}
				out := runMCPCLIExpect(t, 1, "refuse collision", "apply", "--manifest", a.manifestPath, "--yes", "--ignore", "--json")
				result := clijson.DecodeApplyResult(t, []byte(out))
				found := false
				for _, action := range result.Actions {
					found = found || action.Reason == "ownership_conflict"
				}
				if !found {
					t.Fatalf("apply lost hard blocker: %+v", result.Actions)
				}
				if _, err := os.Stat(guide); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("guide written despite collision: %v", err)
				}
			}
			restore()
			if !slices.Equal(before, testkit.ReadFile(t, live)) {
				t.Fatal("registered file changed")
			}
			if !tc.disjoint {
				requirePlanReason(t, settingPlan(t, a, 1, "status", "--check"), "ownership_conflict")
			}
		})
	}
}

func TestProjectKeyAtFormerGlobalHome(t *testing.T) {
	project := newMCPCLIProject(t)
	root := filepath.Join(project.root, ".codex")
	t.Setenv("CODEX_HOME", root)
	const server = "[[mcp_server]]\nname='demo'\nscope='global'\ntransport='stdio'\ncommand='echo'\n"
	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+server)
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "register global server", "apply", "--manifest", project.manifestPath, "--yes")
	t.Setenv("CODEX_HOME", filepath.Join(project.root, "other"))
	testkit.WriteFile(t, project.root, "prefs.toml", "model='local'\n")
	for _, existing := range []string{server, ""} {
		testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+existing+codexSettings("project", "config.toml", "keys", "prefs.toml"))
		runMCPLock(t, project)
		report := inventoryAt(t, project, []string{filepath.Join(root, "config.toml")})
		if len(report.Managed) != 1 || len(report.Blocked) != 1 || len(report.Blocked[0].Key) != 0 {
			t.Fatalf("unexpected inventory: %+v", report)
		}
		for _, plan := range []clijson.Plan{settingPlan(t, project, 1, "status", "--check"), settingPlan(t, project, 1, "apply", "--dry-run"), settingPlan(t, project, 1, "apply", "--dry-run", "--only", "agent-config/prefs", "--key", "/model")} {
			requirePlanReason(t, plan, "ownership_state_conflict")
			if plan.Fingerprint != "" {
				t.Fatal("invalid membership approved")
			}
		}
		out := runMCPCLIExpect(t, 1, "replacement needs complete membership", "replace", "agent-config", "prefs", "--key", "/model", "--dry-run", "--json", "--manifest", project.manifestPath)
		clijson.DecodeFailure(t, out, "replace agent-config", "operation")
	}
}

func TestOwnershipChangeRequiresOnlySelectedSourceValues(t *testing.T) {
	for _, tc := range []struct{ name, prior, next, locked string }{
		{"narrow", "document", "keys", "model='local'\n"},
		{"empty", "document", "keys", ""},
		{"widen", "keys", "document", "model='local'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			lock := func(mode, source string) {
				t.Helper()
				testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", "prefs.toml", mode, "prefs.toml"))
				testkit.WriteFile(t, project.root, "prefs.toml", source)
				runMCPLock(t, project)
			}
			lock(tc.prior, "model='local'\n")
			runMCPCLIExpect(t, 0, "register", "apply", "--manifest", project.manifestPath, "--yes")
			lock(tc.next, tc.locked)
			if tc.locked == "" {
				if err := os.Remove(filepath.Join(project.root, "prefs.toml")); err != nil {
					t.Fatal(err)
				}
				plan := settingPlan(t, project, 1, "status", "--check")
				if plan.HasErrors || len(plan.Actions) != 0 || len(plan.NativeNarrowings) != 1 || plan.NativeNarrowings[0].DesiredKeyCount != 0 {
					t.Fatalf("verified empty selection did not release just the file claim: %+v", plan)
				}
				return
			}

			testkit.WriteFile(t, project.root, "prefs.toml", "model='changed'\n")
			plan := settingPlan(t, project, 1, "status", "--check")
			requirePlanReason(t, plan, "stale_lock")
			if len(plan.NativeNarrowings) != 0 || plan.Fingerprint != "" {
				t.Fatalf("approved an unverified conversion: %+v", plan)
			}
			if len(plan.Actions) != 2 {
				t.Fatalf("lost an ownership change participant: %+v", plan.Actions)
			}
			for _, action := range plan.Actions {
				if action.Resource.Name != "prefs" || action.Kind != "error" || action.Reason != "stale_lock" {
					t.Fatalf("failed source permitted independent work: %+v", plan.Actions)
				}
			}
		})
	}
}

func TestWideningKeepsCompetingOwnerWhenSourceCannotBeRead(t *testing.T) {
	project, other := newMCPCLIProject(t), newMCPCLIProject(t)
	const name = "prefs.toml"
	t.Setenv("CODEX_HOME", filepath.Join(project.root, ".codex"))
	testkit.WriteFile(t, other.root, "daem.toml", codexProjectHeader+codexSettings("global", name, "keys", filepath.Join(other.root, name)))
	testkit.WriteFile(t, other.root, name, "model_provider='shared'\n")
	runMCPLock(t, other)
	runMCPCLIExpect(t, 0, "register foreign key", "apply", "--manifest", other.manifestPath, "--yes")

	t.Setenv("CODEX_HOME", filepath.Join(project.root, "other"))
	testkit.WriteFile(t, project.root, name, "model='local'\n")
	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, "keys", name))
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "register disjoint key", "apply", "--manifest", project.manifestPath, "--yes")

	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, "document", name))
	runMCPLock(t, project)
	if err := os.Remove(filepath.Join(project.root, name)); err != nil {
		t.Fatal(err)
	}
	plan := settingPlan(t, project, 1, "status", "--check")
	requirePlanReason(t, plan, "ownership_conflict")
	requirePlanReason(t, plan, "ownership_state_conflict")

	testkit.WriteFile(t, project.root, name, "model='changed'\n")
	requirePlanReason(t, settingPlan(t, project, 1, "status", "--check"), "stale_lock")
}

func TestWideningCannotMoveRecordedKeys(t *testing.T) {
	project := newMCPCLIProject(t)
	const name = "prefs.toml"
	testkit.WriteFile(t, project.root, name, "model='local'\n")
	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, "keys", name))
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "register key", "apply", "--manifest", project.manifestPath, "--yes")

	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", "move.toml", "document", name))
	runMCPLock(t, project)
	plan := settingPlan(t, project, 1, "status", "--check")
	if len(plan.Actions) != 2 || plan.Fingerprint != "" || len(plan.NativeNarrowings) != 0 {
		t.Fatalf("expected both placements without an approved conversion: %+v", plan)
	}
	for _, row := range plan.Actions {
		if row.Kind != "error" || row.Reason != "destination_conflict" {
			t.Fatalf("key and file must not become separate operations: %+v", row)
		}
	}
	out := runMCPCLIExpect(t, 1, "refuse transfer", "apply", "--manifest", project.manifestPath, "--dry-run", "--manage-existing", "--json")
	requirePlanReason(t, clijson.DecodePlan(t, []byte(out)), "destination_conflict")
}

func TestOwnershipModeNeedsLiveDocument(t *testing.T) {
	for _, tc := range []struct {
		name, prior, next, content string
	}{
		{"narrow", "document", "keys", "model='local'\n"},
		{"empty", "document", "keys", ""},
		{"widen", "keys", "document", "model='local'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			lock := func(mode, source, extra string) {
				t.Helper()
				testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+extra+codexSettings("project", "prefs.toml", mode, "prefs.toml"))
				testkit.WriteFile(t, project.root, "prefs.toml", source)
				runMCPLock(t, project)
			}
			lock(tc.prior, "model='local'\n", "")
			runMCPCLIExpect(t, 0, "register", "apply", "--manifest", project.manifestPath, "--yes")
			testkit.WriteFile(t, project.root, "guide.md", "independent\n")
			lock(tc.next, tc.content, codexProjectGuide)
			live := filepath.Join(project.root, ".codex", "prefs.toml")
			before := testkit.ReadFile(t, live)
			check := func() {
				t.Helper()
				report := inventoryAt(t, project, nil)
				if len(report.Managed) != 1 || len(report.Blocked) != 0 || len(report.Unmanaged) != 0 {
					t.Fatalf("reported the same declaration twice: %+v", report)
				}
			}
			check()
			restore := denySettingRead(t, live)
			check()
			plan := settingPlan(t, project, 1, "status", "--check")
			if len(plan.NativeNarrowings) != 0 {
				t.Fatal("narrowing without a live document")
			}
			have := 0
			for _, action := range plan.Actions {
				if action.Resource.Name == "prefs" {
					have++
					if action.Kind != "error" || action.Reason != "missing_live_observation" {
						t.Fatalf("unqualified conversion: %+v", plan.Actions)
					}
				}
			}
			if have != 2 && tc.name != "empty" || tc.name == "empty" && have != 1 {
				t.Fatalf("lost conversion member: %+v", plan.Actions)
			}
			out := runMCPCLIExpect(t, 1, "no conversion", "apply", "--manifest", project.manifestPath, "--yes", "--ignore", "--json")
			if result := clijson.DecodeApplyResult(t, []byte(out)); len(result.DeferredOutputs) != 0 {
				t.Fatalf("deferred an ownership conversion: %+v", result.DeferredOutputs)
			}
			if _, err := os.Stat(filepath.Join(project.root, "AGENTS.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("applied part of a blocked plan: %v", err)
			}
			restore()
			if !slices.Equal(before, testkit.ReadFile(t, live)) {
				t.Fatal("changed blocked document")
			}
		})
	}
}

func TestDeferredRegisteredSettingRetainsMembership(t *testing.T) {
	project := newMCPCLIProject(t)
	decl := codexSettings("project", "config.toml", "keys", "prefs.toml")
	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+decl)
	testkit.WriteFile(t, project.root, "prefs.toml", "model='local'\n")
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "register setting", "apply", "--manifest", project.manifestPath, "--yes")
	live := filepath.Join(project.root, ".codex", "config.toml")
	before := testkit.ReadFile(t, live)
	testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexProjectGuide+decl)
	testkit.WriteFile(t, project.root, "guide.md", "independent\n")
	testkit.WriteFile(t, project.root, "prefs.toml", "model='changed'\n")
	runMCPLock(t, project)
	restore := denySettingRead(t, live)
	runMCPCLIExpect(t, 0, "defer registered setting", "apply", "--manifest", project.manifestPath, "--yes", "--ignore")
	restore()
	if !slices.Equal(before, testkit.ReadFile(t, live)) || string(testkit.ReadFile(t, filepath.Join(project.root, "AGENTS.md"))) != "independent\n" {
		t.Fatal("did not isolate the deferred edit")
	}
	if got := inventoryAt(t, project, []string{live}); len(got.Managed) != 2 || len(got.Blocked)+len(got.Unmanaged) != 0 {
		t.Fatalf("lost registered key: %+v", got)
	}
}

func TestInventoryDuringSettingConversion(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		t.Run(scope, func(t *testing.T) {
			project := newMCPCLIProject(t)
			t.Setenv("CODEX_HOME", filepath.Join(project.root, "other"))
			dir, source := ".codex", "prefs.toml"
			if scope == "global" {
				dir = "other"
				source = filepath.Join(project.root, source)
			}
			testkit.WriteFile(t, project.root, "prefs.toml", "model='one'\nmodel_provider='two'\n")
			live := filepath.Join(project.root, dir, "prefs.toml")
			check := func(count int) {
				t.Helper()
				report := inventoryAt(t, project, []string{live})
				if len(report.Managed) != count || len(report.Blocked) != 0 || len(report.Unmanaged) != 0 {
					t.Fatalf("expected only %d existing records: %+v", count, report)
				}
			}
			prior := 0
			for _, mode := range []string{"document", "keys", "document"} {
				testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings(scope, "prefs.toml", mode, source))
				runMCPLock(t, project)
				args := []string{"apply", "--manifest", project.manifestPath, "--yes"}
				if prior != 0 {
					check(prior)
				}
				if prior == 2 {
					args = append(args, "--manage-existing")
				}
				runMCPCLIExpect(t, 0, "commit "+mode, args...)
				prior = 1
				if mode == "keys" {
					prior = 2
				}
				check(prior)
			}
		})
	}
}

func TestDedicatedFileReadFailure(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		departing, directory bool
	}{
		{"new directory", false, true},
		{"departing directory", true, true},
		{"new unreadable", false, false},
		{"departing unreadable", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			const name = "prefs.toml"
			base := codexProjectHeader
			decl := codexSettings("project", name, "document", name)
			live := filepath.Join(project.root, ".codex", name)
			testkit.WriteFile(t, project.root, name, "model='local'\n")
			if tc.departing {
				testkit.WriteFile(t, project.root, "daem.toml", base+decl)
				runMCPLock(t, project)
				runMCPCLIExpect(t, 0, "register file", "apply", "--yes", "--manifest", project.manifestPath)
				decl = ""
			} else {
				testkit.WriteFile(t, project.root, ".codex/"+name, "model='local'\n")
			}
			testkit.WriteFile(t, project.root, "daem.toml", base+codexProjectGuide+decl)
			testkit.WriteFile(t, project.root, "guide.md", "independent\n")
			runMCPLock(t, project)
			if tc.directory {
				if err := os.Remove(live); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(live, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Cleanup(denySettingRead(t, live))
			}
			requirePlanReason(t, settingPlan(t, project, 0, "status"), "missing_live_observation")
			report := inventoryAt(t, project, nil)
			if len(report.Unmanaged)+len(report.Blocked) != 0 || (len(report.Managed) == 1) != tc.departing {
				t.Fatalf("invented occupancy or dropped record: %+v", report)
			}
			out := runMCPCLIExpect(t, 1, "required evidence", "apply", "--manifest", project.manifestPath, "--yes", "--ignore", "--json")
			if result := clijson.DecodeApplyResult(t, []byte(out)); len(result.DeferredOutputs) != 0 {
				t.Fatal("deferred missing dedicated file observation")
			}
			if _, err := os.Stat(filepath.Join(project.root, "AGENTS.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("independent effect: %v", err)
			}
		})
	}
}

func TestInspectionOnlyRelaxesTheDocumentRead(t *testing.T) {
	p := newMCPCLIProject(t)
	testkit.WriteFile(t, p.root, "daem.toml", inventoryHeader+inventoryPrefs)
	testkit.WriteFile(t, p.root, "prefs.json", `{"theme":"blue"}`)
	runMCPLock(t, p)
	live := filepath.Join(p.root, ".pi", "prefs")
	testkit.WriteFile(t, p.root, ".pi/prefs", `{"theme":"blue"}`)
	restore := denySettingRead(t, live)
	requirePlanReason(t, settingPlan(t, p, 1, "status", "--check"), "missing_live_observation")
	requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)
	for _, args := range [][]string{{"apply", "--ignore", "--yes"}, {"apply", "--dry-run"}, {"replace", "agent-config", "prefs", "--dry-run"}} {
		out := runMCPCLIExpect(t, 1, "required document", append(args, "--json", "--manifest", p.manifestPath)...)
		command := args[0]
		if command == "replace" {
			command += " agent-config"
		}
		clijson.DecodeFailure(t, out, command, "operation")
	}
	restore()
	requireInventory(t, inventoryAt(t, p, []string{live}), nil, []string{".pi/prefs:theme"}, nil)
}

func TestSharedMCPReadFailureKeepsBothUses(t *testing.T) {
	p := newMCPCLIProject(t)
	const mcp = "[[mcp_server]]\nname='demo'\nscope='project'\ntransport='stdio'\ncommand='echo'\n"
	testkit.WriteFile(t, p.root, "daem.toml", codexProjectHeader+mcp+codexSettings("project", "config.toml", "keys", "prefs.toml"))
	testkit.WriteFile(t, p.root, "prefs.toml", "model='local'\n")
	runMCPLock(t, p)
	testkit.WriteFile(t, p.root, ".codex/config.toml", "model='local'\n")
	restore := denySettingRead(t, filepath.Join(p.root, ".codex", "config.toml"))
	plan := settingPlan(t, p, 1, "status", "--check")
	if len(plan.Actions) != 2 || plan.Actions[0].Reason != "missing_live_observation" || plan.Actions[1].Reason != "missing_live_observation" {
		t.Fatalf("lost one use of config.toml: %+v", plan.Actions)
	}
	requireInventory(t, inventoryAt(t, p, nil), nil, nil, nil)
	restore()
	requireInventory(t, inventoryAt(t, p, nil), nil, []string{".codex/config.toml:model"}, nil)
}

func TestInventorySeparatesTreeChangesFromDisjointKeys(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		t.Run(scope, func(t *testing.T) {
			p := newMCPCLIProject(t)
			source, dir := "prefs.toml", ".codex"
			t.Setenv("CODEX_HOME", filepath.Join(p.root, "other"))
			if scope == "global" {
				source = filepath.Join(p.root, source)
				dir = "other"
			}
			testkit.WriteFile(t, p.root, "daem.toml", codexProjectHeader+codexSettings(scope, "prefs.toml", "keys", source))
			testkit.WriteFile(t, p.root, "prefs.toml", "[tree]\nchild=true\n")
			runMCPLock(t, p)
			runMCPCLIExpect(t, 0, "register child", "apply", "--manifest", p.manifestPath, "--yes")
			testkit.WriteFile(t, p.root, "prefs.toml", "tree=1\nother=true\n")
			testkit.WriteFile(t, p.root, dir+"/prefs.toml", "other=true\n[tree]\nchild=true\n")
			runMCPLock(t, p)
			live := filepath.Join(p.root, dir, "prefs.toml")
			report := inventoryAt(t, p, []string{live})
			if len(report.Managed) != 1 || !slices.Equal(report.Managed[0].Key, []string{"tree", "child"}) || len(report.Blocked) != 0 ||
				len(report.Unmanaged) != 1 || !slices.Equal(report.Unmanaged[0].Key, []string{"other"}) {
				t.Fatalf("mixed occupancy: %+v", report)
			}
			if scope == "project" {
				for _, action := range settingPlan(t, p, 1, "status", "--check").Actions {
					if strings.HasPrefix(action.Reason, "ownership_") {
						t.Fatalf("configuration's own child counted as a competitor: %+v", action)
					}
				}
			}
		})
	}
}

func TestGlobalClaimMissingOnlyLocalRecord(t *testing.T) {
	p := newMCPCLIProject(t)
	host := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", host)
	testkit.WriteFile(t, p.root, "guide.md", "keep\n")
	install := func(manifest string) {
		t.Helper()
		testkit.WriteFile(t, p.root, "daem.toml", manifest+codexProjectGuide)
		runMCPLock(t, p)
		runMCPCLIExpect(t, 0, "install", "apply", "--manifest", p.manifestPath, "--yes")
	}
	install("version=1\ntargets=['pi']\n")
	state := testkit.ReadFile(t, filepath.Join(p.root, ".daem", "state.json"))
	install(piMCPManifest("global"))
	testkit.WriteFile(t, p.root, ".daem/state.json", string(state))

	const reason = "ownership_state_conflict"
	report := inventoryAt(t, p, []string{filepath.Join(host, "mcp.json")})
	if len(report.Blocked) != 1 || report.Blocked[0].Reason != reason {
		t.Errorf("global registration without its record: %+v", report)
	}
	requirePlanReason(t, settingPlan(t, p, 0, "status"), reason)
	requirePlanReason(t, settingPlan(t, p, 1, "apply", "--dry-run", "--manage-existing"), reason)
}
