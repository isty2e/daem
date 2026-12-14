package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/lockfile"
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

		children, err := file.Locked.SkillSetChildren(environment.Skills(), environment.SkillSets(), environment.Unmanaged())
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
}

func TestBuildKeepsInactiveGroupMembershipWithoutResolvingTheChild(t *testing.T) {
	root := sourcetest.Local(t, "skills", source.LocalSourceModeVendor)
	consumers := []target.Target{target.TargetCodex}
	group := projectCopySkillSet(t, root, []skill.Selector{desiredtest.Selector(t, "glob:*")}, consumers, false)
	inactive := projectCopySkill(t, "alpha", sourcetest.Local(t, "skills/alpha", source.LocalSourceModeVendor), consumers, false)
	environment := lockEnvironment(t, desired.Spec{
		SkillSets: []skill.SkillSet{group}, Unmanaged: unmanagedCodexRecipes(t, inactive.ID()),
	})

	for _, names := range [][]string{{"alpha"}, {"alpha", "beta"}} {
		t.Run(strings.Join(names, "+"), func(t *testing.T) {
			resolver := &rootListingResolver{
				root: mustRootListing(t, root, "", artifact.ArtifactKindDirectory, names),
				artifacts: map[string]resolutionFixture{
					"local:skills/beta?mode=vendor": {
						SourceID: "local:skills/beta?mode=vendor", ContentPath: writeSkill(t, t.TempDir(), "skills/beta"), Kind: artifact.ArtifactKindDirectory,
					},
				},
			}
			file, err := buildWithTestOptions(t.Context(), environment, resolver, Options{})
			if err != nil {
				t.Fatal(err)
			}
			active := len(names) - 1
			if resolver.listed != 1 || len(resolver.resolved) != active || file.Locked.Len() != 2*active {
				t.Fatalf("listings=%d resolved=%v subjects=%d", resolver.listed, resolver.resolved, file.Locked.Len())
			}

			content, err := lockfile.Marshal(file)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := lockfile.DecodeForRelock(t.Context(), content)
			if err != nil {
				t.Fatal(err)
			}
			children, err := loaded.Locked.SkillSetChildren(nil, environment.SkillSets(), environment.Unmanaged())
			if err != nil || len(children) != len(names) || !children[0].Equal(inactive) {
				t.Fatalf("reconstruct group: %v, %v", children, err)
			}
			expanded, err := environment.WithGeneratedSkills(children)
			if err != nil {
				t.Fatal(err)
			}
			paths, err := refine.ExpectedManagedPaths(expanded, loaded.Locked)
			if err != nil || len(paths) != active {
				t.Fatalf("active placements: %v, %v", paths, err)
			}
			if _, err := loaded.Locked.SkillSetChildren(nil, environment.SkillSets(), desired.UnmanagedSet{}); err == nil {
				t.Fatal("reactivated a group member without a new pin")
			}
		})
	}
}

func TestRemovingAgentConfigPreservesInactiveSkillMembership(t *testing.T) {
	directory := t.TempDir()
	document := nativeLocalSource(t, directory, "prompt", []byte("review"), 0o600)
	config := nativeDocumentConfig(t, "prompt", document, target.TargetCodex, target.ScopeProject, "prompts/review.md", agentconfig.OwnershipDocument, agentconfig.SyntaxDefault)

	writeSkill(t, directory, "skills/alpha")
	root := sourcetest.Local(t, "skills", source.LocalSourceModeVendor)
	group := projectCopySkillSet(t, root, []skill.Selector{desiredtest.Selector(t, "glob:*")}, []target.Target{target.TargetCodex}, false)
	id, err := entity.New(entity.KindSkill, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	environment := lockEnvironment(t, desired.Spec{
		AgentConfigs: []agentconfig.Config{config},
		SkillSets:    []skill.SkillSet{group}, Unmanaged: unmanagedCodexRecipes(t, id),
	})
	file, err := BuildNativeDocumentsWithOptions(t.Context(), environment, nativeDocumentResolver(t, directory), Options{}, nativeDocumentLimits())
	if err != nil {
		t.Fatal(err)
	}

	remaining, changed, err := file.WithoutAgentConfig(config.ID())
	if err != nil || !changed || remaining.Locked.Len() != 0 {
		t.Fatalf("remove native config: changed=%t, err=%v", changed, err)
	}
	children, err := remaining.Locked.SkillSetChildren(nil, environment.SkillSets(), environment.Unmanaged())
	if err != nil || len(children) != 1 || children[0].ID() != id {
		t.Fatalf("lost unrelated membership: %v, %v", children, err)
	}
}

func unmanagedCodexRecipes(t *testing.T, resources ...entity.ID) desired.UnmanagedSet {
	t.Helper()
	return pathExclusions(t, target.TargetCodex, resources...)
}

func pathExclusions(t *testing.T, consumer target.Target, resources ...entity.ID) desired.UnmanagedSet {
	t.Helper()
	var units []desired.ManagementUnit
	for _, id := range resources {
		unit, err := desired.NewManagementUnit(id, target.ScopeProject, consumer, keypath.KeyPath{})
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
