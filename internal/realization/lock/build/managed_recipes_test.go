package build

import (
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
)

func TestBuildOmitsInactiveRecipesBeforeResolvingSources(t *testing.T) {
	consumers := []target.Target{target.TargetCodex}
	notes := projectInstructions(t, "project", sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor), consumers)
	oracle := projectCopySkill(t, "oracle", sourcetest.Local(t, "skills/oracle", source.LocalSourceModeVendor), consumers, false)
	environment := lockEnvironment(t, desired.Spec{
		Instructions: []instructions.Instructions{notes},
		Skills:       []skill.Skill{oracle},
		Unmanaged:    unmanagedCodexRecipes(t, notes.ID(), oracle.ID()),
	})

	file, err := buildWithTestOptions(t.Context(), environment, stubResolver{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	expected, err := refine.ExpectedManagedPaths(environment, file.Locked)
	if err != nil || file.Locked.Len() != 0 || len(expected) != 0 {
		t.Fatalf("inactive recipes: %d lock rows, %d expectations, error %v", file.Locked.Len(), len(expected), err)
	}
}

func TestBuildRetainsActiveConsumersAcrossSkillExpansion(t *testing.T) {
	root := t.TempDir()
	consumers := []target.Target{target.TargetCodex, target.TargetAntigravityCLI}
	skills := sourcetest.Local(t, "skills", source.LocalSourceModeVendor)
	oracle := projectCopySkill(t, "oracle", sourcetest.Local(t, "skills/oracle", source.LocalSourceModeVendor), consumers, false)
	notes := projectInstructions(t, "project", sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor), consumers)
	group := projectCopySkillSet(t, skills, []skill.Selector{desiredtest.Selector(t, "glob:*")}, consumers, false)
	resolver := &rootListingResolver{
		root: mustRootListing(t, skills, "", artifact.ArtifactKindDirectory, []string{"oracle"}),
		artifacts: map[string]resolutionFixture{
			"local:skills/oracle?mode=vendor": {
				SourceID: "local:skills/oracle?mode=vendor", ContentPath: writeSkill(t, root, "skills/oracle"), Kind: artifact.ArtifactKindDirectory,
			},
			"local:notes.md?mode=vendor": {
				SourceID: "local:notes.md?mode=vendor", ContentPath: writeFile(t, root, "notes.md", "shared\n"), Kind: artifact.ArtifactKindFile,
			},
		},
	}

	for _, grouped := range []bool{false, true} {
		spec := desired.Spec{
			Instructions: []instructions.Instructions{notes},
			Unmanaged:    unmanagedCodexRecipes(t, notes.ID(), oracle.ID()),
		}
		if grouped {
			spec.SkillSets = []skill.SkillSet{group}
		} else {
			spec.Skills = []skill.Skill{oracle}
		}
		environment := lockEnvironment(t, spec)
		file, err := buildWithTestOptions(t.Context(), environment, resolver, Options{})
		if err != nil {
			t.Fatal(err)
		}

		children, err := file.Locked.SkillSetChildren(environment.Skills(), environment.SkillSets())
		if err != nil {
			t.Fatal(err)
		}
		expanded, err := environment.WithGeneratedSkills(children)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := refine.ExpectedManagedPaths(expanded, file.Locked)
		if err != nil || len(expected) != 2 || file.Locked.Len() != 4 {
			t.Fatalf("grouped=%t: got %d expectations, %d lock rows, error %v", grouped, len(expected), file.Locked.Len(), err)
		}
		for _, contract := range expected {
			locked, found := file.Locked.Subject(contract.SubjectID())
			body, _ := contract.Realization()
			if !found || !locked.Equal(contract) || !slices.Equal(body.ConsumerTargets(), []target.Target{target.TargetAntigravityCLI}) {
				t.Fatalf("grouped=%t: %s lost the surviving placement: %v", grouped, contract.SubjectID(), body.ConsumerTargets())
			}
		}
		if !expanded.Skills()[0].Equal(oracle) || !slices.Equal(expanded.Instructions()[0].Targets(), notes.Targets()) {
			t.Fatal("locking rewrote the authored recipes")
		}
	}

	onlyCodex := projectCopySkillSet(t, skills, []skill.Selector{desiredtest.Selector(t, "glob:*")}, consumers[:1], false)
	inactive := lockEnvironment(t, desired.Spec{
		SkillSets: []skill.SkillSet{onlyCodex}, Unmanaged: unmanagedCodexRecipes(t, oracle.ID()),
	})
	if _, err := buildWithTestOptions(t.Context(), inactive, resolver, Options{}); err == nil {
		t.Fatal("published a lock without proof of the inactive selector member")
	}
}

func unmanagedCodexRecipes(t *testing.T, resources ...entity.ID) desired.UnmanagedSet {
	t.Helper()
	var units []desired.ManagementUnit
	for _, id := range resources {
		unit, err := desired.NewManagementUnit(id, target.ScopeProject, target.TargetCodex, keypath.KeyPath{})
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit)
	}
	set, err := desired.NewUnmanagedSet(units)
	if err != nil {
		t.Fatal(err)
	}
	return set
}
