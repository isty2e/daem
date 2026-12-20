package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/cli"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestSkillGroupRemovalRechecksMatchingRoots(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	testkit.WriteFile(t, root, "daem.toml", `version=1
targets=["codex"]
[[skill_group]]
source={path="first",mode="vendor"}
include=["glob:*"]
[[skill_group]]
source={path="second",mode="vendor"}
include=["glob:*"]
`)
	write := func(group, name string) {
		testkit.WriteFile(t, root, group+"/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: example\n---\n")
	}
	write("first", "alpha")
	write("first", "beta")
	write("second", "gamma")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	installed := filepath.Join(root, ".agents/skills/beta")
	state := filepath.Join(root, ".daem/state.json")
	before := string(testkit.ReadFile(t, state))
	baseline := string(testkit.ReadFile(t, filepath.Join(installed, "SKILL.md")))
	remove := func(relative string) {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(root, relative)); err != nil {
			t.Fatal(err)
		}
	}
	remove("first/beta")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	// Unrelated additions are neither validated nor installed.
	testkit.WriteFile(t, root, "second/independent/invalid", "no skill here")
	var out bytes.Buffer
	confirmed := false
	code := cli.RunWithOptions([]string{"apply", "--manifest", manifest}, cli.RunOptions{
		Context: t.Context(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
		ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
			confirmed = true
			write("second", "beta")
			return "yes", nil
		},
	})
	if !confirmed || code == 0 {
		t.Fatalf("expected the return after approval to stop deletion: %d %s", code, &out)
	}
	check := func(reason string) {
		t.Helper()
		status, stderr, code := runManagedSkillCLI("status", "--json", "--check", "--manifest", manifest)
		plan := clijson.DecodePlan(t, []byte(status))
		found := false
		for _, action := range plan.Actions {
			if action.Destination == ".agents/skills/beta" && action.Reason == reason {
				found = true
			}
		}
		if code == 0 || !found {
			t.Fatalf("wanted %s for beta: %d %s %s", reason, code, status, stderr)
		}
		if _, _, code := runManagedSkillCLI("apply", "--yes", "--manifest", manifest); code == 0 {
			t.Fatalf("allowed deletion with %s", reason)
		}
		testkit.AssertFileContent(t, state, before)
		testkit.AssertFileContent(t, filepath.Join(installed, "SKILL.md"), baseline)
	}
	check("stale_lock")
	remove("second/beta")
	write("first", "beta")
	remove("second")
	check("stale_lock") // A known return survives an unavailable listing.
	remove("first/beta")
	check("missing_live_observation")
	write("second", "gamma")
	write("second", "beta")

	// Only absent-host retirement remains, even though beta has returned.
	remove(".agents/skills/beta")
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("reinstalled an unlocked skill: %v", err)
	}
	assertManagedSkillCLI(t, 0, "status", "--check", "--manifest", manifest)
}

func TestSkillGroupRemovalChecksTheInstalledNameAcrossTargets(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	const header = "version=1\ntargets=['codex','pi']\n"
	const group = "[[skill_group]]\ntargets=['pi']\nsource={path='skills',mode='vendor'}\ninclude=['glob:*']\n"
	const shared = "[skill_group.target.pi]\ninstall_to='.agents/skills'\n"
	const content = "---\nname: beta\ndescription: beta\n---\n"
	testkit.WriteFile(t, root, "old/SKILL.md", content)
	testkit.WriteFile(t, root, "daem.toml", header+
		"[[skill]]\nid='separate'\nname='beta'\ntargets=['codex']\nsource={path='old',mode='vendor'}\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	beta := filepath.Join(root, ".agents/skills/beta")
	testkit.WriteFile(t, root, "skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\n")
	testkit.WriteFile(t, root, "daem.toml", header+group+shared)
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	testkit.WriteFile(t, root, "skills/beta/SKILL.md", content)
	if _, stderr, code := runManagedSkillCLI("apply", "--yes", "--ignore", "--manifest", manifest); code != 1 || !strings.Contains(stderr, "stale_lock") {
		t.Fatalf("expected a stale lock at the shared path, got %d %s", code, stderr)
	}
	testkit.AssertFileContent(t, filepath.Join(beta, "SKILL.md"), content)
	testkit.AssertPathMissing(t, filepath.Join(root, ".agents/skills/alpha"))

	// The same child at Pi's default placement is independent of Codex.
	if err := os.RemoveAll(filepath.Join(root, "skills/beta")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, root, "daem.toml", header+group)
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	testkit.WriteFile(t, root, "skills/beta/SKILL.md", content)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	testkit.AssertPathMissing(t, beta)
	testkit.AssertPathMissing(t, filepath.Join(root, ".pi/skills/beta"))
}

func TestHashOnlySkillBaselineUsesAuthenticatedReleasePaths(t *testing.T) {
	targets := []string{"codex"}
	root, manifest, state, legacy := prepareManagedSkillProject(t, targets)
	const destination = ".agents/skills/oracle"
	installed := filepath.Join(root, destination)
	source := filepath.Join(root, "skills", "oracle")
	installedHash := testkit.InstalledHash(t, installed)
	testkit.WriteFile(t, installed, "runtime/local", "keep until replacement\n")
	for _, digest := range []string{legacy, installedHash} {
		baseline := testkit.SkillPathState(t, "oracle", targets, "project", destination, digest)
		testkit.WriteStatefile(t, state, testkit.Snapshot(t, baseline))
		before := string(testkit.ReadFile(t, state))
		assertManagedSkillCLI(t, 0, "status", "--check", "--manifest", manifest)
		assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
		testkit.AssertFileContent(t, state, before)
	}

	const updated = "---\nname: oracle\ndescription: updated\n---\n"
	testkit.WriteFile(t, source, "SKILL.md", updated)
	testkit.WriteFile(t, source, "new-file", "new\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 1, "apply", "--yes", "--json", "--manifest", manifest)
	testkit.AssertFileContent(t, filepath.Join(installed, "runtime/local"), "keep until replacement\n")

	if err := os.Remove(filepath.Join(source, "new-file")); err != nil {
		t.Fatal(err)
	}
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	testkit.AssertFileContent(t, filepath.Join(installed, "SKILL.md"), updated)
}

func TestStatusDiffComparesOnlyShippedSkillMembers(t *testing.T) {
	root, manifest, _, _ := prepareManagedSkillProject(t, []string{"codex"})
	installed := filepath.Join(root, ".agents", "skills", "oracle")
	source := filepath.Join(root, "skills", "oracle")
	testkit.WriteFile(t, source, "unchanged/nested", "shared unchanged member\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	testkit.WriteFile(t, installed, "future", "private colliding bytes\n")
	testkit.WriteFile(t, source, "future", "now shipped\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)

	testkit.WriteFile(t, installed, "private-note", "user note\n")
	testkit.WriteFile(t, installed, "SKILL.md", "host edit\n")
	report := assertManagedSkillCLI(t, 1, "status", "--diff", "--check", "--manifest", manifest)
	if !strings.Contains(report, "SKILL.md: differs from desired") || !strings.Contains(report, "future: newly shipped") ||
		strings.Contains(report, "private") || strings.Contains(report, "unchanged/") {
		t.Fatalf("unexpected shipped member comparison: %s", report)
	}
	if err := os.Remove(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	report = assertManagedSkillCLI(t, 1, "status", "--diff", "--check", "--manifest", manifest)
	if !strings.Contains(report, "SKILL.md: missing") {
		t.Fatal(report)
	}
}

func TestCopiedSkillPayloadMembership(t *testing.T) {
	root, manifest, _, _ := prepareManagedSkillProject(t, []string{"codex"})
	installed := filepath.Join(root, ".agents", "skills", "oracle")
	source := filepath.Join(root, "skills", "oracle")
	testkit.WriteFile(t, installed, "notes.txt", "not shipped\n")
	testkit.WriteFile(t, installed, "runtime/cache/data", "cache\n")
	if err := os.Symlink("missing", filepath.Join(installed, "runtime", "link")); err != nil {
		t.Fatal(err)
	}
	assertManagedSkillCLI(t, 0, "status", "--check", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	if err := os.Rename(source, source+".away"); err != nil {
		t.Fatal(err)
	}
	if inventory := assertManagedSkillCLI(t, 0, "list", "outputs", "--manifest", manifest); !strings.Contains(inventory, ".agents/skills/oracle") {
		t.Fatalf("missing installed skill without its source: %s", inventory)
	}
	if err := os.Rename(source+".away", source); err != nil {
		t.Fatal(err)
	}

	// Updating another skill must not traverse or replace this skill's runtime tree.
	declaration := string(testkit.ReadFile(t, manifest)) + "\n[[skill]]\nname='other'\nsource={path='skills/other',mode='vendor'}\n"
	testkit.WriteFile(t, root, "daem.toml", declaration)
	testkit.WriteFile(t, root, "skills/other/SKILL.md", "---\nname: other\ndescription: second skill\n---\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	testkit.AssertFileContent(t, filepath.Join(root, ".agents/skills/other/SKILL.md"), "---\nname: other\ndescription: second skill\n---\n")
	testkit.AssertFileContent(t, filepath.Join(installed, "notes.txt"), "not shipped\n")
	if err := os.Chmod(filepath.Join(installed, "notes.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, source, "notes.txt", "now shipped\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	if _, _, code := runManagedSkillCLI("apply", "--yes", "--manifest", manifest); code == 0 {
		t.Fatal("replacement discarded an unsupported link")
	}
	if err := os.Remove(filepath.Join(installed, "runtime", "link")); err != nil {
		t.Fatal(err)
	}
	var interactive bytes.Buffer
	if code := cli.RunWithOptions([]string{"apply", "--manifest", manifest}, cli.RunOptions{
		Context: t.Context(), Stdin: strings.NewReader(""), Stdout: &interactive, Stderr: io.Discard,
		StdinIsTerminal: true, StdoutIsTerminal: true, StderrIsTerminal: true,
		ReadConfirmationLine: func(context.Context, io.Reader, int) (string, error) {
			if !strings.Contains(interactive.String(), "not shipped") {
				t.Fatalf("no disclosure before confirmation: %s", &interactive)
			}
			testkit.WriteFile(t, installed, "runtime/cache/data", "changed at confirmation\n")
			return "yes", nil
		},
	}); code == 0 {
		t.Fatal("replaced an installation whose extra file changed after planning")
	}
	testkit.AssertFileContent(t, filepath.Join(installed, "runtime/cache/data"), "changed at confirmation\n")
	testkit.AssertFileContent(t, filepath.Join(installed, "notes.txt"), "not shipped\n")

	preview, stderr, code := runManagedSkillCLI("apply", "--dry-run", "--json", "--manifest", manifest)
	plan := clijson.DecodePlan(t, []byte(preview))
	disclosures := map[string]bool{}
	for _, action := range plan.Actions {
		disclosures[action.Destination] = action.RemovesAdditionalEntries
	}
	if code != 0 || !disclosures[".agents/skills/oracle"] || disclosures[".agents/skills/other"] {
		t.Fatalf("missing replacement disclosure: %d %s %s", code, preview, stderr)
	}
	assertManagedSkillCLI(t, 0, "apply", "--yes", "--manifest", manifest)
	testkit.AssertFileContent(t, filepath.Join(installed, "notes.txt"), "now shipped\n")
	info, err := os.Stat(filepath.Join(installed, "notes.txt"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("new file inherited extra permissions: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(installed, "runtime")); !os.IsNotExist(err) {
		t.Fatalf("extra directory survived: %v", err)
	}
	testkit.WriteFile(t, installed, "notes.txt", "different\n")
	if err := os.Remove(filepath.Join(source, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	if _, _, code := runManagedSkillCLI("apply", "--yes", "--manifest", manifest); code == 0 {
		t.Fatal("discarded a changed file dropped by the next release")
	}
	testkit.AssertFileContent(t, filepath.Join(installed, "notes.txt"), "different\n")
}

func TestNewlyShippedFileWithIdenticalLocalBytesGetsInstallationMode(t *testing.T) {
	root, manifest, _, _ := prepareManagedSkillProject(t, []string{"codex"})
	installed := filepath.Join(root, ".agents", "skills", "oracle")
	source := filepath.Join(root, "skills", "oracle")
	testkit.WriteFile(t, installed, "notes", "same bytes\n")
	extra := filepath.Join(installed, "notes")
	if err := os.Chmod(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, source, "notes", "same bytes\n")
	assertManagedSkillCLI(t, 0, "lock", "--manifest", manifest)
	result := assertManagedSkillCLI(t, 0, "apply", "--yes", "--json", "--manifest", manifest)
	actions := clijson.DecodeApplyResult(t, []byte(result)).Actions
	if len(actions) != 1 || !actions[0].RemovesAdditionalEntries {
		t.Fatalf("replacement not disclosed: %+v", actions)
	}
	if info, err := os.Stat(extra); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("newly shipped file retained extra permissions: %v, %v", info, err)
	}
	testkit.WriteFile(t, installed, "notes", "changed\n")
	assertManagedSkillCLI(t, 1, "status", "--check", "--manifest", manifest)
}
