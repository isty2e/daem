package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

const conversionHeader = "version=1\ntargets=['codex','opencode','pi']\n"

func relockConversion(t *testing.T, previous, next, content string) (mcpCLIProject, string) {
	t.Helper()
	project := newMCPCLIProject(t)
	const name = "prefs.toml"
	testkit.WriteFile(t, project.root, name, "model='selected'\n")
	testkit.WriteFile(t, project.root, "daem.toml", conversionHeader+codexSettings("project", name, previous, name)+"targets=['codex']\n")
	runMCPLock(t, project)
	runMCPCLIExpect(t, 0, "install", "apply", "--yes", "--manifest", project.manifestPath)

	request := codexSettings("project", ".opencode/move.toml", next, name) + "targets=['opencode']\n"
	testkit.WriteFile(t, project.root, name, content)
	testkit.WriteFile(t, project.root, "daem.toml", conversionHeader+request)
	runMCPLock(t, project)
	return project, request
}

func TestOwnershipConversionPreservesUnselectedEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, old, next, content string
	}{
		{"narrow", "document", "keys", "model='selected'\n"},
		{"widen", "keys", "document", "model='selected'\n"},
		{"empty", "document", "keys", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, request := relockConversion(t, tc.old, tc.next, tc.content)
			for _, target := range []string{"codex", "opencode", ""} {
				t.Run("select-"+target, func(t *testing.T) {
					args := []string{"status", "--check"}
					if target != "" {
						args = append(args, "--target", target)
					}
					plan := settingPlan(t, project, 1, args...)
					if tc.content == "" && target == "opencode" {
						clijson.FindPlanDiagnostic(t, plan, "destination_conflict", "error", "agent-config/prefs", target)
					} else {
						requirePlanReason(t, plan, "destination_conflict")
					}
					expected := 1
					if target == "" && tc.content != "" {
						expected = 2
					}
					if target == "opencode" && tc.content == "" {
						expected = 0
					}
					if plan.ActionCount != expected || len(plan.Actions) != expected || !plan.HasErrors || plan.CheckClean == nil || *plan.CheckClean || plan.Fingerprint != "" || len(plan.NativeNarrowings) != 0 {
						t.Fatalf("conversion must be blocked: %+v", plan)
					}
					for _, action := range plan.Actions {
						selected := target == "" || action.Target == target || slices.Equal(action.Targets, []string{target}) ||
							action.PreviousState != nil && (action.PreviousState.Target == target || slices.Equal(action.PreviousState.Targets, []string{target}))
						if !selected || action.Kind != "error" || action.Reason != "destination_conflict" {
							t.Fatalf("split conversion: %+v", action)
						}
					}
				})
			}
			path := filepath.Join(project.root, ".codex", "prefs.toml")
			baseline, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			runMCPCLIExpect(t, 1, "refuse split removal", "apply", "--json", "--yes", "--ignore", "--target", "codex", "--manifest", project.manifestPath)
			if got, err := os.ReadFile(path); err != nil || string(got) != string(baseline) {
				t.Fatalf("changed former configuration: %q, %v", got, err)
			}
			preview := settingPlan(t, project, 1, "apply", "--dry-run", "--ignore", "--target", "opencode")
			if !preview.HasErrors || preview.Fingerprint != "" || len(preview.DeferredOutputs) != 0 || len(preview.Guidance) == 0 {
				t.Fatalf("offered split installation: %+v", preview)
			}
			if tc.content == "" {
				clijson.FindPlanDiagnostic(t, preview, "destination_conflict", "error", "agent-config/prefs", "opencode")
				refusal := runMCPCLIExpect(t, 1, "no installation", "apply", "--json", "--yes", "--target", "opencode", "--manifest", project.manifestPath)
				result := clijson.DecodeApplyResult(t, []byte(refusal))
				if !result.HasErrors || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "destination_conflict" || result.Diagnostics[0].NextStep == "" {
					t.Fatalf("lost reason for refusal: %s", refusal)
				}
				out := runMCPCLIExpect(t, 0, "show empty request", "status", "--target", "opencode", "--manifest", project.manifestPath)
				if !strings.Contains(out, "prefs") || !strings.Contains(out, "opencode") {
					t.Fatalf("missing selected configuration: %s", out)
				}
			}
			if tc.old == "document" && tc.content != "" {
				testkit.WriteFile(t, project.root, "guide.md", "unrelated\n")
				testkit.WriteFile(t, project.root, "daem.toml", conversionHeader+request+codexProjectGuide+"targets=['pi']\n")
				runMCPLock(t, project)
				other := settingPlan(t, project, 1, "status", "--check", "--target", "pi")
				if other.HasErrors || len(other.Actions) != 1 {
					t.Fatalf("neither endpoint selected: %+v", other)
				}
				testkit.WriteFile(t, project.root, "prefs.toml", "model='changed'\n")
				stale := settingPlan(t, project, 1, "status", "--check")
				requirePlanReason(t, stale, "stale_lock")
				requirePlanReason(t, stale, "destination_conflict")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				absent := settingPlan(t, project, 1, "status", "--check", "--target", "codex")
				requirePlanReason(t, absent, "destination_conflict")
			}
		})
	}
}

func TestEmptyConversionExplainsProhibitedDestination(t *testing.T) {
	p, _ := relockConversion(t, "document", "keys", "")
	report := func() string {
		t.Helper()
		plan := settingPlan(t, p, 1, "status", "--target", "opencode", "--check")
		return clijson.FindPlanDiagnostic(t, plan, "destination_conflict", "error", "agent-config/prefs", "opencode").Detail
	}
	regular := report()
	dst := filepath.Join(p.root, ".opencode")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	testkit.WriteFile(t, other, "move.toml", "private=true\n")
	if err := os.Symlink(filepath.Join(other, "move.toml"), filepath.Join(dst, "move.toml")); err != nil {
		t.Skip(err)
	}
	if refused := report(); refused == regular || strings.Contains(refused, other) {
		t.Fatalf("missing or unbounded placement detail: %q", refused)
	}
}

func TestConversionAfterManifestWithdrawal(t *testing.T) {
	project, next := relockConversion(t, "document", "keys", "model='selected'\n")
	write := func(body string) { t.Helper(); testkit.WriteFile(t, project.root, "daem.toml", conversionHeader+body) }
	exclude := func(host string) string {
		return "[[unmanaged]]\nresources=['agent-config/prefs']\nscope='project'\ntargets=['" + host + "']\n"
	}
	for _, tc := range []struct{ name, body string }{
		{"withdrawn", ""},
		{"exclude new", next + exclude("opencode")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(tc.body)
			old := settingPlan(t, project, 1, "status", "--check", "--target", "codex")
			if old.HasErrors || len(old.Actions) != 1 || old.Actions[0].Kind != "delete" || old.Actions[0].Reason != "removed_from_manifest" {
				t.Fatalf("ordinary removal: %+v", old.Actions)
			}
			combined := settingPlan(t, project, 1, "apply", "--dry-run")
			requirePlanReason(t, combined, "unexpected_lock_subject")
			requirePlanReason(t, combined, "removed_from_manifest")
		})
	}
	write(next + exclude("codex"))
	onlyNew := settingPlan(t, project, 1, "status", "--check", "--target", "opencode")
	requirePlanReason(t, onlyNew, "destination_conflict")
	onlyOld := settingPlan(t, project, 1, "status", "--check", "--target", "codex")
	if onlyOld.HasErrors || len(onlyOld.Actions) != 1 || onlyOld.Actions[0].Kind != "release" {
		t.Fatalf("old placement: %+v", onlyOld.Actions)
	}
	both := settingPlan(t, project, 0, "apply", "--dry-run")
	if both.HasErrors || len(both.Actions) != 2 {
		t.Fatalf("handoff: %+v", both.Actions)
	}
	runMCPCLIExpect(t, 0, "release and install", "apply", "--yes", "--manifest", project.manifestPath)
	for _, name := range []string{".codex/prefs.toml", ".opencode/move.toml"} {
		if value, err := os.ReadFile(filepath.Join(project.root, name)); err != nil || !strings.Contains(string(value), "selected") {
			t.Fatalf("handoff %s: %s %v", name, value, err)
		}
	}
}

func TestDeferInPlaceWideningAsOneChange(t *testing.T) {
	project := newMCPCLIProject(t)
	const name = "prefs.toml"
	lock := func(mode, extra string) {
		t.Helper()
		testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, mode, name)+extra)
		runMCPLock(t, project)
	}
	testkit.WriteFile(t, project.root, name, "model='one'\nsize=2\n")
	lock("keys", "")
	runMCPCLIExpect(t, 0, "register keys", "apply", "--yes", "--manifest", project.manifestPath)
	live := filepath.Join(project.root, ".codex", name)
	testkit.WriteFile(t, project.root, name, string(testkit.ReadFile(t, live)))
	testkit.WriteFile(t, project.root, "guide.md", "independent\n")
	lock("document", codexProjectGuide)
	plan := settingPlan(t, project, 0, "apply", "--dry-run", "--ignore")
	if plan.HasErrors || len(plan.DeferredOutputs) != 3 || len(plan.Actions) != 1 {
		t.Fatalf("widening must leave both keys registered: %+v", plan)
	}
	runMCPCLIExpect(t, 0, "defer conversion", "apply", "--yes", "--ignore", "--manifest", project.manifestPath)
	if string(testkit.ReadFile(t, filepath.Join(project.root, "AGENTS.md"))) != "independent\n" {
		t.Fatal("unrelated instruction was not installed")
	}
	report := inventoryAt(t, project, []string{live})
	if len(report.Managed) != 3 || len(report.Blocked) != 0 {
		t.Fatalf("lost prior keys: %+v", report)
	}
	runMCPCLIExpect(t, 0, "finish conversion", "apply", "--yes", "--manage-existing", "--manifest", project.manifestPath)
}

func TestRemovedDeclarationCannotNarrowFromTheLock(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"source only", ""},
		{"residual key", "model='locked'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := newMCPCLIProject(t)
			const name = "prefs.toml"
			write := func(mode, content string) {
				t.Helper()
				testkit.WriteFile(t, project.root, name, content)
				testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, mode, name))
				runMCPLock(t, project)
			}
			write("document", "model='local'\n")
			runMCPCLIExpect(t, 0, "install", "apply", "--yes", "--manifest", project.manifestPath)
			write("keys", tc.content)
			if err := os.Remove(filepath.Join(project.root, name)); err != nil {
				t.Fatal(err)
			}
			testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader)
			plan := settingPlan(t, project, 1, "status", "--check")
			requirePlanReason(t, plan, "removed_from_manifest")
			if plan.HasErrors != (tc.content != "") || len(plan.NativeNarrowings) != 0 {
				t.Fatalf("undeclared conversion: %+v", plan)
			}
			exit := 0
			if tc.content != "" {
				exit = 1
				requirePlanReason(t, plan, "unexpected_lock_subject")
			}
			preview := settingPlan(t, project, exit, "apply", "--dry-run")
			requirePlanReason(t, preview, "removed_from_manifest")
			testkit.WriteFile(t, project.root, "daem.toml", codexProjectHeader+codexSettings("project", name, "keys", name)+"[[unmanaged]]\nresources=['agent-config/prefs']\nscope='project'\ntargets=['codex']\n")
			release := settingPlan(t, project, 1, "status", "--check")
			requirePlanReason(t, release, "excluded")
			if release.HasErrors != (tc.content != "") {
				t.Fatalf("wrong release qualification: %+v", release.Actions)
			}
			if tc.content != "" {
				requirePlanReason(t, release, "unexpected_lock_subject")
			}
			runMCPCLIExpect(t, exit, "qualified handback", "apply", "--yes", "--json", "--manifest", project.manifestPath)
			remaining := settingPlan(t, project, exit, "status", "--check")
			if exit == 1 {
				requirePlanReason(t, remaining, "excluded")
			}
			if string(testkit.ReadFile(t, filepath.Join(project.root, ".codex", name))) != "model='local'\n" {
				t.Fatal("release changed host contents")
			}
		})
	}
}
