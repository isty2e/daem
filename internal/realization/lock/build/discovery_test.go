package build

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	"github.com/isty2e/daem/internal/target"
)

func excludeDiscoveryKey(t *testing.T, config agentconfig.Config, path string) desired.UnmanagedSet {
	t.Helper()
	key, err := keypath.ParseKeyPath(path)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := desired.NewManagementUnit(config.ID(), config.Scope(), config.Target(), key)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := desired.NewUnmanagedSet([]desired.ManagementUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func legacySnapshot(t *testing.T, current lock.File) lock.File {
	t.Helper()
	section, err := lock.NewLockedSection(current.Locked.Subjects(), current.Locked.OrderConstraints(), current.Locked.InactiveSkills()...)
	if err != nil {
		t.Fatal(err)
	}
	return lock.File{Version: lock.LegacyVersion, Locked: section}
}

func discoveryCandidate(t *testing.T, spec desired.Spec, resolver acquisition.Resolver, request DiscoveryRequest) lock.File {
	t.Helper()
	file, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, spec), resolver, Options{Discovery: &request, MaxParallelSourceOps: 4}, nativeDocumentLimits())
	if err != nil {
		t.Fatal(err)
	}
	wire := encodePathLock(t, file)
	decoded, err := lockfile.DecodeForRelock(t.Context(), wire)
	if err != nil || decoded.Version != lock.CurrentVersion || !bytes.Equal(wire, encodePathLock(t, decoded)) {
		t.Fatalf("discovery readback: version=%d err=%v", decoded.Version, err)
	}
	return decoded
}

func TestDiscoveryAtZeroKeepsGitChoicesAcrossPolicyEdits(t *testing.T) {
	requireBuildGit(t)
	repo := t.TempDir()
	runBuildGit(t, repo, "init", "-b", "main")
	runBuildGit(t, repo, "config", "user.email", "daem@example.invalid")
	runBuildGit(t, repo, "config", "user.name", "Agent Env Test")
	writeSkillContent(t, repo, "skills/alpha", "---\nname: alpha\ndescription: Alpha one.\n---\n")
	writeFile(t, repo, "prefs.json", "{\"model\":\"model-at-A\"}")
	a := commitBuildGit(t, repo, "first")
	resolver := nativeDocumentResolver(t, t.TempDir())
	root := mustGitSource(t, repo, "skills", "main")
	group := func(pattern string) skill.SkillSet {
		return projectCopySkillSet(t, root, []skill.Selector{desiredtest.Selector(t, pattern)}, []target.Target{target.TargetCodex}, false)
	}
	config := nativeDocumentConfig(t, "prefs", mustGitSource(t, repo, "prefs.json", "main"), target.TargetCodex, target.ScopeProject, "prefs.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	alpha := mustEntityID(t, entity.KindSkill, "alpha")
	paths := unmanagedCodexRecipes(t, alpha)
	keys := excludeDiscoveryKey(t, config, "/model")
	both, err := desired.NewUnmanagedSet(append(paths.Units(), keys.Units()...))
	if err != nil {
		t.Fatal(err)
	}
	active := desired.Spec{SkillSets: []skill.SkillSet{group("glob:*")}, AgentConfigs: []agentconfig.Config{config}}
	excluded := active
	excluded.Unmanaged = both
	atA := discoveryCandidate(t, active, resolver, DiscoveryRequest{})
	zero := discoveryCandidate(t, excluded, resolver, DiscoveryRequest{})
	wire := encodePathLock(t, zero)
	listing := zero.Locked.SkillListings()
	if len(listing) != 1 || string(listing[0].Revision) != a || len(zero.Locked.InactiveSkills()) != 1 || zero.Locked.Len() != 1 ||
		string(mustExactSupply(t, mustLockedSubject(t, zero, entity.KindAgentConfig, "prefs")).ResolvedRef()) != a || bytes.Contains(wire, []byte("model-at-A")) {
		t.Fatal("zero active items must keep both choices without an installation or excluded key value")
	}

	writeSkillContent(t, repo, "skills/alpha", "---\nname: alpha\ndescription: Alpha two.\n---\n")
	writeSkillContent(t, repo, "skills/beta", "---\nname: beta\ndescription: Beta.\n---\n")
	writeFile(t, repo, "prefs.json", "{\"model\":\"model-at-B\",\"timeout\":30}")
	b := commitBuildGit(t, repo, "second")

	offline, err := ContractPathLock(lockEnvironment(t, active), atA, paths)
	if err != nil {
		t.Fatal(err)
	}
	onlyPaths := active
	onlyPaths.Unmanaged = paths
	contracted, err := ContractKeyLock(lockEnvironment(t, onlyPaths), offline, keys)
	if err != nil || !bytes.Equal(encodePathLock(t, contracted), wire) {
		t.Fatalf("offline contraction differs from first selection at zero: %v", err)
	}

	unrelated := excluded
	extra := nativeLocalSource(t, t.TempDir(), "extra.json", []byte("{\"another\":true}"), 0o600)
	other := nativeDocumentConfig(t, "other", extra, target.TargetCodex, target.ScopeProject, "other.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	unrelated.AgentConfigs = []agentconfig.Config{other, config}
	kept := discoveryCandidate(t, unrelated, resolver, DiscoveryRequest{Previous: &zero})
	onlyOriginal, removed, err := kept.WithoutAgentConfig(other.ID())
	if err != nil || !removed || !bytes.Equal(encodePathLock(t, onlyOriginal), wire) {
		t.Fatalf("unrelated edit refreshed A: %v", err)
	}

	restore := func(file lock.File) lock.File {
		t.Helper()
		configRestored, err := RestoreKeyLock(t.Context(), lockEnvironment(t, excluded), file, keys, resolver, Options{}, nativeDocumentLimits())
		if err != nil {
			t.Fatal(err)
		}
		restored, err := RestorePathLock(t.Context(), lockEnvironment(t, onlyPaths), configRestored, paths, resolver, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return restored
	}
	if !bytes.Equal(encodePathLock(t, restore(zero)), encodePathLock(t, atA)) {
		t.Fatal("restoration followed main instead of recovering A")
	}
	if _, err := zero.Locked.SkillSetChildren(nil, active.SkillSets, desired.UnmanagedSet{}); err == nil {
		t.Fatal("membership alone authorized a skill without supply")
	}
	if got, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, excluded), resolver, Options{Discovery: &DiscoveryRequest{Previous: &zero, Update: &UpdateSelection{Only: &alpha}}}, nativeDocumentLimits()); err == nil || got.Version != 0 || !strings.Contains(err.Error(), "beta") {
		t.Fatalf("new sibling was not reported before widening the update: %v", err)
	}

	atB := discoveryCandidate(t, excluded, resolver, DiscoveryRequest{Previous: &zero, Update: &UpdateSelection{}})
	updates := lock.BuildDelta(zero, atB).SkillListingChanges()
	beta := mustLockedSubject(t, atB, entity.KindSkill, "beta")
	if len(updates) != 1 || updates[0].Before != listing[0] || string(updates[0].After.Revision) != b || string(mustExactSupply(t, beta).ResolvedRef()) != b ||
		len(atB.Locked.InactiveSkills()) != 1 || !atB.Locked.ExcludedKeys().Equal(keys) || bytes.Contains(encodePathLock(t, atB), []byte("model-at-B")) {
		t.Fatal("advance did not re-expand the group and keys together under their exclusions")
	}
	fullB := discoveryCandidate(t, active, resolver, DiscoveryRequest{})
	if !bytes.Equal(encodePathLock(t, restore(atB)), encodePathLock(t, fullB)) {
		t.Fatal("restoration with active siblings changed the surviving projections")
	}

	regrouped := active
	regrouped.SkillSets = []skill.SkillSet{group("glob:a*")}
	narrowed := discoveryCandidate(t, regrouped, resolver, DiscoveryRequest{Previous: &atA})
	if string(narrowed.Locked.SkillListings()[0].Revision) != a {
		t.Fatal("filter change advanced the listing")
	}
	for _, row := range atA.Locked.Subjects() {
		if row.EntityID() == alpha {
			if _, supplied := row.ExactSupply(); supplied {
				continue
			}
			if got, ok := narrowed.Locked.Subject(row.SubjectID()); !ok || !row.Equal(got) {
				t.Fatal("regrouping changed the installation")
			}
		}
	}

	// Neither operation may retry a missing commit against the branch tip.

	missing := &rootListingResolver{}
	if got, err := RestorePathLock(t.Context(), lockEnvironment(t, excluded), zero, paths, missing, Options{}); err == nil || got.Version != 0 {
		t.Fatal("restored a missing member")
	}
	if got, err := RestoreKeyLock(t.Context(), lockEnvironment(t, excluded), zero, keys, missing, Options{}, nativeDocumentLimits()); err == nil || got.Version != 0 {
		t.Fatal("restored a missing key")
	}
	if !slices.Equal(missing.resolved, []string{mustSourceID(t, mustGitSource(t, repo, "skills/alpha", a)), mustSourceID(t, mustGitSource(t, repo, "prefs.json", a))}) || missing.listed != 0 || !bytes.Equal(encodePathLock(t, zero), wire) {
		t.Fatalf("fallback or mutation on failed restore: requests=%v", missing.resolved)
	}
}

func TestDiscoveryKeepsVersionedS3ChoicesButNotWorkingObjects(t *testing.T) {
	specFor := func(version string) source.Source {
		t.Helper()
		spec, err := source.NewS3Source("s3://bucket/prefs.json", version, "", source.S3ObjectFormatFile)
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	current := specFor("")
	config := nativeDocumentConfig(t, "prefs", current, target.TargetCodex, target.ScopeProject, "prefs.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	spec := desired.Spec{AgentConfigs: []agentconfig.Config{config}}
	local := t.TempDir()
	empty := writeFile(t, local, "empty.json", "{}")
	added := writeFile(t, local, "added.json", "{\"model\":42}")
	resolver := stubResolver{artifacts: map[string]resolutionFixture{
		mustSourceID(t, current): {ContentPath: empty, ResolvedRef: "v1"},
	}}
	legacy, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, spec), resolver, Options{}, nativeDocumentLimits())
	if err != nil {
		t.Fatal(err)
	}
	legacy = legacySnapshot(t, legacy)
	if _, err := ContractKeyLock(lockEnvironment(t, spec), legacy, excludeDiscoveryKey(t, config, "/model")); err == nil {
		t.Fatal("offline contraction treated a legacy source as proof of an empty key set")
	}
	resolver.artifacts[mustSourceID(t, specFor("v1"))] = resolutionFixture{ContentPath: empty, ResolvedRef: "v1"}
	resolver.artifacts[mustSourceID(t, current)] = resolutionFixture{ContentPath: added, ResolvedRef: "v2"}
	kept := discoveryCandidate(t, spec, resolver, DiscoveryRequest{Previous: &legacy})
	if kept.Locked.Len() != 1 || lock.BuildDelta(legacy, kept).HasChanges() {
		t.Fatal("upgrading an empty configuration advanced the source")
	}
	id := config.ID()
	advanced := discoveryCandidate(t, spec, resolver, DiscoveryRequest{Previous: &kept, Update: &UpdateSelection{Only: &id}})
	if advanced.Locked.Len() != 2 || mustExactSupply(t, mustLockedSubject(t, advanced, entity.KindAgentConfig, "prefs")).ResolvedRef() != "v2" {
		t.Fatal("did not advance the selected versioned configuration")
	}

	resolver.artifacts[mustSourceID(t, specFor("v1"))] = resolutionFixture{ContentPath: added, ResolvedRef: "v1"}
	resolver.artifacts[mustSourceID(t, current)] = resolutionFixture{ContentPath: added, ResolvedRef: "v1"}
	for _, advance := range []bool{false, true} {
		opts := Options{Discovery: &DiscoveryRequest{Previous: &kept}}
		if advance {
			opts.Discovery.Update = &UpdateSelection{}
		}
		if got, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, spec), resolver, opts, nativeDocumentLimits()); err == nil || got.Version != 0 {
			t.Fatalf("accepted different content under the same immutable version (advance=%t)", advance)
		}
	}

	spec.Unmanaged = unmanagedCodexRecipes(t, config.ID())
	suppressed := discoveryCandidate(t, spec, stubResolver{}, DiscoveryRequest{Previous: &kept})
	if suppressed.Locked.Len() != 0 {
		t.Fatal("whole exclusion retained discovery")
	}
	spec.Unmanaged = desired.UnmanagedSet{}
	resolver.artifacts[mustSourceID(t, current)] = resolutionFixture{ContentPath: empty, ResolvedRef: "null"}
	working := discoveryCandidate(t, spec, resolver, DiscoveryRequest{Previous: &suppressed})
	resolver.artifacts[mustSourceID(t, current)] = resolutionFixture{ContentPath: added, ResolvedRef: "null"}
	if got, err := BuildNativeDocumentsWithOptions(t.Context(), lockEnvironment(t, spec), resolver, Options{Discovery: &DiscoveryRequest{Previous: &kept, Update: &UpdateSelection{}}}, nativeDocumentLimits()); err == nil || got.Version != 0 {
		t.Fatal("replaced an immutable version with a mutable object")
	}
	unchanged := discoveryCandidate(t, spec, stubResolver{}, DiscoveryRequest{Previous: &working, Update: &UpdateSelection{}})
	if lock.BuildDelta(working, unchanged).HasChanges() {
		t.Fatal("updated a working S3 object")
	}
	next := discoveryCandidate(t, spec, resolver, DiscoveryRequest{Previous: &working})
	if next.Locked.Len() != 2 {
		t.Fatal("treated a mutable object as a versioned source")
	}
}

func TestDiscoveryRevisionOnlyChangeAtZero(t *testing.T) {
	root := mustGitSource(t, "https://example.test/demo.git", "skills", "main")
	spec := desired.Spec{
		SkillSets: []skill.SkillSet{projectCopySkillSet(t, root, []skill.Selector{desiredtest.Selector(t, "glob:*")}, []target.Target{target.TargetCodex}, false)},
		Unmanaged: unmanagedCodexRecipes(t, mustEntityID(t, entity.KindSkill, "alpha")),
	}
	list := func(rev string) *rootListingResolver {
		return &rootListingResolver{root: mustRootListing(t, root, artifact.ResolvedRef(strings.Repeat(rev, 40)), artifact.ArtifactKindDirectory, []string{"alpha"})}
	}
	first := discoveryCandidate(t, spec, list("a"), DiscoveryRequest{})
	next := discoveryCandidate(t, spec, list("b"), DiscoveryRequest{Previous: &first, Update: &UpdateSelection{}})
	delta := lock.BuildDelta(first, next)
	if len(delta.Entries()) != 0 || !delta.HasChanges() || len(delta.SkillListingChanges()) != 1 {
		t.Fatal("invisible advance or fabricated installation")
	}
	edited := spec
	edited.SkillSets = []skill.SkillSet{projectCopySkillSet(t, root, []skill.Selector{desiredtest.Selector(t, "glob:a*")}, []target.Target{target.TargetCodex}, false)}
	advanced := discoveryCandidate(t, edited, list("b"), DiscoveryRequest{})
	if len(lock.BuildDelta(first, advanced).SkillListingChanges()) != 1 || len(lock.BuildDelta(next, advanced).SkillListingChanges()) != 0 {
		t.Fatal("filter change hid or invented a revision change")
	}

	if _, err := buildWithTestOptions(t.Context(), lockEnvironment(t, spec), list("b"), Options{Discovery: &DiscoveryRequest{Previous: &first}}); err == nil {
		t.Fatal("accepted a branch reply to the pinned listing request")
	}

	// A different, well-formed revision still contradicts the recorded expansion.
	wire := encodePathLock(t, first)
	a := []byte(first.Locked.SkillListings()[0].Revision)
	for _, replacement := range []string{"", strings.Repeat("b", 40)} {
		changed := bytes.Replace(wire, a, []byte(replacement), 1)
		if got, err := lockfile.DecodeForRelock(t.Context(), changed); err == nil || got.Version != 0 {
			t.Fatal("accepted a missing or substituted listing revision")
		}
	}
}
