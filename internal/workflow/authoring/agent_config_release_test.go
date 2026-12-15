package authoring

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/fileset"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/encoding/configdocument"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
)

type hostReleaseFixture struct {
	paths    daempaths.Paths
	host     string
	before   durable.Snapshot
	registry ownership.Registry
	codec    durable.SnapshotCodec
}

func newHostReleaseFixture(t *testing.T) hostReleaseFixture {
	t.Helper()
	root := t.TempDir()
	configureUnmanageTestHomes(t, root)
	paths := unmanageTestPaths(t, filepath.Join(root, "project"))
	writeUnmanageFile(t, paths.ManifestPath, []byte("version=1\ntargets=['codex']\n[[agent_config]]\nid='preferences'\nscope='project'\npath='config.toml'\nsource='./missing-source.toml'\nownership='keys'\n"))
	id, err := entity.New(entity.KindAgentConfig, "preferences")
	if err != nil {
		t.Fatal(err)
	}
	placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{Target: target.TargetCodex, Scope: target.ScopeProject, Path: "config.toml", Ownership: agentconfig.OwnershipKeys})
	if err != nil {
		t.Fatal(err)
	}
	key, err := output.NewKeyPath("model")
	if err != nil {
		t.Fatal(err)
	}
	footprint, err := output.NewKeyFootprint(key)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := aggregate.NewAgentConfigProjectionContract(target.TargetCodex, target.ScopeProject, placement.Destination(), footprint, "native-toml-v1")
	if err != nil {
		t.Fatal(err)
	}
	document, err := configdocument.Parse(t.Context(), []byte("model=true\n"), configdocument.TOML, configdocument.Limits{MaximumBytes: 4096, MaximumDepth: 32})
	if err != nil {
		t.Fatal(err)
	}
	native, found, err := document.Lookup(key)
	if err != nil || !found {
		t.Fatal("fixture has no model value", err)
	}
	value, err := aggregate.NewManagedContribution(contract, native.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.AgentConfigKeySubject(id, target.TargetCodex, target.ScopeProject, key)
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedAggregateState(subject, value)
	if err != nil {
		t.Fatal(err)
	}
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedAggregates: []durable.ManagedAggregateState{row}, NativeDocumentCommit: 1})
	if err != nil {
		t.Fatal(err)
	}
	codecs, err := nativeconfig.Codecs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	codec, err := statefile.NewNativeCodec(codecs.Contributions())
	if err != nil {
		t.Fatal(err)
	}
	state, err := codec.Encode(before)
	if err != nil {
		t.Fatal(err)
	}
	writeUnmanageFile(t, paths.StatefilePath, state)
	host := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
	writeUnmanageFile(t, host, []byte("model=false\n# user drift\nunmanaged=1\n"))
	stateObservation, err := mutation.ObservePersistedDirectoryEntryAuthority(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(stateObservation.Exact(), paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := mutation.ObservePersistedDirectoryEntryAuthority(host)
	if err != nil {
		t.Fatal(err)
	}
	address, err := ownership.NewManagedAddress(observed.Exact(), footprint)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := ownership.NewDocumentBinding(owner, placement.Destination(), observed.Exact())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := ownership.NewRegistry([]ownership.Claim{claim}, binding)
	if err != nil {
		t.Fatal(err)
	}
	content, err := ownershipstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	writeUnmanageFile(t, paths.OwnershipRegistryPath, content)
	carrier, err := carrierclaim.Marshal(durablecarrier.EmptyGlobalCarrierClaims())
	if err != nil {
		t.Fatal(err)
	}
	writeUnmanageFile(t, paths.CarrierClaimRegistryPath, carrier)
	return hostReleaseFixture{paths: paths, host: host, before: before, registry: registry, codec: codec}
}

// Recovery still admits journals left by the former combined native writer.
// Build the three before/after images directly; current policy edits cannot emit them.
type agentConfigReleaseFile struct {
	role    journalrecord.NativeReleaseFileRole
	path    string
	content []byte
	after   []byte
	mode    os.FileMode
	exists  bool
	write   bool
}

type agentConfigReleaseCandidate struct {
	files []agentConfigReleaseFile
	codec durable.SnapshotCodec
}

func (fixture hostReleaseFixture) legacyRelease(t *testing.T, id string, created time.Time, budget *physicalwork.Budget) (agentConfigReleaseCandidate, journalrecord.NativeRelease) {
	t.Helper()
	ctx := t.Context()
	resource, err := entity.New(entity.KindAgentConfig, "preferences")
	if err != nil {
		t.Fatal(err)
	}
	managements, err := journaldocument.AgentConfigManagements(ctx, fixture.before, resource)
	if err != nil || len(managements) != 1 {
		t.Fatal("fixture lacks managed setting", err)
	}
	after, err := managements[0].RemoveFrom(ctx, fixture.before)
	if err != nil {
		t.Fatal(err)
	}
	state, err := fixture.codec.Encode(after)
	if err != nil {
		t.Fatal(err)
	}

	binding := fixture.registry.DocumentBindings()[0]
	namespace, err := journalrecord.NewNativeReleaseExactNamespace(binding.PathAuthority())
	if err != nil {
		t.Fatal(err)
	}
	bound, err := ownership.PresentDocumentBinding(binding)
	if err != nil {
		t.Fatal(err)
	}
	input := journalrecord.NativeReleaseInput{OperationID: id, CreatedAt: created, Owner: binding.Owner(), Before: fixture.before, Management: managements[0], Namespace: namespace, OwnClaimsBefore: fixture.registry.Claims(), BindingBefore: bound}
	paths := fixture.paths
	candidate := agentConfigReleaseCandidate{codec: fixture.codec, files: []agentConfigReleaseFile{
		{role: journalrecord.NativeReleaseManifest, path: paths.ManifestPath, content: readUnmanageFile(t, paths.ManifestPath), after: []byte("version=1\ntargets=['codex']\n"), mode: 0o600, exists: true, write: true},
		{role: journalrecord.NativeReleaseDefaultLock, path: paths.LockfilePath},
		{role: journalrecord.NativeReleaseState, path: paths.StatefilePath, content: readUnmanageFile(t, paths.StatefilePath), after: state, mode: 0o600, exists: true, write: true},
	}}
	for _, file := range candidate.files {
		observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(file.path, physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			t.Fatal(err)
		}
		exact, present := observed.Exact()
		if !present {
			t.Fatal("fixture requires exact control paths")
		}
		namespace, err := journalrecord.NewNativeReleaseExactNamespace(exact)
		if err != nil {
			t.Fatal(err)
		}
		value := journalrecord.NativeReleaseFileInput{Role: file.role, Target: namespace, BeforeExists: file.exists, Write: file.write}
		if file.exists {
			value.BeforeSHA256, value.BeforeMode = journalrecord.Fingerprint(file.content), file.mode
		}
		if file.write {
			value.AfterSHA256 = journalrecord.Fingerprint(file.after)
		}
		intent, err := journalrecord.NewNativeReleaseFileIntent(value)
		if err != nil {
			t.Fatal(err)
		}
		input.Files = append(input.Files, intent)
	}
	release, err := journalrecord.NewNativeRelease(ctx, input, candidate.codec)
	if err != nil {
		t.Fatal(err)
	}
	return candidate, release
}

func (candidate agentConfigReleaseCandidate) fileTargets() ([]fileset.FileTarget, error) {
	var result []fileset.FileTarget
	for _, file := range candidate.files {
		var target fileset.FileTarget
		var err error
		if file.write && file.role == journalrecord.NativeReleaseState {
			target, err = fileset.NewFileCommitPointWrite(file.path, file.after)
		} else if file.write {
			target, err = fileset.NewFileWrite(file.path, file.after)
		} else {
			target, err = fileset.NewFileRetain(file.path)
		}
		if err != nil {
			return nil, err
		}
		result = append(result, target)
	}
	return result, nil
}
