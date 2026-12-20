package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output/hostpath"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
	"github.com/isty2e/daem/test/outputtest"
	"github.com/isty2e/daem/test/ownershiptest"
)

func TestOrdinaryApplyReservesRegistryOnlyForMissingState(t *testing.T) {
	manifest, _ := applyMetadataTransactionFixture(t)
	paths := applyTestPaths(t, filepath.Dir(manifest))
	for _, state := range []string{"absent", "present"} {
		t.Run(state, func(t *testing.T) {
			want := operationplan.NewBuilder(operationplan.RevisionsFirstEffect, nil, 0)
			if state == "absent" {
				if err := want.AddOwnershipRegistry(paths.OwnershipRegistryPath, mutation.AccessShared, "missing-state-admission"); err != nil {
					t.Fatal(err)
				}
			} else {
				writeApplyStatefile(t, paths.StatefilePath, durable.EmptySnapshot())
			}

			prepared, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest})
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()
			var registry []operationplan.Fact
			for _, fact := range prepared.lifecycle.authorityEvidence.facts {
				if fact.Kind() == operationplan.FactOwnershipRegistry {
					registry = append(registry, fact)
				}
			}
			if !slices.Equal(registry, want.Compile().Facts()) {
				t.Fatalf("unexpected registry reservation for %s State: %+v", state, registry)
			}
		})
	}
}

func TestBuildApplyAuthorityEvidenceCoversAuthoritativePaths(t *testing.T) {
	planned := applyAuthorityTestPlan(t)
	rootAuthority, err := planned.projectRoot.Authority()
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := buildApplyAuthorityEvidence(t.Context(), planned)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence.domains) != 19 {
		t.Fatalf("domain count = %d, want 19 with recovery, state-directory, shared metadata and Registry pairs", len(evidence.domains))
	}
	wantDocumentRequest := mutation.PhysicalAuthorityRequest{
		Path:   filepath.Join(rootAuthority.PhysicalRoot(), ".claude", "skills", "review"),
		Target: string(target.TargetClaudeCode), Scope: string(target.ScopeProject),
	}
	if len(evidence.documentWriteRequests) != 1 || evidence.documentWriteRequests[0] != wantDocumentRequest {
		t.Fatalf("compiled document requests = %#v, want %#v", evidence.documentWriteRequests, wantDocumentRequest)
	}
	if len(evidence.firstEffectRevisions) != 11 {
		t.Fatalf(
			"first-effect revision count = %d, want 11: %#v",
			len(evidence.firstEffectRevisions),
			evidence.firstEffectRevisions,
		)
	}
	metadataTransactionPath, err := fileset.FileSetAuthorityPath(planned.context.Paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	globalMetadataPath, err := recoverygate.GlobalMetadataAuthorityPath(planned.context.Paths)
	if err != nil {
		t.Fatal(err)
	}
	declarationAuthority := map[mutation.RevisionRequest]bool{
		mutation.NewBoundedContentRevisionRequest(
			planned.result.ManifestPath,
			mutation.PathEffectDirectoryEntry,
		): false,
		mutation.NewBoundedContentRevisionRequest(
			planned.result.ManifestPath,
			mutation.PathEffectReferent,
		): false,
		mutation.NewBoundedContentRevisionRequest(
			planned.result.LockfilePath,
			mutation.PathEffectDirectoryEntry,
		): false,
		mutation.NewBoundedContentRevisionRequest(
			planned.result.LockfilePath,
			mutation.PathEffectReferent,
		): false,
	}
	for _, fact := range evidence.facts {
		request := mutation.NewBoundedContentRevisionRequest(fact.Path(), fact.Effect())
		if _, expected := declarationAuthority[request]; expected &&
			fact.Kind() == operationplan.FactLogical &&
			fact.Access() == mutation.AccessShared {
			declarationAuthority[request] = true
		}
	}
	for request, found := range declarationAuthority {
		if !found {
			t.Fatalf("missing declaration authority fact %#v", request)
		}
	}

	want := map[mutation.RevisionRequest]bool{
		mutation.NewBoundedContentRevisionRequest(globalMetadataPath, mutation.PathEffectDirectoryEntry):           false,
		mutation.NewBoundedContentRevisionRequest(globalMetadataPath, mutation.PathEffectReferent):                 false,
		mutation.NewBoundedContentRevisionRequest(planned.result.StatefilePath, mutation.PathEffectDirectoryEntry): false,
		mutation.NewBoundedContentRevisionRequest(planned.result.StatefilePath, mutation.PathEffectReferent):       false,
		mutation.NewBoundedContentRevisionRequest(
			planned.context.Paths.RecoveryDir,
			mutation.PathEffectDirectoryEntry,
		): false,
		mutation.NewBoundedContentRevisionRequest(
			planned.context.Paths.RecoveryDir,
			mutation.PathEffectReferent,
		): false,
		mutation.NewBoundedContentRevisionRequest(metadataTransactionPath, mutation.PathEffectDirectoryEntry): false,
		mutation.NewBoundedContentRevisionRequest(
			filepath.Join(planned.context.Paths.ManifestRoot, "skills", "review"),
			mutation.PathEffectDirectoryEntry,
		): false,
		mutation.NewBoundedContentRevisionRequest(
			filepath.Join(planned.context.Paths.ManifestRoot, "skills", "review"),
			mutation.PathEffectReferent,
		): false,
		mutation.NewInstalledContentRevisionRequest(
			filepath.Join(rootAuthority.PhysicalRoot(), ".claude", "skills", "review"),
			mutation.PathEffectDirectoryEntry,
		): false,
		mutation.NewInstalledContentRevisionRequest(
			filepath.Join(rootAuthority.PhysicalRoot(), ".claude", "skills", "review"),
			mutation.PathEffectReferent,
		): false,
	}
	for _, request := range evidence.firstEffectRevisions {
		if request.Path == planned.result.ManifestPath ||
			request.Path == planned.result.LockfilePath {
			t.Fatalf("declaration leaked into generic first-effect revisions: %#v", request)
		}
		if _, ok := want[request]; !ok {
			t.Fatalf("unexpected revision request %#v", request)
		}
		want[request] = true
	}
	for request, found := range want {
		if !found {
			t.Fatalf("missing revision request %#v", request)
		}
	}

	repeated, err := buildApplyAuthorityEvidence(t.Context(), planned)
	if err != nil {
		t.Fatal(err)
	}
	if !evidence.authorityFingerprint.Equal(repeated.authorityFingerprint) {
		t.Fatal("same authority facts produced different fingerprints")
	}

	changed := planned
	changed.assessment.Reconciliation = applyAuthorityManagedPathPlan(
		t,
		"review",
		"other",
		"desired",
		target.TargetClaudeCode,
		target.ScopeProject,
		stateauthority.Authority{},
		nil,
	)
	changedEvidence, err := buildApplyAuthorityEvidence(t.Context(), changed)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.authorityFingerprint.Equal(changedEvidence.authorityFingerprint) {
		t.Fatal("authority fingerprint ignored destination change")
	}
}

func TestProjectOnlyManagedApplyRetainsRegistryReadLeaseForRollback(t *testing.T) {
	planned := applyAuthorityTestPlan(t)
	if planned.nativePlan != nil {
		t.Fatal("fixture must not rely on native-plan Registry authority")
	}
	for _, decision := range planned.assessment.Reconciliation.MutatingManagedPaths() {
		if decision.InvolvesScope(target.ScopeGlobal) {
			t.Fatal("fixture must not rely on ordinary global claim settlement")
		}
	}
	evidence, err := buildApplyAuthorityEvidence(t.Context(), planned)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence.documentWriteRequests) != 1 {
		t.Fatal("project-only managed writes did not select their document namespace")
	}
	store, err := mutation.NewStore(planned.context.Paths.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	leases, err := store.Acquire(t.Context(), evidence.domains...)
	if err != nil {
		t.Fatal(err)
	}
	defer leases.Release()
	for _, effect := range []mutation.PathEffect{mutation.PathEffectDirectoryEntry, mutation.PathEffectReferent} {
		reader, err := mutation.NewLogicalPathDomain(mutation.LogicalPathRequest{Path: planned.context.Paths.OwnershipRegistryPath, Access: mutation.AccessShared, Effect: effect})
		if err != nil {
			t.Fatal(err)
		}
		shared, err := store.Acquire(t.Context(), reader)
		if err != nil {
			t.Fatal("the existing project apply lease unnecessarily excludes another reader", err)
		}
		if err := shared.Release(); err != nil {
			t.Fatal(err)
		}
		writer, err := mutation.NewLogicalPathDomain(mutation.LogicalPathRequest{Path: planned.context.Paths.OwnershipRegistryPath, Access: mutation.AccessExclusive, Effect: effect})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		other, acquireErr := store.Acquire(ctx, writer)
		cancel()
		if acquireErr == nil {
			_ = other.Release()
		}
		if !errors.Is(acquireErr, context.DeadlineExceeded) {
			t.Fatalf("Registry publication raced project apply/compensation: %v", acquireErr)
		}
	}
}

func TestApplyOperationFingerprintBindsPlanAndDelegateMode(t *testing.T) {
	planned := applyAuthorityTestPlan(t)
	base, err := applyOperationFingerprint(planned, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := applyOperationFingerprint(planned, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	if !base.Equal(repeated) {
		t.Fatal("same apply operation produced different fingerprints")
	}
	dryRun, err := applyOperationFingerprint(planned, reconcile.ContextDryRun)
	if err != nil {
		t.Fatal(err)
	}
	if base.Equal(dryRun) {
		t.Fatal("fingerprint ignored delegate policy mode")
	}

	disclosureChanged := planned
	disclosureChanged.result.Reconciliation = reconcile.Result{}
	disclosureFingerprint, err := applyOperationFingerprint(disclosureChanged, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	if !base.Equal(disclosureFingerprint) {
		t.Fatal("fingerprint depended on disclosure plan instead of canonical assessment")
	}

	changed := planned
	changed.assessment.Reconciliation = applyAuthorityManagedPathPlan(
		t,
		"review",
		"review",
		"changed",
		target.TargetClaudeCode,
		target.ScopeProject,
		stateauthority.Authority{},
		nil,
	)
	changedFingerprint, err := applyOperationFingerprint(changed, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	if base.Equal(changedFingerprint) {
		t.Fatal("fingerprint ignored executable plan change")
	}

	diagnosticChanged := planned
	diagnosticChanged.result.Diagnostics = []findings.Diagnostic{{
		Severity: findings.SeverityWarn,
		Code:     "skill_discovery_duplicate_retained",
		Detail:   "new pre-mutation observation",
	}}
	diagnosticFingerprint, err := applyOperationFingerprint(diagnosticChanged, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	if base.Equal(diagnosticFingerprint) {
		t.Fatal("fingerprint ignored changed pre-mutation diagnostics")
	}
}

func TestApplyOperationFingerprintIncludesStatefileSemanticsWitness(t *testing.T) {
	planned := applyAuthorityTestPlan(t)
	statefilePath := planned.context.Paths.StatefilePath
	manifestPath := planned.context.Paths.ManifestPath
	exactOwner, err := stateauthority.New(pathtest.Exact(statefilePath), manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	planned.assessment.Owner = exactOwner
	base, err := applyOperationFingerprint(planned, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}

	changed := planned
	changed.assessment.Owner, err = stateauthority.New(
		pathtest.DarwinCaseSensitive(statefilePath),
		manifestPath,
	)
	if err != nil {
		t.Fatal(err)
	}
	changedFingerprint, err := applyOperationFingerprint(changed, reconcile.ContextApply)
	if err != nil {
		t.Fatal(err)
	}
	if base.Equal(changedFingerprint) {
		t.Fatal("statefile semantics witness did not change apply operation fingerprint")
	}
}

func TestOwnershipFingerprintDistinguishesAndOrdersPathAuthorityKinds(t *testing.T) {
	root := t.TempDir()
	namespace := filepath.Join(root, "skills")
	candidate := filepath.Join(namespace, "Caf\u00e9")
	exactAuthority := pathtest.DarwinCaseSensitive(candidate)
	address, err := ownership.NewManagedAddressFromLegacy(exactAuthority, "")
	if err != nil {
		t.Fatal(err)
	}
	firstDestination := outputtest.Parse(t, "~/.agents/skills/first")
	secondDestination := outputtest.Parse(t, "~/.agents/skills/second")
	second, err := observe.NewExactOwnershipObservationFromLegacy(
		secondDestination,
		"",
		address,
		ownership.NoClaim(),
	)
	if err != nil {
		t.Fatal(err)
	}
	first, err := observe.NewExactOwnershipObservationFromLegacy(
		firstDestination,
		"",
		address,
		ownership.NoClaim(),
	)
	if err != nil {
		t.Fatal(err)
	}
	provisionalAuthority, err := pathauthority.NewProvisional(
		candidate,
		exactAuthority.Witness(),
		namespace,
		pathtest.DarwinCaseSensitive(namespace).Witness(),
	)
	if err != nil {
		t.Fatal(err)
	}
	provisional, err := observe.NewProvisionalOwnershipObservationFromLegacy(
		outputtest.Parse(t, "~/.agents/skills/provisional"),
		"",
		provisionalAuthority,
		ownership.NoClaim(),
	)
	if err != nil {
		t.Fatal(err)
	}

	exactRows := ownershipFingerprintFacts([]observe.OwnershipObservation{second, first})
	if len(exactRows) != 2 || exactRows[0].Destination != firstDestination.String() ||
		exactRows[1].Destination != secondDestination.String() {
		t.Fatalf("same-authority rows are not destination ordered: %#v", exactRows)
	}
	provisionalRows := ownershipFingerprintFacts([]observe.OwnershipObservation{provisional})
	if len(provisionalRows) != 1 || provisionalRows[0].AuthorityKind != "provisional" ||
		provisionalRows[0].ProvisionalCandidateKey == "" ||
		provisionalRows[0].PathAuthority.Key != "" {
		t.Fatalf("provisional fingerprint facts = %#v", provisionalRows)
	}
	if exactRows[0].AuthorityKind == provisionalRows[0].AuthorityKind {
		t.Fatal("exact and provisional ownership observations share one fingerprint kind")
	}
}

func TestAggregateFingerprintRowsExcludeUnmanagedDocumentValues(t *testing.T) {
	root := t.TempDir()
	paths := applyTestPaths(t, root)
	selection := applyMCPSelection(t)
	configPath := filepath.Join(root, ".mcp.json")
	writeConfig := func(secret string) {
		t.Helper()
		writeApplyFile(t, configPath, `{
  "mcpServers": {
    "unmanaged": {
      "type": "stdio",
      "command": "keep-me",
      "env": {
        "TOKEN": "`+secret+`"
      }
    }
  }
}
`)
	}
	planRows := func(command string) []aggregateFingerprintFacts {
		t.Helper()
		environment := applyMCPEnvironment(
			t,
			"managed",
			target.TargetClaudeCode,
			command,
			nil,
			nil,
		)
		locked, _ := applyMCPLockfile(t, "managed", command, nil)
		assessment := buildAggregateApplyAssessment(
			t,
			paths,
			environment,
			locked,
			selection,
			false,
		)
		return aggregateFingerprintRows(assessment.Reconciliation.Aggregates())
	}

	writeConfig("SECRET_ALPHA")
	first := planRows("managed-v1")
	writeConfig("SECRET_BETA")
	second := planRows("managed-v1")
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("unmanaged document value changed semantic fingerprint rows:\nfirst = %#v\nsecond = %#v", first, second)
	}

	changedDesired := planRows("managed-v2")
	if reflect.DeepEqual(second, changedDesired) {
		t.Fatal("selected desired contribution change did not change semantic fingerprint rows")
	}
}

func TestProjectAuthorityPathCoalescesSymlinkAliasToPhysicalRoot(t *testing.T) {
	parent := t.TempDir()
	physical := filepath.Join(parent, "physical-project")
	if err := os.Mkdir(physical, 0o700); err != nil {
		t.Fatalf("create physical project root: %v", err)
	}
	alias := filepath.Join(parent, "project-alias")
	if err := os.Symlink(physical, alias); err != nil {
		t.Fatalf("create project-root alias: %v", err)
	}
	planned := commandPlan{
		result: CommandResult{
			Reconciliation: applyAuthorityManagedPathPlan(
				t,
				"review",
				"review",
				"desired",
				target.TargetCodex,
				target.ScopeProject,
				stateauthority.Authority{},
				nil,
			),
		},
		assessment: readiness.Assessment{},
		context:    commandContext{Paths: daempaths.Paths{ManifestRoot: alias}},
	}
	planned.assessment.Reconciliation = planned.result.Reconciliation.Clone()
	captureApplyProjectRootForTest(t, &planned)
	defer closeCommandPlan(&planned)
	decision := planned.result.Reconciliation.ManagedPaths()[0]
	path, err := projectDestinationAuthorityPathFor(planned, decision.Scope(), decision.Destination())
	if err != nil {
		t.Fatalf("projectDestinationAuthorityPath returned error: %v", err)
	}
	wantDestination := filepath.Join(".agents", "skills", "review")
	want, err := filepath.EvalSymlinks(filepath.Join(physical, wantDestination))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("resolve expected physical destination: %v", err)
	}
	if os.IsNotExist(err) {
		resolvedRoot, resolveErr := filepath.EvalSymlinks(physical)
		if resolveErr != nil {
			t.Fatalf("resolve physical root: %v", resolveErr)
		}
		want = filepath.Join(resolvedRoot, wantDestination)
	}
	if path != want {
		t.Fatalf("authority path = %q, want physical alias-coalesced path %q", path, want)
	}
}

func TestProjectAuthorityPathRejectsInvalidScopeInsteadOfUsingLexicalFallback(t *testing.T) {
	planned := applyAuthorityTestPlan(t)

	if _, err := projectDestinationAuthorityPathFor(planned, "", outputtest.Parse(t, ".claude/skills/review")); err == nil {
		t.Fatal("projectDestinationAuthorityPathFor accepted an invalid scope")
	}
}

func TestBuildApplyAuthorityEvidenceRejectsDistinctLogicalDestinationsAtSamePhysicalPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	paths := daempaths.Paths{
		ManifestRoot:          root,
		RecoveryDir:           filepath.Join(root, ".daem", "recovery"),
		DataDir:               filepath.Join(root, ".daem", "data"),
		OwnershipRegistryPath: filepath.Join(root, ".daem", "data", "ownership", "claims.json"),
		ManifestPath:          filepath.Join(root, "daem.toml"),
		LockfilePath:          filepath.Join(root, "daem.lock.toml"),
		StateDir:              filepath.Join(root, ".daem"),
		StatefilePath:         filepath.Join(root, ".daem", "state.json"),
	}
	owner, err := stateauthority.New(mustObservedPathAuthority(t, paths.StatefilePath), paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	globalDestination := outputtest.Parse(t, "~/.agents/skills/review")
	globalPath, err := hostpath.NewResolverWithManagedDataRoot(root, paths.DataDir).Resolve(globalDestination)
	if err != nil {
		t.Fatal(err)
	}
	globalAddress, err := ownership.NewManagedAddressFromLegacy(mustObservedPathAuthority(t, globalPath), "")
	if err != nil {
		t.Fatal(err)
	}
	globalObservation, err := observe.NewExactOwnershipObservationFromLegacy(
		globalDestination,
		"",
		globalAddress,
		ownership.NoClaim(),
	)
	if err != nil {
		t.Fatal(err)
	}
	globalOwnership := []observe.OwnershipObservation{globalObservation}
	projectPlan := applyAuthorityManagedPathPlan(
		t,
		"project-review",
		"review",
		"project",
		target.TargetCodex,
		target.ScopeProject,
		stateauthority.Authority{},
		nil,
	)
	globalPlan := applyAuthorityManagedPathPlan(
		t,
		"global-review",
		"review",
		"global",
		target.TargetCodex,
		target.ScopeGlobal,
		owner,
		globalOwnership,
	)
	combinedPlan := mustReconciliationPlan(
		t,
		append(projectPlan.ManagedPaths(), globalPlan.ManagedPaths()...),
		nil,
	)
	planned := commandPlan{
		result: CommandResult{
			ManifestPath:   filepath.Join(root, "daem.toml"),
			LockfilePath:   filepath.Join(root, "daem.lock.toml"),
			StatefilePath:  filepath.Join(root, ".daem", "state.json"),
			Reconciliation: combinedPlan.Clone(),
		},
		assessment: readiness.Assessment{
			StatePath:      filepath.Join(root, ".daem", "state.json"),
			Reconciliation: combinedPlan,
			Owner:          owner,
			Ownership:      globalOwnership,
		},
		context: commandContext{Paths: paths},
	}
	planned.barrier, err = recoverygate.NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	captureApplyProjectRootForTest(t, &planned)
	t.Cleanup(func() { _ = closeCommandPlan(&planned) })

	_, err = buildApplyAuthorityEvidence(t.Context(), planned)
	if err == nil || !strings.Contains(err.Error(), "aliases incompatible logical occupancies") {
		t.Fatalf("buildApplyAuthorityEvidence error = %v, want physical occupancy rejection", err)
	}
}

func TestPhysicalOccupancyIndexAllowsSharedConsumersOnlyAtSameLogicalAddressAndKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	index := make(physicalOccupancyIndex)
	whole := physicalOccupancy{
		scope: target.ScopeProject, destination: outputtest.Parse(t, ".agent/config"), kind: physicalOccupancyWholePath,
	}
	if err := index.register(path, whole); err != nil {
		t.Fatal(err)
	}
	if err := index.register(path, whole); err != nil {
		t.Fatalf("same occupancy was rejected: %v", err)
	}
	aggregate := whole
	aggregate.kind = physicalOccupancyAggregate
	aggregate.target = target.TargetClaudeCode
	if err := index.register(path, aggregate); err == nil {
		t.Fatal("whole-path and aggregate occupancies were admitted at the same physical path")
	}

	index = make(physicalOccupancyIndex)
	if err := index.register(path, aggregate); err != nil {
		t.Fatal(err)
	}
	otherTarget := aggregate
	otherTarget.target = target.TargetCodex
	if err := index.register(path, otherTarget); err == nil {
		t.Fatal("different aggregate targets were admitted at the same physical path")
	}
}

func TestBuildApplyAuthorityEvidenceRevisesRelationObservationPaths(t *testing.T) {
	root := t.TempDir()
	selection, err := targetselection.ForDiagnostics([]string{string(target.TargetCodex)})
	if err != nil {
		t.Fatal(err)
	}
	paths := daempaths.Paths{
		ManifestPath:  filepath.Join(root, "daem.toml"),
		ManifestRoot:  root,
		LockfilePath:  filepath.Join(root, "daem.lock.toml"),
		StateDir:      filepath.Join(root, ".daem"),
		StatefilePath: filepath.Join(root, ".daem", "state.json"),
		RecoveryDir:   filepath.Join(root, ".daem", "recovery"),
		DataDir:       filepath.Join(root, "data"),
	}
	inventoryPath := filepath.Join(root, "host-inventory.json")
	authorityPath, err := relationobserve.NewAuthorityPath(inventoryPath, target.TargetCodex, target.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	observations, err := relationobserve.NewBatch(relationobserve.BatchSpec{
		AuthorityPaths: []relationobserve.AuthorityPath{authorityPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	planned := commandPlan{
		result: CommandResult{
			ManifestPath:  paths.ManifestPath,
			LockfilePath:  paths.LockfilePath,
			StatefilePath: paths.StatefilePath,
		},
		context: commandContext{
			Paths:     paths,
			Selection: selection,
		},
		assessment: readiness.Assessment{
			StatePath:            paths.StatefilePath,
			RelationObservations: observations,
		},
	}
	planned.barrier, err = recoverygate.NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := buildApplyAuthorityEvidence(t.Context(), planned)
	if err != nil {
		t.Fatal(err)
	}
	want := map[mutation.PathEffect]bool{
		mutation.PathEffectDirectoryEntry: false,
		mutation.PathEffectReferent:       false,
	}
	for _, request := range evidence.firstEffectRevisions {
		if request.Path == inventoryPath {
			want[request.Effect] = true
		}
	}
	for effect, found := range want {
		if !found {
			t.Fatalf("missing relation observation revision for effect %d", effect)
		}
	}
}

func applyAuthorityTestPlan(t *testing.T) commandPlan {
	t.Helper()
	root := t.TempDir()
	selection, err := targetselection.ForDiagnostics([]string{string(target.TargetClaudeCode)})
	if err != nil {
		t.Fatal(err)
	}
	paths := daempaths.Paths{
		ManifestPath:          filepath.Join(root, "daem.toml"),
		ManifestRoot:          root,
		LockfilePath:          filepath.Join(root, "daem.lock.toml"),
		StateDir:              filepath.Join(root, ".daem"),
		StatefilePath:         filepath.Join(root, ".daem", "state.json"),
		RecoveryDir:           filepath.Join(root, ".daem", "recovery"),
		DataDir:               filepath.Join(root, "data"),
		OwnershipRegistryPath: filepath.Join(root, "data", "ownership", "claims.json"),
	}
	environment := desiredtest.Environment(t, desired.Spec{
		Targets:  []target.Target{target.TargetClaudeCode},
		Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy),
		Skills: []skill.Skill{desiredtest.Skill(t, skill.Spec{
			Name:        "review",
			Source:      sourcetest.Local(t, "skills/review", source.LocalSourceModeVendor),
			Targets:     []target.Target{target.TargetClaudeCode},
			Scope:       target.ScopeProject,
			InstallMode: skill.InstallModeCopy,
		})},
	})
	planned := commandPlan{
		result: CommandResult{
			ManifestPath:  paths.ManifestPath,
			LockfilePath:  paths.LockfilePath,
			StatefilePath: paths.StatefilePath,
			Reconciliation: applyAuthorityManagedPathPlan(
				t,
				"review",
				"review",
				"desired",
				target.TargetClaudeCode,
				target.ScopeProject,
				stateauthority.Authority{},
				nil,
			),
		},
		assessment: readiness.Assessment{
			ApprovalRegistry: ownershipobserve.ForApproval(ownership.EmptyRegistry()),
			StatePath:        paths.StatefilePath,
		},
		context: commandContext{
			Paths:              paths,
			RuntimeEnvironment: environment,
			Selection:          selection,
		},
	}
	planned.assessment.Reconciliation = planned.result.Reconciliation.Clone()
	planned.barrier, err = recoverygate.NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	captureApplyProjectRootForTest(t, &planned)
	t.Cleanup(func() { _ = closeCommandPlan(&planned) })
	return planned
}

func applyAuthorityManagedPathPlan(
	t *testing.T,
	name string,
	installName string,
	hashSeed string,
	selectedTarget target.Target,
	scope target.Scope,
	owner stateauthority.Authority,
	ownershipEvidence []observe.OwnershipObservation,
) reconcile.Result {
	t.Helper()
	supply := snapshottest.ExactSupply(t, snapshottest.ExactSupplyInput{
		Kind:         entity.KindSkill,
		Name:         name,
		SourceID:     artifact.SourceID("local:skills/" + name + "?mode=vendor"),
		ArtifactKind: artifact.ArtifactKindDirectory,
		ContentHash:  artifact.HashFileContent([]byte(hashSeed)),
	})
	placements, err := profile.ManagedPathPlacementsForSelections(
		entity.KindSkill,
		scope,
		[]target.Target{selectedTarget},
		nil,
	)
	if err != nil || len(placements) != 1 {
		t.Fatalf("ManagedPathPlacementsFor = %#v, %v", placements, err)
	}
	destination, err := placements[0].ChildDestination(installName)
	if err != nil {
		t.Fatal(err)
	}
	writeRoute, err := profile.ManagedPathOperationRoute(placements[0], profile.OperationWrite)
	if err != nil {
		t.Fatal(err)
	}
	removeRoute, err := profile.ManagedPathOperationRoute(placements[0], profile.OperationRemove)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := placements[0].Realize(destination, realization.PathProjectionCopy, writeRoute)
	if err != nil {
		t.Fatal(err)
	}
	entityID, err := entity.New(entity.KindSkill, name)
	if err != nil {
		t.Fatal(err)
	}
	subjectID, err := topologyprojection.Subject(entityID, placements[0].ID())
	if err != nil {
		t.Fatal(err)
	}
	subject, err := lock.NewManagedPathSubjectContract(lock.ManagedPathSubjectInput{
		EntityID:      entityID,
		SubjectID:     subjectID,
		Realization:   spec,
		WriteRouteID:  writeRoute.RouteID(),
		RemoveRouteID: removeRoute.RouteID(),
	})
	if err != nil {
		t.Fatal(err)
	}
	locked := snapshottest.Section(t, supply, subject)
	admittedSupply, ok := locked.Subject(supply.SubjectID())
	if !ok {
		t.Fatalf("locked section omitted exact Supply %q", supply.SubjectID())
	}
	admittedSubject, ok := locked.Subject(subject.SubjectID())
	if !ok {
		t.Fatalf("locked section omitted managed path %q", subject.SubjectID())
	}
	expectation, err := reconcileprojection.NewManagedPathExpectation(admittedSubject)
	if err != nil {
		t.Fatal(err)
	}
	supplyObservation, err := observe.NewExactSupplyObservation(admittedSupply.SubjectID(), false)
	if err != nil {
		t.Fatal(err)
	}
	pathEvidence, err := observe.NewManagedPathEvidence(
		admittedSubject.SubjectID(),
		destination,
		false,
		"",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	selectedTargets, err := reconcile.NewSelectedTargets([]target.Target{selectedTarget})
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := reconcileprojection.BuildManagedPathDecisions(reconcileprojection.ManagedPathInput{
		Locked:             locked,
		Expectations:       []reconcileprojection.ManagedPathExpectation{expectation},
		SelectedTargets:    selectedTargets,
		SupplyObservations: []observe.ExactSupplyObservation{supplyObservation},
		Evidence:           []observe.ManagedPathEvidence{pathEvidence},
		Settings:           ownershiptest.Paths(owner, ownershipEvidence, pathEvidence),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 1 || decisions[0].Kind() != reconcile.ManagedPathCreate {
		t.Fatalf("managed path decisions = %#v, want one create", decisions)
	}
	return mustReconciliationPlan(t, decisions, nil)
}

func mustReconciliationPlan(
	t testing.TB,
	managedPaths []reconcile.ManagedPathDecision,
	aggregates []reconcile.AggregateDecision,
) reconcile.Result {
	t.Helper()
	result, err := reconcile.NewResult(reconcile.ResultInput{
		Context:      reconcile.ContextApply,
		ManagedPaths: managedPaths,
		Aggregates:   aggregates,
	})
	if err != nil {
		t.Fatalf("NewPlan returned error: %v", err)
	}
	return result
}
