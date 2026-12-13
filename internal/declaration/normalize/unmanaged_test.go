package normalize

import (
	"fmt"
	"slices"
	"testing"
	"testing/quick"

	"github.com/isty2e/daem/internal/declaration"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/target"
)

func TestUnmanagedGroupingAndOrderDoNotChangeSelection(t *testing.T) {
	equal := func(values []byte) bool {
		if len(values) == 0 {
			return true
		}

		targets := []string{"codex", "claude-code"}
		var references []string
		var individual []declaration.Unmanaged
		for _, value := range values {
			reference := fmt.Sprintf("skill/team/item-%02x%%25", value)
			references = append(references, reference)
			for _, selected := range targets {
				individual = append(individual, declaration.Unmanaged{
					Resources: []string{reference}, Scope: "project", Targets: []string{selected},
				})
			}
		}
		slices.Reverse(individual)

		grouped, err := Unmanaged([]declaration.Unmanaged{
			{Resources: references, Scope: "project", Targets: targets},
		})
		if err != nil {
			t.Errorf("grouped declarations rejected: %v", err)
			return false
		}
		split, err := Unmanaged(individual)
		if err != nil {
			t.Errorf("individual declarations rejected: %v", err)
			return false
		}
		return slices.Equal(grouped.Units(), split.Units())
	}
	if err := quick.Check(equal, nil); err != nil {
		t.Fatal(err)
	}
}

func TestUnmanagedResolvesLiteralIdentityWithoutTreatingOmissionAsRelease(t *testing.T) {
	set, err := Unmanaged([]declaration.Unmanaged{
		{Resources: []string{"agent-config/preferences/team%25"}, Scope: "project", Targets: []string{"codex"}, Keys: []string{"/tui/a~1b"}},
		{Resources: []string{"hook_asset/check"}, Scope: "global"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		reference string
		scope     target.Scope
		target    target.Target
		key       string
		hasRecipe bool
		want      desired.ManagementIntent
	}{
		{"agent-config/preferences/team%25", target.ScopeProject, target.TargetCodex, "/tui/a~1b", true, desired.ManagementUnmanaged},
		{"agent-config/preferences/team%25", target.ScopeProject, target.TargetCodex, "/tui/a~1b", false, desired.ManagementUnmanaged},
		{"agent-config/preferences/team%25", target.ScopeProject, target.TargetCodex, "/tui/a/b", true, desired.ManagementManaged},
		{"agent-config/preferences/team%25", target.ScopeProject, target.TargetCodex, "/tui/a~1b/child", true, desired.ManagementManaged},
		{"agent-config/preferences/team%25", target.ScopeGlobal, target.TargetCodex, "/tui/a~1b", false, desired.ManagementOmitted},
		{"agent-config/preferences/team%25", target.ScopeProject, target.TargetClaudeCode, "/tui/a~1b", false, desired.ManagementOmitted},
		{"agent-config/preferences/team%", target.ScopeProject, target.TargetCodex, "/tui/a~1b", true, desired.ManagementManaged},
		{"hook_asset/check", target.ScopeGlobal, "", "", false, desired.ManagementUnmanaged},
	} {
		resource, err := entity.ParsePublicReference(test.reference)
		if err != nil {
			t.Fatal(err)
		}
		key, err := keypath.ParseKeyPath(test.key)
		if err != nil {
			t.Fatal(err)
		}
		unit, err := desired.NewManagementUnit(resource, test.scope, test.target, key)
		if err != nil {
			t.Fatal(err)
		}

		if got := set.Resolve(unit, test.hasRecipe); got != test.want {
			t.Errorf("Resolve(%+v) = %v, want %v", test, got, test.want)
		}
	}
}

func TestUnmanagedRejectsInvalidRowsWithoutPartialResult(t *testing.T) {
	valid := declaration.Unmanaged{
		Resources: []string{"agent-config/preferences"}, Scope: "project", Targets: []string{"codex"}, Keys: []string{"/notify"},
	}
	for name, mutate := range map[string]func(*declaration.Unmanaged){
		"missing resources": func(row *declaration.Unmanaged) { row.Resources = nil },
		"persisted kind":    func(row *declaration.Unmanaged) { row.Resources = []string{"agent_config/preferences"} },
		"group recipe":      func(row *declaration.Unmanaged) { row.Resources = []string{"skill-group/team"} },
		"missing scope":     func(row *declaration.Unmanaged) { row.Scope = "" },
		"missing target":    func(row *declaration.Unmanaged) { row.Targets, row.Keys = nil, nil },
		"empty targets":     func(row *declaration.Unmanaged) { row.Targets, row.Keys = []string{}, nil },
		"asset with target": func(row *declaration.Unmanaged) { row.Resources, row.Keys = []string{"hook_asset/check"}, nil },
		"more than one ID": func(row *declaration.Unmanaged) {
			row.Resources = []string{"agent-config/preferences", "agent-config/other"}
		},
		"more than one host": func(row *declaration.Unmanaged) { row.Targets = []string{"codex", "claude-code"} },
		"non-native key":     func(row *declaration.Unmanaged) { row.Resources = []string{"skill/notify"} },
		"empty keys":         func(row *declaration.Unmanaged) { row.Keys = []string{} },
		"root key":           func(row *declaration.Unmanaged) { row.Keys = []string{""} },
		"invalid escape":     func(row *declaration.Unmanaged) { row.Keys = []string{"/notify/~2"} },
	} {
		t.Run(name, func(t *testing.T) {
			row := valid
			mutate(&row)
			raw := baseManifest(target.TargetCodex)
			raw.Unmanaged = []declaration.Unmanaged{valid, row}
			got, err := Manifest(raw)
			if err == nil || len(got.Unmanaged().Units()) != 0 {
				t.Fatalf("Manifest = %v, %v; want refusal without a partial selection", got.Unmanaged().Units(), err)
			}
		})
	}
}

func TestUnmanagedSelectionStaysFixedWhenSkillGroupExpands(t *testing.T) {
	raw := baseManifest(target.TargetCodex)
	raw.SkillGroups = []declaration.SkillGroup{{Include: []string{"glob:*"}, Source: localSource("skills")}}
	raw.Unmanaged = []declaration.Unmanaged{{Resources: []string{"skill/debug"}, Scope: "project", Targets: []string{"codex"}}}
	original, err := Manifest(raw)
	if err != nil {
		t.Fatal(err)
	}

	raw.Targets = append(raw.Targets, "pi")
	expanded, err := Manifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	group := expanded.SkillSets()[0]
	listing, err := source.NewRootListing(group.Source(), "", artifact.ArtifactKindDirectory, []string{"debug", "lint"})
	if err != nil {
		t.Fatal(err)
	}
	children, err := group.Expand(t.Context(), listing)
	if err != nil {
		t.Fatal(err)
	}

	expanded, err = expanded.WithGeneratedSkills(children)
	if err != nil {
		t.Fatal(err)
	}
	expanded, err = expanded.WithExtensions(expanded.Extensions())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(original.Unmanaged().Units(), expanded.Unmanaged().Units()) {
		t.Fatal("adding a target or expanding recipes changed the explicit selection")
	}

	recipes := expanded.Skills()
	if len(recipes) != 2 {
		t.Fatal("expected both recipes to survive expansion")
	}
	for _, child := range recipes {
		for _, host := range []target.Target{target.TargetCodex, target.TargetPi} {
			unit, err := desired.NewManagementUnit(child.ID(), child.Scope(), host, keypath.KeyPath{})
			if err != nil {
				t.Fatal(err)
			}
			want := desired.ManagementManaged
			if child.ID().Name() == "debug" && host == target.TargetCodex {
				want = desired.ManagementUnmanaged
			}
			if got := expanded.Unmanaged().Resolve(unit, slices.Contains(child.Targets(), host)); got != want {
				t.Errorf("%s/%s: intent = %v, want %v", child.ID(), host, got, want)
			}
		}
	}

	if _, err := expanded.WithGeneratedSkills(children[:1]); err == nil {
		t.Fatal("an unmanaged selection masked a duplicate recipe")
	}
}

func TestUnmanagedConfigKeysFollowOnlyTheirExactPlacement(t *testing.T) {
	raw := baseManifest(target.TargetCodex)
	raw.AgentConfigs = []declaration.AgentConfig{{
		ID: "prefs", Path: "preferences.toml", Source: declaration.AgentConfigSource{Set: true, Source: localSource("prefs.toml")},
	}}
	raw.Unmanaged = []declaration.Unmanaged{
		{Resources: []string{"agent-config/prefs"}, Scope: "project", Targets: []string{"codex"}, Keys: []string{"/a~1b", "/other"}},
		{Resources: []string{"agent-config/prefs"}, Scope: "project", Targets: []string{"pi"}, Keys: []string{"/other"}},
		{Resources: []string{"agent-config/prefs"}, Scope: "global", Targets: []string{"codex"}, Keys: []string{"/other"}},
		{Resources: []string{"agent-config/absent"}, Scope: "project", Targets: []string{"codex"}},
		{Resources: []string{"skill/debug"}, Scope: "project", Targets: []string{"codex"}},
	}
	env, err := Manifest(raw)
	if err != nil {
		t.Fatal(err)
	}

	native, err := env.AgentConfigsOnly()
	if err != nil {
		t.Fatal(err)
	}
	wantNative, err := Unmanaged(raw.Unmanaged[:4])
	if err != nil || !slices.Equal(native.Unmanaged().Units(), wantNative.Units()) {
		t.Fatalf("native selections = %v, want all native rows including unmatched ones: %v", native.Unmanaged().Units(), err)
	}
	selected, err := native.AgentConfigOnly(env.AgentConfigs()[0].ID())
	if err != nil {
		t.Fatal(err)
	}
	wantSelected, err := Unmanaged(raw.Unmanaged[:1])
	if err != nil || !slices.Equal(selected.Unmanaged().Units(), wantSelected.Units()) {
		t.Fatalf("selected keys = %v, want only project Codex prefs: %v", selected.Unmanaged().Units(), err)
	}

	raw.AgentConfigs[0].Ownership = "document"
	if _, err := Manifest(raw); err == nil {
		t.Fatal("accepted key selections for a whole-document recipe")
	}
	raw.Unmanaged[0].Keys = nil
	if _, err := Manifest(raw); err != nil {
		t.Fatalf("keys at a different placement conflicted with document ownership: %v", err)
	}
}

func TestUnmanagedWholeConfigCoversKeysAtOnlyThatPlacement(t *testing.T) {
	set, err := Unmanaged([]declaration.Unmanaged{{
		Resources: []string{"agent-config/preferences"}, Scope: "project", Targets: []string{"codex"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	resource, err := entity.New(entity.KindAgentConfig, "preferences")
	if err != nil {
		t.Fatal(err)
	}
	key, err := keypath.ParseKeyPath("/notify")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		selected target.Target
		want     desired.ManagementIntent
	}{
		{target.TargetCodex, desired.ManagementUnmanaged},
		{target.TargetClaudeCode, desired.ManagementManaged},
	} {
		unit, err := desired.NewManagementUnit(resource, target.ScopeProject, test.selected, key)
		if err != nil {
			t.Fatal(err)
		}

		if got := set.Resolve(unit, true); got != test.want {
			t.Errorf("%s: intent = %v, want %v", test.selected, got, test.want)
		}
	}
}
