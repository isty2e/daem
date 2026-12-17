package authoring

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/declaration"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	declarationnormalize "github.com/isty2e/daem/internal/declaration/normalize"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/nativefragment"
	"github.com/isty2e/daem/internal/topology"
)

func readPolicy(t *testing.T, manifest string) policyDeclaration {
	t.Helper()
	doc, err := readPolicyDeclaration([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func policyUnits(t *testing.T, rows ...declaration.Unmanaged) desired.UnmanagedSet {
	t.Helper()
	units, err := declarationnormalize.Unmanaged(rows)
	if err != nil {
		t.Fatal(err)
	}
	return units
}

func requirePolicy(t *testing.T, doc policyDeclaration, want desired.UnmanagedSet) {
	t.Helper()
	if !slices.Equal(doc.environment.Unmanaged().Units(), want.Units()) {
		t.Fatalf("want %v, got %v in:\n%s", want.Units(), doc.environment.Unmanaged().Units(), doc.content)
	}
}

func TestPolicyLiftSplitsGroupedRowsAndClearsEveryCopy(t *testing.T) {
	const recipe = `[[skill_group]]
names = ["oracle", "lint", "other"]
source = { path = "skills", mode = "vendor" }
`
	const untouched = `[[unmanaged]]
resources = ['skill/team/x%25']
scope = 'global'
targets = ['codex']
`
	const original = `version = 1
targets = ["codex", "opencode"]

[[ "unmanaged" ]] # keep the group note
scope = "project"
resources = [
  "skill/oracle", # oracle note
  "skill/lint", "skill/other",
]
targets = ["codex", "opencode"]

` + recipe + `
[[unmanaged]]
resources = ["skill/oracle"]
scope = "project"
targets = ["codex"]

` + untouched
	doc := readPolicy(t, original)
	batch := policyUnits(t, declaration.Unmanaged{Resources: []string{"skill/oracle", "skill/lint"}, Scope: "project", Targets: []string{"codex"}})
	after, err := doc.manage(batch, policyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, after, policyUnits(
		t,
		declaration.Unmanaged{Resources: []string{"skill/oracle", "skill/lint", "skill/other"}, Scope: "project", Targets: []string{"opencode"}},
		declaration.Unmanaged{Resources: []string{"skill/other"}, Scope: "project", Targets: []string{"codex"}},
		declaration.Unmanaged{Resources: []string{"skill/team/x%25"}, Scope: "global", Targets: []string{"codex"}},
	))
	for _, keep := range []string{recipe, untouched, "# keep the group note", "# oracle note"} {
		if strings.Count(string(after.content), keep) != 1 {
			t.Fatalf("lost or repeated %q in:\n%s", keep, after.content)
		}
	}
	again, err := after.manage(batch, policyEvidence{})
	if err != nil || !bytes.Equal(after.content, again.content) {
		t.Fatalf("repeat lift changed declaration: %v\n%s", err, again.content)
	}

	reverse := doc
	for _, ref := range []string{"skill/lint", "skill/oracle"} {
		one := policyUnits(t, declaration.Unmanaged{Resources: []string{ref}, Scope: "project", Targets: []string{"codex"}})
		reverse, err = reverse.manage(one, policyEvidence{})
		if err != nil {
			t.Fatal(err)
		}
	}
	requirePolicy(t, reverse, after.environment.Unmanaged())
	restored, err := after.exclude(batch)
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, restored, doc.environment.Unmanaged())
	if string(doc.content) != original {
		t.Fatal("editing changed the input")
	}
}

func TestPolicyExclusionWithoutRecipeDoesNotAllowBatchLift(t *testing.T) {
	const recipe = `version = 1
targets = ["codex"]

[[skill]]
name = "oracle"
source = { path = "skills/oracle", mode = "vendor" }
`
	doc := readPolicy(t, recipe)
	batch := policyUnits(t, declaration.Unmanaged{Resources: []string{"skill/oracle", "skill/team/x%25"}, Scope: "project", Targets: []string{"codex"}})
	excluded, err := doc.exclude(batch)
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, excluded, batch)
	again, err := excluded.exclude(batch)
	if err != nil || !bytes.Equal(again.content, excluded.content) {
		t.Fatalf("repeated exclusion changed declaration: %v", err)
	}
	if got, err := excluded.manage(batch, policyEvidence{}); err == nil || got.content != nil {
		t.Fatalf("lifted without a second recipe: %v\n%s", err, got.content)
	}
	loaded, err := declarationmanifest.Decode(excluded.content)
	if err != nil || !loaded.Unmanaged().Equal(batch) {
		t.Fatal("ordinary reader did not preserve exact exclusions", err)
	}
}

func TestPolicyLiftUsesQualifiedInactiveMembership(t *testing.T) {
	const recipe = `version = 1
targets = ["codex"]

[[skill_group]]
include = ["glob:*"]
source = { path = "skills", mode = "vendor" }
`
	doc := readPolicy(t, recipe)
	batch := policyUnits(t, declaration.Unmanaged{Resources: []string{"skill/oracle", "skill/lint"}, Scope: "project", Targets: []string{"codex"}})
	before, err := doc.exclude(batch)
	if err != nil {
		t.Fatal(err)
	}
	env := before.environment
	group, err := env.SkillSets()[0].DeclarationIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var matches []lock.InactiveSkill
	for _, unit := range batch.Units() {
		matches = append(matches, lock.InactiveSkill{ID: unit.Resource(), Declaration: group})
	}
	for _, members := range [][]lock.InactiveSkill{matches[:1], matches} {
		section, err := lock.NewLockedSection(nil, nil, members...)
		if err != nil {
			t.Fatal(err)
		}
		after, err := before.manage(batch, policyEvidence{membership: &section})
		if len(members) == 1 {
			if err == nil || after.content != nil {
				t.Fatal("selector text alone supplied a missing member")
			}
			continue
		}
		if err != nil || !bytes.Contains(after.content, []byte(recipe)) {
			t.Fatalf("group was not retained: %v\n%s", err, after.content)
		}
		requirePolicy(t, after, desired.UnmanagedSet{})
	}
}

func TestPolicyKeysHaveIndependentLifetimes(t *testing.T) {
	const config = `version = 1
targets = ["codex"]
[[agent_config]]
id = "prefs"
path = "config.toml"
source = "prefs.toml"
`
	wholeRow := declaration.Unmanaged{Resources: []string{"agent-config/prefs"}, Scope: "project", Targets: []string{"codex"}}
	whole := policyUnits(t, wholeRow)
	keysRow := wholeRow
	keysRow.Keys = []string{"/model", "/path~1name"}
	keys := policyUnits(t, keysRow)
	doc := readPolicy(t, config)
	contributions, err := nativefragment.AgentConfigKeyContributions(t.Context(), doc.environment.AgentConfigs()[0],
		[]byte("model = 'mini'\n\"path/name\" = true\n"), configdocument.Limits{MaximumBytes: 1024, MaximumDepth: 16})
	if err != nil {
		t.Fatal(err)
	}
	supplied := policyEvidence{sourceKeys: make(map[topology.SubjectID]bool)}
	for _, key := range contributions {
		supplied.sourceKeys[key.SubjectID()] = true
	}
	excluded, err := doc.exclude(whole)
	if err != nil {
		t.Fatal(err)
	}
	both, err := excluded.exclude(keys)
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, both, policyUnits(t, wholeRow, keysRow))
	if got, err := both.manage(keys, supplied); err == nil || got.content != nil {
		t.Fatal("key lift silently cleared or ignored a covering exclusion")
	}
	partial, err := both.manage(whole, policyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, partial, keys)
	if got, err := partial.manage(keys, policyEvidence{}); err == nil || got.content != nil {
		t.Fatal("whole placement established source keys")
	}
	missing := keysRow
	missing.Keys = []string{"/model", "/path/name"}
	if got, err := partial.manage(policyUnits(t, missing), supplied); err == nil || got.content != nil {
		t.Fatal("a literal slash in a supplied key was treated as a nested path")
	}
	model := keysRow
	model.Keys = []string{"/model"}
	after, err := partial.manage(policyUnits(t, model), supplied)
	if err != nil {
		t.Fatal(err)
	}
	keysRow.Keys = []string{"/path~1name"}
	requirePolicy(t, after, policyUnits(t, keysRow))
	withoutRecipe := readPolicy(t, "version=1\ntargets=['codex']\n")
	if got, err := withoutRecipe.manage(policyUnits(t, model), supplied); err == nil || got.content != nil {
		t.Fatal("key evidence without a recipe supplied a removed configuration")
	}

	document := readPolicy(t, config+"ownership = 'document'\n")
	if got, err := document.exclude(keys); err == nil || got.content != nil {
		t.Fatal("offered an invalid key exclusion for a whole-document recipe")
	}
}

func TestPolicyInlineArrayPreservesRootAndTargetlessUse(t *testing.T) {
	const root = `version = 1
targets = ["codex"]`
	doc := readPolicy(t, `unmanaged = [
  { resources = ["skill/a"], scope = "project", targets = ["codex"] }, # inline
]
`+root)
	assets := declaration.Unmanaged{Resources: []string{"hook_asset/bootstrap"}, Scope: "global"}
	after, err := doc.exclude(policyUnits(t, assets))
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, after, policyUnits(t, assets, declaration.Unmanaged{Resources: []string{"skill/a"}, Scope: "project", Targets: []string{"codex"}}))
	if !bytes.Contains(after.content, []byte(root)) || !bytes.Contains(after.content, []byte("# inline")) {
		t.Fatalf("lost root fields or comment:\n%s", after.content)
	}
}

func TestPolicyRejectsUnsafeOriginal(t *testing.T) {
	const base = "version=1\ntargets=['codex']\n"
	const row = "[[unmanaged]]\nresources=['skill/a']\ntargets=['codex']\nscope='project'\n"
	for _, extra := range []string{"typo=true\n" + row, row + "typo=true\n", row + "[[unmanaged]]\n", row + "[[skill]]\nname='missing-source'\n"} {
		if got, err := readPolicyDeclaration([]byte(base + extra)); err == nil || got.content != nil {
			t.Fatalf("admitted malformed input:\n%s", extra)
		}
	}
}

func TestPolicyEditsRetainIndependentRecipesAndPlacements(t *testing.T) {
	const recipes = `version = 1
targets = ["codex", "opencode"]

[instructions.project]
source = "notes.md"
targets = ["codex"]

[hook_asset.guard]
source = "guard.sh"
kind = "file"

[[hook]]
name = "guard"
event = "PreToolUse"
command = "guard --check"
targets = ["codex"]

[[mcp_server]]
name = "docs"
transport = "stdio"
command = "docs"
args = ["""\
[[unmanaged]]"""]
targets = ["codex"]

[[extension]]
id = "linter"
carrier = "opencode-plugin"
targets = ["opencode"]
source = { host_source = "@acme/linter@1.2.3" }
`
	doc := readPolicy(t, recipes)
	used := policyUnits(
		t,
		declaration.Unmanaged{Resources: []string{"hook_asset/guard"}, Scope: "project"},
		declaration.Unmanaged{Resources: []string{"instruction/project", "hook/guard", "mcp-server/docs"}, Scope: "project", Targets: []string{"codex"}},
		declaration.Unmanaged{Resources: []string{"extension/linter"}, Scope: "project", Targets: []string{"opencode"}},
	)
	other := policyUnits(t, declaration.Unmanaged{Resources: []string{"extension/linter"}, Scope: "global", Targets: []string{"opencode"}})
	protected, err := doc.exclude(other)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := protected.manage(other, policyEvidence{}); err == nil || got.content != nil {
		t.Fatal("a project recipe supplied a global placement")
	}

	excluded, err := protected.exclude(used)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := excluded.manage(used, policyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	requirePolicy(t, restored, other)
	if !bytes.HasPrefix(restored.content, []byte(recipes)) {
		t.Fatalf("recipe changed:\n%s", restored.content)
	}
}
