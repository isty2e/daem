package build

import (
	"bytes"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
)

func TestRestorePathLockUsesSurvivingPinsAndRefusesFallback(t *testing.T) {
	root := t.TempDir()
	const repo = "https://example.test/demo.git"
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	targets := []target.Target{target.TargetCodex, target.TargetOpenCode}
	notes := projectInstructions(t, "notes", mustGitSource(t, repo, "notes.md", "main"), targets)
	oracle := projectCopySkill(t, "oracle", mustGitSource(t, repo, "skills/oracle", "main"), targets, true)
	spec := desired.Spec{Instructions: []instructions.Instructions{notes}, Skills: []skill.Skill{oracle}}
	full := lockEnvironment(t, spec)
	file := resolutionFixture{ContentPath: writeFile(t, root, "notes.md", "v1\n"), ResolvedRef: artifact.ResolvedRef(a)}
	tree := resolutionFixture{
		ContentPath: writeSkillContent(t, root, "oracle", "---\nname: legacy\ndescription: Use this.\n---\n"),
		ResolvedRef: artifact.ResolvedRef(a),
	}
	sources := map[string]resolutionFixture{
		mustSourceID(t, notes.Source()): file, mustSourceID(t, oracle.Source()): tree,
	}
	original, err := buildWithTestOptions(t.Context(), full, stubResolver{sources}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mustLockedSubject(t, original, entity.KindSkill, "oracle").RepairRecipe(); !ok {
		t.Fatal("expected a shared repair for OpenCode")
	}
	lift := pathExclusions(t, target.TargetOpenCode, notes.ID(), oracle.ID())
	partial, err := ContractPathLock(full, original, lift)
	if err != nil {
		t.Fatal(err)
	}
	spec.Unmanaged = lift
	before := lockEnvironment(t, spec)
	unchanged := encodePathLock(t, partial)

	pinnedFile := mustSourceID(t, mustGitSource(t, repo, "notes.md", a))
	pinnedTree := mustSourceID(t, mustGitSource(t, repo, "skills/oracle", a))
	sources[pinnedTree] = tree
	delete(sources, mustSourceID(t, oracle.Source()))

	// B is available with identical bytes. It cannot stand in for A.
	fileB := file
	fileB.ResolvedRef = artifact.ResolvedRef(b)
	sources[mustSourceID(t, notes.Source())] = fileB
	resolver := &rootListingResolver{artifacts: sources}
	reject := func(env desired.Environment, units desired.UnmanagedSet) {
		t.Helper()
		got, err := RestorePathLock(t.Context(), env, partial, units, resolver, Options{})
		if err == nil || got.Version != 0 || got.Locked.Len() != 0 {
			t.Fatalf("got a partial candidate: v%d, %d subjects, err=%v", got.Version, got.Locked.Len(), err)
		}
		if !bytes.Equal(encodePathLock(t, partial), unchanged) || !before.Unmanaged().ExcludesResource(notes.ID(), notes.Scope(), target.TargetOpenCode) {
			t.Fatal("failed restoration mutated the prior snapshot or policy")
		}
	}
	reject(before, pathExclusions(t, target.TargetPi, notes.ID()))
	reject(before, pathExclusions(t, target.TargetOpenCode, oracle.ID(), mustEntityID(t, entity.KindSkill, "missing")))
	stale := spec
	stale.Instructions = nil
	reject(lockEnvironment(t, stale), pathExclusions(t, target.TargetOpenCode, oracle.ID()))
	if len(resolver.resolved) != 0 {
		t.Fatalf("unqualified request read %v", resolver.resolved)
	}

	reject(before, lift)
	sources[pinnedFile] = resolutionFixture{ContentPath: writeFile(t, root, "other", "different\n"), ResolvedRef: artifact.ResolvedRef(a)}
	reject(before, lift)
	sources[pinnedFile] = file
	got, err := RestorePathLock(t.Context(), before, partial, lift, resolver, Options{})
	if err != nil || !bytes.Equal(encodePathLock(t, got), encodePathLock(t, original)) {
		t.Fatalf("restoration did not recover the original lock: %v", err)
	}
	repeated, err := RestorePathLock(t.Context(), full, got, lift, stubResolver{}, Options{})
	if err != nil || lock.BuildDelta(got, repeated).HasChanges() {
		t.Fatalf("repeated restoration changed the lock or requested sources: %v", err)
	}

	// Dropping the last consumer of this same branch permits a fresh choice.
	all, err := desired.NewUnmanagedSet(append(lift.Units(), unmanagedCodexRecipes(t, notes.ID()).Units()...))
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := ContractPathLock(before, partial, all)
	if err != nil {
		t.Fatal(err)
	}
	spec.Unmanaged = all
	delete(sources, pinnedTree)
	fresh, err := RestorePathLock(t.Context(), lockEnvironment(t, spec), dropped, unmanagedCodexRecipes(t, notes.ID()), resolver, Options{})
	if err != nil {
		t.Fatal(err)
	}
	choice := mustExactSupply(t, mustLockedSubject(t, fresh, entity.KindInstructions, "notes"))
	if string(choice.ResolvedRef()) != b || string(choice.SourceID()) != mustSourceID(t, notes.Source()) {
		t.Fatalf("expected the current main at B, got %v", choice)
	}
}

func TestRestorePathLockRejectsIncompatibleReturningConsumer(t *testing.T) {
	root := t.TempDir()
	value := projectCopySkill(t, "oracle", sourcetest.Local(t, "oracle", source.LocalSourceModeVendor),
		[]target.Target{target.TargetCodex, target.TargetOpenCode}, true)
	excluded := pathExclusions(t, target.TargetOpenCode, value.ID())
	env := lockEnvironment(t, desired.Spec{Skills: []skill.Skill{value}, Unmanaged: excluded})
	resolver := stubResolver{map[string]resolutionFixture{
		mustSourceID(t, value.Source()): {ContentPath: writeSkillContent(t, root, "oracle",
			"---\nname: oracle\ndescription: "+strings.Repeat("x", 1025)+"\n---\n")},
	}}
	prior, err := buildWithTestOptions(t.Context(), env, resolver, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := RestorePathLock(t.Context(), env, prior, excluded, resolver, Options{})
	if err == nil || got.Version != 0 {
		t.Fatalf("incompatible OpenCode target accepted: version=%d, err=%v", got.Version, err)
	}
}

func encodePathLock(t *testing.T, file lock.File) []byte {
	t.Helper()
	data, err := lockfile.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
