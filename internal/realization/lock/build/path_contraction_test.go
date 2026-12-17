package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
)

func TestContractPathLockMatchesRebuildAtTheSamePins(t *testing.T) {
	root := t.TempDir()
	shared := []target.Target{target.TargetCodex, target.TargetAntigravityCLI}
	revision := strings.Repeat("a", 40)
	const repo = "https://example.test/skills.git"
	group := mustGitSource(t, repo, "skills", "main")
	notes := projectInstructions(t, "notes", mustGitSource(t, repo, "notes.md", "main"),
		append(slices.Clone(shared), target.TargetClaudeCode))
	skillTargets := append(slices.Clone(shared), target.TargetOpenCode)
	direct := projectCopySkill(t, "local", sourcetest.Local(t, "local", source.LocalSourceModeVendor), skillTargets, true)
	spec := desired.Spec{
		Instructions: []instructions.Instructions{notes},
		Skills:       []skill.Skill{direct},
		SkillSets:    []skill.SkillSet{projectCopySkillSet(t, group, []skill.Selector{desiredtest.Selector(t, "glob:*")}, skillTargets, true)},
		Extensions: []extension.Extension{
			testPiPackageExtension(t, "second", "github:acme/second", target.ScopeProject),
			testPiPackageExtension(t, "first", "github:acme/first", target.ScopeProject),
		},
	}
	resolver := &rootListingResolver{
		root: mustRootListing(t, group, artifact.ResolvedRef(revision), artifact.ArtifactKindDirectory, []string{"oracle", "peer"}),
		artifacts: map[string]resolutionFixture{
			mustSourceID(t, notes.Source()):  {ContentPath: writeFile(t, root, "notes.md", "v1\n"), ResolvedRef: artifact.ResolvedRef(revision)},
			mustSourceID(t, direct.Source()): {ContentPath: writeLowercaseSkillContent(t, root, "local", "---\nname: legacy\ndescription: Local.\n---\n")},
		},
	}
	for _, name := range []string{"oracle", "peer"} {
		child := mustGitSource(t, repo, "skills/"+name, revision)
		resolver.artifacts[mustSourceID(t, child)] = resolutionFixture{
			ContentPath: writeSkillContent(t, root, name, "---\nname: legacy\ndescription: Review.\n---\n"),
			ResolvedRef: artifact.ResolvedRef(revision),
		}
	}
	rebuild := func(excluded desired.UnmanagedSet) (desired.Environment, lock.File) {
		t.Helper()
		recipe := spec
		recipe.Unmanaged = excluded
		env := lockEnvironment(t, recipe)
		file, err := buildWithTestOptions(t.Context(), env, resolver, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return env, file
	}

	oracle := mustEntityID(t, entity.KindSkill, "oracle")
	codex := unmanagedCodexRecipes(t, notes.ID(), oracle, direct.ID())
	combine := func(a, b desired.UnmanagedSet) desired.UnmanagedSet {
		t.Helper()
		set, err := desired.NewUnmanagedSet(append(a.Units(), b.Units()...))
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	others := combine(pathExclusions(t, target.TargetAntigravityCLI, notes.ID(), oracle, direct.ID()),
		pathExclusions(t, target.TargetClaudeCode, notes.ID()))
	others = combine(others, pathExclusions(t, target.TargetOpenCode, oracle, direct.ID()))
	all := combine(codex, others)

	original, before := rebuild(desired.UnmanagedSet{})
	partial, wantPartial := rebuild(codex)
	reverse, wantReverse := rebuild(others)
	inactive, wantInactive := rebuild(all)
	if len(wantInactive.Locked.InactiveSkills()) != 1 || before.Locked.OrderLen() != 1 {
		t.Fatal("expected inactive group membership and independent package order")
	}

	// The authoring boundary starts from a decoded snapshot, not a resolver session.
	data, err := lockfile.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := lockfile.DecodeForRelock(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	check := func(env desired.Environment, prior lock.File, exclude desired.UnmanagedSet, want lock.File) lock.File {
		t.Helper()
		got, err := ContractPathLock(env, prior, exclude)
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != want.Version || lock.BuildDelta(want, got).HasChanges() ||
			!slices.Equal(got.Locked.InactiveSkills(), want.Locked.InactiveSkills()) {
			t.Fatalf("offline contraction differs from rebuild: %+v, inactive: %v",
				lock.BuildDelta(want, got).Counts(), got.Locked.InactiveSkills())
		}
		return got
	}
	first := check(original, loaded, codex, wantPartial)
	second := check(partial, first, others, wantInactive)
	otherFirst := check(original, loaded, others, wantReverse)
	check(reverse, otherFirst, codex, wantInactive)
	check(original, loaded, all, wantInactive)
	check(inactive, second, all, wantInactive)
	check(original, loaded, pathExclusions(t, target.TargetPi, notes.ID()), before)

	withoutRepair := spec
	withoutRepair.Skills = []skill.Skill{projectCopySkill(t, "local", direct.Source(), skillTargets, false)}
	if _, err := ContractPathLock(lockEnvironment(t, withoutRepair), loaded, codex); err == nil {
		t.Fatal("retained a repair after the declaration stopped permitting it")
	}
}

func TestContractPathLockRefusesStaleEvidenceBeforeDroppingIt(t *testing.T) {
	root := t.TempDir()
	codex := []target.Target{target.TargetCodex}
	notes := projectInstructions(t, "notes", mustGitSource(t, "https://example.test/demo.git", "notes.md", "main"), codex)
	skills := sourcetest.Local(t, "skills", source.LocalSourceModeVendor)
	selector := []skill.Selector{desiredtest.Selector(t, "glob:*")}
	group := projectCopySkillSet(t, skills, selector, codex, false)
	spec := desired.Spec{Instructions: []instructions.Instructions{notes}, SkillSets: []skill.SkillSet{group}}
	before, err := buildWithTestOptions(t.Context(), lockEnvironment(t, spec), &rootListingResolver{
		root: mustRootListing(t, skills, "", artifact.ArtifactKindDirectory, []string{"oracle"}),
		artifacts: map[string]resolutionFixture{
			mustSourceID(t, notes.Source()):   {ContentPath: writeFile(t, root, "notes.md", "v1\n"), ResolvedRef: artifact.ResolvedRef(strings.Repeat("a", 40))},
			"local:skills/oracle?mode=vendor": {ContentPath: writeSkill(t, root, "skills/oracle")},
		},
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	exclude := unmanagedCodexRecipes(t, notes.ID(), mustEntityID(t, entity.KindSkill, "oracle"))
	reject := func(spec desired.Spec, prior lock.File, additions desired.UnmanagedSet) {
		t.Helper()
		got, err := ContractPathLock(lockEnvironment(t, spec), prior, additions)
		if err == nil || got.Version != 0 || got.Locked.Len() != 0 || len(got.Locked.InactiveSkills()) != 0 {
			t.Fatalf("expected no candidate, got v%d with %d subjects, err=%v", got.Version, got.Locked.Len(), err)
		}
	}

	reject(spec, lock.File{}, exclude)
	reject(spec, before, unmanagedCodexRecipes(t, mustEntityID(t, entity.KindAgentConfig, "settings")))
	edited := spec
	edited.Instructions = nil
	reject(edited, before, exclude)
	edited.Instructions = []instructions.Instructions{projectInstructions(t, "notes",
		mustGitSource(t, "https://example.test/demo.git", "notes.md", "other"), codex)}
	reject(edited, before, exclude)
	edited.Instructions = []instructions.Instructions{projectInstructions(t, "notes", notes.Source(),
		[]target.Target{target.TargetCodex, target.TargetPi})}
	reject(edited, before, exclude)
	edited = spec
	edited.SkillSets = []skill.SkillSet{projectCopySkillSet(t,
		sourcetest.Local(t, "elsewhere", source.LocalSourceModeVendor), selector, codex, false)}
	reject(edited, before, exclude)
	edited = spec
	edited.Unmanaged = exclude
	reject(edited, before, exclude)
}
