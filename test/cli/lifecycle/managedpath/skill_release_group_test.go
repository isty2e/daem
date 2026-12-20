package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/cli"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestSkillReleaseGroupWarnsAboutPossibleNewUser(t *testing.T) {
	for _, name := range []string{"debug", "pretty"} {
		t.Run(name, func(t *testing.T) {
			root, manifest, statePath := prepareSkillReleaseGroup(t, name, "codex")
			before := string(testkit.ReadFile(t, statePath))
			destination := ".agents/skills/" + name
			release := []string{"release", "skill", "debug", "--target", "codex", "--manifest", manifest}
			code, stdout, stderr := testkit.RunCapturedCLI(append(release, "--dry-run")...)
			if code != 0 {
				t.Fatalf("release preview exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			human := strings.ToLower(stdout + stderr)
			for _, want := range []string{"warn", "skill/debug", "group", "antigravity-cli", "project", destination, "adopt"} {
				if !strings.Contains(human, want) {
					t.Errorf("release preview missing %q: %s %s", want, stdout, stderr)
					break
				}
			}

			preview := assertManagedSkillCLI(t, 0, append(release, "--dry-run", "--json")...)
			plan := clijson.DecodePlan(t, []byte(preview))
			testkit.AssertFileContent(t, statePath, before)
			written := assertManagedSkillCLI(t, 0, append(release, "--yes", "--json")...)
			result := clijson.DecodeApplyResult(t, []byte(written))
			for _, handoff := range []*clijson.Handoff{plan.Handoff, result.Handoff} {
				if handoff == nil || !handoff.ChangeRequired || !slices.Equal(handoff.Resources, []string{"skill/debug"}) {
					t.Fatalf("expected only the recorded skill handoff: %+v", handoff)
				}
			}
			if plan.ActionCount != 1 || result.ActionCount != 1 || len(plan.Diagnostics) != 1 || len(result.Diagnostics) != 1 {
				t.Errorf("expected one release and one warning, got preview %d/%+v, result %d/%+v", plan.ActionCount, plan.Diagnostics, result.ActionCount, result.Diagnostics)
			}
			for _, warning := range append(plan.Diagnostics, result.Diagnostics...) {
				text := strings.ToLower(warning.Detail + " " + warning.NextStep)
				if warning.Severity != "warn" || warning.ResourceID != "skill/debug" || warning.Target != "antigravity-cli" || warning.Scope != "project" ||
					!strings.Contains(text, "group") || !strings.Contains(text, destination) || !strings.Contains(text, "adopt") ||
					!strings.Contains(text, "skill/"+name) {
					t.Errorf("expected possible child %s disclosed on skill/debug: %+v", name, warning)
				}

				sameID := name == "debug"
				if strings.Contains(warning.NextStep, "--target antigravity-cli") != sameID {
					t.Errorf("unexpected adoption guidance for skill/%s: %s", name, warning.NextStep)
				}
			}
			assertDebugInstallation(t, root, name, "")
			repeated := assertManagedSkillCLI(t, 0, append(release, "--yes", "--json")...)
			retry := clijson.DecodeApplyResult(t, []byte(repeated))
			if retry.Handoff == nil || retry.Handoff.ChangeRequired || retry.ActionCount != 0 || len(retry.Diagnostics) != 0 {
				t.Fatalf("expected a quiet no-change retry: %+v", retry)
			}

			writeGroupSkill(t, root, name)
			assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
			if name != "debug" {
				// The exclusion follows the released ID, not the directory name.
				assertManagedSkillCLI(t, 0, "apply", "--manifest", manifest, "--manage-existing", "--yes")
				state, err := statefile.Load(t.Context(), statePath)
				if err != nil {
					t.Fatal(err)
				}
				testkit.AssertSkillPathState(t, state, name, "antigravity-cli", "project", destination, testkit.InstalledHash(t, filepath.Join(root, destination)))
				return
			}

			// The same ID still needs explicit consent while Codex remains excluded.
			blocked := assertManagedSkillCLI(t, 1, "apply", "--manifest", manifest, "--manage-existing", "--yes", "--json")
			if actions := clijson.DecodeApplyResult(t, []byte(blocked)).Actions; len(actions) != 1 || !actions[0].RequiresExplicitAdoption {
				t.Fatalf("expected explicit adoption required: %s", blocked)
			}
			assertDebugInstallation(t, root, name, "")
			assertManagedSkillCLI(t, 0, "adopt", "skill", "debug", "--target", "antigravity-cli", "--manifest", manifest, "--yes")
			assertDebugInstallation(t, root, name, "antigravity-cli")
		})
	}
}

func TestSkillReleaseGroupWarnsBeforeConfirmation(t *testing.T) {
	root, manifest, _ := prepareSkillReleaseGroup(t, "pretty", "codex")
	// Retaining the excluded recipe fixes debug, not the possible child pretty.
	testkit.WriteFile(t, root, "daem.toml", string(testkit.ReadFile(t, manifest))+`
[[skill]]
id='debug'
name='pretty'
targets=['codex']
source={path='original',mode='vendor'}
`)
	var out, prompt bytes.Buffer
	confirmed := false
	code := cli.RunWithOptions([]string{"release", "skill", "debug", "--manifest", manifest}, cli.RunOptions{
		Context: t.Context(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &prompt,
		StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
		ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
			if !strings.Contains(out.String(), "skill/pretty") || !strings.Contains(out.String(), "warn") {
				t.Fatalf("missing warning before confirmation: %s", &out)
			}
			// Source membership is not part of a standalone release approval.
			writeGroupSkill(t, root, "pretty")
			confirmed = true
			return "yes", nil
		},
	})
	if code != 0 || !confirmed {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, &out, &prompt)
	}
	assertDebugInstallation(t, root, "pretty", "")
}

func TestSkillReleaseGroupCannotProveExcludedUse(t *testing.T) {
	root, manifest, statePath := prepareSkillReleaseGroup(t, "debug", "antigravity-cli")
	before := string(testkit.ReadFile(t, statePath))
	stdout, stderr, code := runManagedSkillCLI("release", "skill", "debug", "--manifest", manifest, "--yes")
	if code != 1 || !strings.Contains(stderr, "group") || !strings.Contains(stderr, "antigravity-cli") || !strings.Contains(stderr, ".agents/skills/debug") {
		t.Errorf("expected uncertain coverage to block release: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if string(testkit.ReadFile(t, statePath)) != before {
		t.Fatal("release based on a possible covering recipe changed management")
	}
	assertDebugInstallation(t, root, "debug", "codex")
}

func TestSkillReleaseSkipsUnavailableUnselectedListing(t *testing.T) {
	root, manifest, _ := prepareSkillReleaseGroup(t, "debug", "codex")
	writeGroupSkill(t, root, "lint")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	if err := os.RemoveAll(filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}

	// The missing root supplies lint for another target. Releasing debug
	// leaves its directory intact even if the other target could use it.
	assertManagedSkillCLI(t, 0, "apply", "--target", "codex", "--manifest", manifest, "--yes")
	assertDebugInstallation(t, root, "debug", "")
}

func TestSkillReleaseGroupOrdinaryApplyUsesLockedMembership(t *testing.T) {
	for _, tc := range []struct{ members, remainingUser string }{
		{"lint", ""},
		{"lint debug", "antigravity-cli"},
	} {
		t.Run(tc.members, func(t *testing.T) {
			root, manifest, _ := prepareSkillReleaseGroup(t, "debug", "codex")
			for _, name := range strings.Fields(tc.members) {
				writeGroupSkill(t, root, name)
			}
			assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
			release := []string{"release", "skill", "debug", "--manifest", manifest, "--dry-run", "--json"}
			preview := clijson.DecodePlan(t, []byte(assertManagedSkillCLI(t, 0, release...)))
			if preview.ActionCount != 1 || len(preview.Diagnostics) != 1 {
				t.Fatalf("standalone release depended on listing %q: %v", tc.members, preview)
			}

			assertManagedSkillCLI(t, 0, "apply", "--manifest", manifest, "--yes")
			assertDebugInstallation(t, root, "debug", tc.remainingUser)
			if tc.remainingUser == "" {
				retry := clijson.DecodePlan(t, []byte(assertManagedSkillCLI(t, 0, release...)))
				if retry.ActionCount != 0 || len(retry.Diagnostics) != 0 {
					t.Fatal("standalone retry retained an ordinary release")
				}
			}
		})
	}
}

func prepareSkillReleaseGroup(t *testing.T, name, excluded string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	writeGroupSkill(t, root, name)
	testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version=1
targets=['codex']
[[skill]]
id='debug'
name=%q
source={path='skills/%s',mode='vendor'}
`, name, name))
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--manifest", manifest, "--yes")
	assertDebugInstallation(t, root, name, "codex")
	if err := os.Remove(filepath.Join(root, "daem.lock.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`version=1
targets=['codex','antigravity-cli']
[[skill_group]]
targets=['antigravity-cli']
include=['glob:*']
source={path='skills',mode='vendor'}
[[unmanaged]]
resources=['skill/debug']
scope='project'
targets=[%q]
`, excluded))
	return root, manifest, filepath.Join(root, ".daem/state.json")
}

const groupSkillContent = "---\nname: %s\ndescription: example\n---\n"

func writeGroupSkill(t *testing.T, root, name string) {
	t.Helper()
	testkit.WriteFile(t, root, "skills/"+name+"/SKILL.md", fmt.Sprintf(groupSkillContent, name))
}

func assertDebugInstallation(t *testing.T, root, name, consumer string) {
	t.Helper()
	destination := ".agents/skills/" + name
	installed := filepath.Join(root, destination)
	testkit.AssertFileContent(t, filepath.Join(installed, "SKILL.md"), fmt.Sprintf(groupSkillContent, name))
	state, err := statefile.Load(t.Context(), filepath.Join(root, ".daem/state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if consumer == "" {
		testkit.AssertSkillPathStateMissing(t, state, "debug", "project", destination)
		return
	}
	testkit.AssertSkillPathState(t, state, "debug", consumer, "project", destination, testkit.InstalledHash(t, installed))
}
