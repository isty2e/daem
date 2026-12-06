package configcapture

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/executionidentity"
	"github.com/isty2e/daem/internal/output"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock/nativefragment"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
)

func seedCaptureWholeHistory(t *testing.T, fixture captureWorkflowFixture, scenario string) ([]byte, []byte) {
	t.Helper()
	environment, err := declarationmanifest.Decode(fixture.manifest)
	if err != nil {
		t.Fatal(err)
	}
	config := environment.AgentConfigs()[0]
	placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax()})
	if err != nil {
		t.Fatal(err)
	}
	id := config.ID()
	if scenario == "unrelated-declaration" {
		id, err = entity.New(entity.KindAgentConfig, "other")
		if err != nil {
			t.Fatal(err)
		}
	}
	subject, err := aggregate.AgentConfigDocumentSubject(id, config.Target(), config.Scope())
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedPathState(subject, []target.Target{config.Target()}, config.Scope(), placement.Destination(), artifact.HashFileContent([]byte("different recorded whole content")), realization.PathProjectionFile, realization.PathPermissionsExact, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := durable.NewSnapshot(durable.SnapshotInput{NativeDocumentCommit: 1, ManagedPaths: []durable.ManagedPathState{row}})
	if err != nil {
		t.Fatal(err)
	}
	state, err := statefile.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fixture.paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.paths.StatefilePath, state, 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := fixture.paths.StatefilePath
	if scenario == "foreign" {
		statePath = filepath.Join(fixture.paths.ManifestRoot, "foreign-state")
		if err := os.WriteFile(statePath, []byte("other authority"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	persisted, err := mutation.ObservePersistedDirectoryEntryAuthority(statePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(persisted.Exact(), fixture.paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	host := fixture.host
	if scenario == "binding" {
		host = filepath.Join(fixture.paths.ManifestRoot, "other-host")
		if err := os.WriteFile(host, []byte("same namespace is not proven by bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	observed, err := mutation.ObserveDirectoryEntryAuthority(host)
	if err != nil {
		t.Fatal(err)
	}
	physical, present := observed.Exact()
	if !present {
		t.Fatal("fixture host authority is missing")
	}
	address, err := ownership.NewManagedAddress(physical, output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if scenario == "reserved" {
		claim, err = ownership.NewReservedClaim(address, owner, "capture-pending-operation")
	}
	if err != nil {
		t.Fatal(err)
	}
	binding, err := ownership.NewDocumentBinding(owner, placement.Destination(), physical)
	if err != nil {
		t.Fatal(err)
	}
	claims := []ownership.Claim{claim}
	if scenario == "missing" {
		claims = nil
	}
	registry, err := ownership.NewRegistry(claims, binding)
	if err != nil {
		t.Fatal(err)
	}
	if scenario == "protection" {
		document, err := ownership.NewProtectedDocument([]ownership.DocumentBinding{binding}, 0, 0, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		invocation, err := executionidentity.NewInvocation(strings.Repeat("a", 32))
		if err != nil {
			t.Fatal(err)
		}
		correlation, err := ownership.NewProtectionCorrelation("capture-operation", strings.Repeat("a", 64), strings.Repeat("b", 64))
		if err != nil {
			t.Fatal(err)
		}
		protection, err := ownership.NewArmedProtection(owner, invocation, correlation, []ownership.ProtectedDocument{document})
		if err != nil {
			t.Fatal(err)
		}
		registry, err = ownership.NewRegistryWithProtections([]ownership.Claim{claim}, []ownership.DocumentBinding{binding}, []ownership.PendingProtection{protection})
		if err != nil {
			t.Fatal(err)
		}
	}
	registryBytes, err := ownershipstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(fixture.paths.OwnershipRegistryPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.paths.OwnershipRegistryPath, registryBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return state, registryBytes
}

func TestAgentConfigCaptureAdmitsOwnRecordedWholeNarrowingAndPreservesMetadata(t *testing.T) {
	host := []byte(`{"nested":{"a":42},"unselected":8}`)
	fixture := newCaptureWorkflowFixture(t, "keys", host)
	state, registry := seedCaptureWholeHistory(t, fixture, "same-declaration")
	plan, err := BuildAgentConfigUpdatePlan(t.Context(), AgentConfigUpdateInput{Paths: fixture.paths, Name: "chosen", Keys: []output.KeyPath{captureKey(t, "/nested")}})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if !plan.NarrowingHandoff() || !plan.ReplacesDesiredValues() {
		t.Fatal("recorded whole handoff was hidden from approval")
	}
	if _, err := ExecuteAgentConfigCapture(t.Context(), plan, plan.ApprovalPath()); err != nil {
		t.Fatal(err)
	}
	assertCaptureArtifact(t, fixture.host, host)
	assertCaptureArtifact(t, fixture.paths.StatefilePath, state)
	assertCaptureArtifact(t, fixture.paths.OwnershipRegistryPath, registry)
	if bytes.Equal(plan.SourceBefore(), plan.SourceAfter()) {
		t.Fatal("capture failed to replace desired source values")
	}
}

func TestAgentConfigCaptureRefusesUnqualifiedWholeHistory(t *testing.T) {
	for _, scenario := range []string{"missing", "foreign", "reserved", "unrelated-declaration", "binding", "protection"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := newCaptureWorkflowFixture(t, "keys", []byte(`{"nested":{"a":42}}`))
			state, registry := seedCaptureWholeHistory(t, fixture, scenario)
			source, _ := os.ReadFile(fixture.source)
			plan, err := BuildAgentConfigUpdatePlan(t.Context(), AgentConfigUpdateInput{Paths: fixture.paths, Name: "chosen"})
			if err == nil || plan != nil {
				if plan != nil {
					_ = plan.Close()
				}
				t.Fatal("capture borrowed unsupported ownership")
			}
			if scenario == "missing" && !errors.Is(err, ownership.ErrClaimMissing) {
				t.Fatal("missing claim was hidden by another capture refusal", err)
			}
			assertCaptureArtifact(t, fixture.source, source)
			assertCaptureArtifact(t, fixture.paths.StatefilePath, state)
			assertCaptureArtifact(t, fixture.paths.OwnershipRegistryPath, registry)
		})
	}
}

func TestAgentConfigCaptureDoesNotRequireUnselectedAliasMutationCohort(t *testing.T) {
	fixture := newCaptureWorkflowFixture(t, "keys", []byte(`{"nested":{"a":42},"peer":77}`))
	fixture.manifest = []byte(strings.NewReplacer(
		`scope = "project"`, `scope = "global"`,
		`source = "source.jsonc"`, `source = `+strconv.Quote(fixture.source),
		`source = "alias.jsonc"`, `source = `+strconv.Quote(fixture.alias),
	).Replace(string(fixture.manifest)))
	if err := os.WriteFile(fixture.paths.ManifestPath, fixture.manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(codexhostpath.HomeEnvironmentVariable, filepath.Dir(fixture.host))
	fixture.reselectPaths(t)
	peerPath := filepath.Join(filepath.Dir(fixture.host), "unselected.json")
	if err := os.Remove(peerPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("capture.jsonc", peerPath); err != nil {
		t.Fatal(err)
	}
	environment, err := declarationmanifest.Decode(fixture.manifest)
	if err != nil {
		t.Fatal(err)
	}
	var rows []durable.ManagedAggregateState
	var destinations []output.Destination
	for index, config := range environment.AgentConfigs() {
		content := []byte(`{"nested":{"a":1}}`)
		if index == 1 {
			content = []byte(`{"peer":1}`)
		}
		contributions, err := nativefragment.AgentConfigKeyContributions(t.Context(), config, content, nativeconfig.DocumentLimits())
		if err != nil {
			t.Fatal(err)
		}
		for _, contribution := range contributions {
			row, err := durable.NewManagedAggregateState(contribution.SubjectID(), contribution.Contribution())
			if err != nil {
				t.Fatal(err)
			}
			rows = append(rows, row)
			destinations = append(destinations, row.Contribution().AggregateRoot())
		}
	}
	snapshot, err := durable.NewSnapshot(durable.SnapshotInput{NativeDocumentCommit: 1, ManagedAggregates: rows})
	if err != nil {
		t.Fatal(err)
	}
	state, err := statefile.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fixture.paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.paths.StatefilePath, state, 0o600); err != nil {
		t.Fatal(err)
	}
	persisted, err := mutation.ObservePersistedDirectoryEntryAuthority(fixture.paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(persisted.Exact(), fixture.paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := mutation.ObserveDirectoryEntryAuthority(fixture.host)
	if err != nil {
		t.Fatal(err)
	}
	physical, _ := observed.Exact()
	var claims []ownership.Claim
	var bindings []ownership.DocumentBinding
	for index, row := range rows {
		address, err := ownership.NewManagedAddress(physical, row.Contribution().Contract().Address().Footprint())
		if err != nil {
			t.Fatal(err)
		}
		claim, err := ownership.NewActiveClaim(address, owner)
		if err != nil {
			t.Fatal(err)
		}
		claims = append(claims, claim)
		binding, err := ownership.NewDocumentBinding(owner, destinations[index], physical)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, binding)
	}
	registry, err := ownership.NewRegistry(claims, bindings...)
	if err != nil {
		t.Fatal(err)
	}
	registryBytes, err := ownershipstore.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(fixture.paths.OwnershipRegistryPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.paths.OwnershipRegistryPath, registryBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := BuildAgentConfigUpdatePlan(t.Context(), AgentConfigUpdateInput{Paths: fixture.paths, Name: "chosen", Keys: []output.KeyPath{captureKey(t, "/nested")}})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if _, err := ExecuteAgentConfigCapture(t.Context(), plan, plan.ApprovalPath()); err != nil {
		t.Fatal(err)
	}
	assertCaptureArtifact(t, fixture.paths.StatefilePath, state)
	assertCaptureArtifact(t, fixture.paths.OwnershipRegistryPath, registryBytes)
	assertCaptureArtifact(t, fixture.host, []byte(`{"nested":{"a":42},"peer":77}`))
}
