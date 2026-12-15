package build

import (
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/hook"
	"github.com/isty2e/daem/internal/desired/hookasset"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
)

func TestUpdateSelectsBeforeResolutionAndKeepsOtherSources(t *testing.T) {
	root := t.TempDir()
	a, b := artifact.ResolvedRef(strings.Repeat("a", 40)), artifact.ResolvedRef(strings.Repeat("b", 40))
	repo := "https://example.invalid/project"
	note := mustGitSource(t, repo, "note", "main")
	script := mustGitSource(t, repo, "script", "main")
	fixed := mustGitSource(t, repo, "fixed", string(a))
	local := sourcetest.Local(t, "local", source.LocalSourceModeVendor)
	targets := []target.Target{target.TargetCodex}
	spec := desired.Spec{
		Instructions: []instructions.Instructions{projectInstructions(t, "guide", note, targets)},
		Skills:       []skill.Skill{projectCopySkill(t, "fixed", fixed, targets, false), projectCopySkill(t, "local", local, targets, false)},
		HookAssets:   []hookasset.HookAsset{desiredtest.HookAsset(t, hookasset.Spec{Name: "guard", Source: script, ArtifactKind: hookasset.ArtifactKindFile, Scope: target.ScopeProject, Executable: true})},
		Hooks:        []hook.Hook{desiredtest.Hook(t, hook.Spec{Name: "protect", Event: "Stop", Type: hook.TypeCommand, Command: "sh {hook_file:guard}", Targets: targets, Scope: target.ScopeProject})},
	}
	file := writeFile(t, root, "note", "guide")
	inputs := map[string]resolutionFixture{
		mustSourceID(t, note):   {ContentPath: file, ResolvedRef: a},
		mustSourceID(t, script): {ContentPath: writeFile(t, root, "script", "before"), ResolvedRef: a},
		mustSourceID(t, fixed):  {ContentPath: writeSkill(t, root, "fixed"), ResolvedRef: a},
		mustSourceID(t, local):  {ContentPath: writeSkill(t, root, "local")},
	}
	env := lockEnvironment(t, spec)
	before, err := buildWithTestOptions(t.Context(), env, stubResolver{inputs}, Options{Discovery: &DiscoveryRequest{}})
	if err != nil {
		t.Fatal(err)
	}

	inputs = map[string]resolutionFixture{mustSourceID(t, note): {ContentPath: file, ResolvedRef: b}}
	run := func(only *entity.ID) (lock.File, error) {
		return buildWithTestOptions(t.Context(), env, stubResolver{inputs}, Options{Discovery: &DiscoveryRequest{Previous: &before, Update: &UpdateSelection{Only: only}}})
	}
	id := spec.Instructions[0].ID()
	after, err := run(&id)
	if err != nil {
		t.Fatal(err)
	}
	if delta := lock.BuildDelta(before, after); delta.Counts().Changed != 1 || mustExactSupply(t, mustLockedSubject(t, after, id.Kind(), id.Name())).ResolvedRef() != b {
		t.Fatalf("revision-only update changed other rows: %+v", delta.Counts())
	}
	if result, err := run(nil); err == nil || result.Version != 0 {
		t.Fatal("whole update silently skipped unavailable hook asset")
	}

	inputs[mustSourceID(t, script)] = resolutionFixture{ContentPath: writeFile(t, root, "new", "after"), ResolvedRef: b}
	all, err := run(nil)
	if err != nil {
		t.Fatal(err)
	}
	if delta := lock.BuildDelta(after, all); delta.Counts().Changed != 2 {
		t.Fatalf("expected asset and its projection to change: %+v", delta.Counts())
	}
	for _, value := range spec.Skills {
		id := value.ID()
		if result, err := run(&id); err == nil || result.Version != 0 {
			t.Fatalf("accepted non-moving %q", id)
		}
	}
	spec.Hooks = nil
	env = lockEnvironment(t, spec)
	if result, err := run(&id); err == nil || result.Version != 0 {
		t.Fatal("accepted pending manifest changes")
	}
}

func TestUpdateVerifiesRetainedLegacyKeysBeforeRecordingDiscovery(t *testing.T) {
	root := t.TempDir()
	local := nativeLocalSource(t, root, "prefs.json", []byte("{\"theme\":\"light\"}"), 0o600)
	prefs := nativeDocumentConfig(t, "prefs", local, target.TargetCodex, target.ScopeProject, "prefs.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	spec := desired.Spec{AgentConfigs: []agentconfig.Config{prefs}}
	resolver := nativeDocumentResolver(t, root)
	original := discoveryCandidate(t, spec, resolver, DiscoveryRequest{})
	legacy := legacySnapshot(t, original)
	upgraded := discoveryCandidate(t, spec, resolver, DiscoveryRequest{Previous: &legacy, Update: &UpdateSelection{}})
	if lock.BuildDelta(original, upgraded).HasChanges() {
		t.Fatal("migration changed a working configuration")
	}

	supply, ok := legacy.Locked.ExactSupplySubject(prefs.ID())
	if !ok || legacy.Locked.Len() != 2 {
		t.Fatal("expected one locked source and its setting")
	}
	incomplete, err := lock.NewLockedSection([]lock.LockedSubjectContract{supply}, nil)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Locked = incomplete
	if err := lock.Validate(legacy); err != nil {
		t.Fatal("legacy lock should be structurally readable", err)
	}
	opts := Options{Discovery: &DiscoveryRequest{Previous: &legacy, Update: &UpdateSelection{}}}
	if got, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, spec), resolver, opts, nativeDocumentLimits()); err == nil || got.Version != 0 {
		t.Fatal("certified a legacy source with a missing key")
	}

	retained := discoveryCandidate(t, spec, stubResolver{}, DiscoveryRequest{Previous: &upgraded, Update: &UpdateSelection{}})
	if lock.BuildDelta(upgraded, retained).HasChanges() {
		t.Fatal("reopened or replaced the verified keys")
	}
}

func TestNamedUpdateKeepsTheSelectedGroupPosition(t *testing.T) {
	root := mustGitSource(t, "https://example.test/groups.git", "skills", "main")
	alpha := mustEntityID(t, entity.KindSkill, "alpha")
	beta := mustEntityID(t, entity.KindSkill, "beta")
	spec := desired.Spec{Unmanaged: unmanagedCodexRecipes(t, alpha, beta)}
	for _, name := range []string{"alpha", "beta"} {
		selectors := []skill.Selector{desiredtest.Selector(t, "glob:"+name)}
		spec.SkillSets = append(spec.SkillSets, projectCopySkillSet(t, root, selectors, []target.Target{target.TargetCodex}, false))
	}
	list := func(rev string, names ...string) *rootListingResolver {
		return &rootListingResolver{root: mustRootListing(t, root, artifact.ResolvedRef(strings.Repeat(rev, 40)), artifact.ArtifactKindDirectory, names)}
	}
	before := discoveryCandidate(t, spec, list("a", "alpha", "beta"), DiscoveryRequest{})
	options := Options{Discovery: &DiscoveryRequest{Previous: &before, Update: &UpdateSelection{Only: &beta}}}
	var listed []int
	options.Events = func(event Event) {
		if event.Kind == EventSkillGroupListStarted && event.SkillGroupIndex != nil {
			listed = append(listed, *event.SkillGroupIndex)
		}
	}

	got, err := buildWithTestOptions(t.Context(), lockEnvironment(t, spec), list("b", "alpha"), options)
	if err == nil || got.Version != 0 || !strings.Contains(err.Error(), "skill_group[1]") {
		t.Fatalf("expected the missing match in the second group to block update, got %v", err)
	}
	if len(listed) != 1 || listed[0] != 1 {
		t.Fatalf("progress reported groups %v, want only the second group", listed)
	}
}
