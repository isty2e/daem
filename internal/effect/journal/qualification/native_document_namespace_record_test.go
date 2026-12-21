package qualification_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/statefile"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/topology"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func TestQualifiedNativeRecordRefusesWriterOrRootSubstitution(t *testing.T) {
	for _, change := range []string{"writer root", "writer path", "manifest root"} {
		t.Run(change, func(t *testing.T) {
			fixture, roots := nativeNamespaceRecordFixture(t)
			decoded := fixture.journal
			if change == "writer path" {
				if err := os.WriteFile(filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootPiAgent).SelectedPath, "other.json"), []byte("foreign"), 0o600); err != nil {
					t.Fatal(err)
				}
				decoded = publishedNativeGroupVariant(t, fixture, func(group map[string]json.RawMessage) {
					var writer, coordinate map[string]json.RawMessage
					if err := json.Unmarshal(group["writer"], &writer); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(writer["coordinate"], &coordinate); err != nil {
						t.Fatal(err)
					}
					coordinate["child"] = nativeRecordJSON(t, "other.json")
					writer["coordinate"] = nativeRecordJSON(t, coordinate)
					group["writer"] = nativeRecordJSON(t, writer)
				})
			} else {
				role := output.RootPiAgent
				if change == "manifest root" {
					role = output.RootProject
				}
				roots = namespacetest.WithLegacyRoot(t, roots, role, nativeNamespaceRoot(t, t.TempDir()))
			}
			reader := &nativeNamespaceReader{RootedReader: fixture.read.Filesystem}
			fixture.read.Filesystem = reader
			loaded, err := journalqualification.QualifyDocuments(decoded, t.Context(), fixture.read, roots)
			_, hasNamespace := loaded.NamespaceAt(0)
			if err == nil || hasNamespace || loaded.Len() != 0 || reader.imageReads != 0 {
				t.Fatal("substituted roots/writer returned a qualified prefix or read private images")
			}
		})
	}
}

func TestQualifiedNativeRecordRejectsTwoLogicalGroupsAtOneActualFile(t *testing.T) {
	fixture, roots := nativeNamespaceRecordFixture(t)
	if err := os.Symlink("custom.json", filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootPiAgent).SelectedPath, "alias.json")); err != nil {
		t.Fatal(err)
	}
	alias := nativeNamespaceAddress(t, target.TargetPi, target.ScopeGlobal, "@pi-agent/alias.json")
	other := selectionNativeRow(t, stateGroupContract(t, alias, "outside"), nativeRecordCanonical(t, "1"))
	id, err := entity.New(entity.KindAgentConfig, "other-document")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.AgentConfigKeySubject(id, alias.Target(), alias.Scope(), other.Contribution().Contract().Address().KeyPath())
	if err != nil {
		t.Fatal(err)
	}
	other, err = durable.NewManagedAggregateState(subject, other.Contribution())
	if err != nil {
		t.Fatal(err)
	}
	before := selectionState(t, fixture.before.ManagedAggregates()[0], other)
	after := selectionState(t, fixture.after.ManagedAggregates()[0], other)
	namespace, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), fixture.read.Budget)
	if err != nil {
		t.Fatal(err)
	}
	claims := fixture.claims
	claims.alias = alias
	claim := documentActiveClaim(t, claims, other.Contribution().Contract().Address().Footprint())
	transition, err := ownershipmutation.NewDocumentClaimTransition([]ownership.Claim{claim}, []ownership.Claim{claim}, fixture.journal.OperationID())
	if err != nil {
		t.Fatal(err)
	}
	value := membershipBindingValue(t, claims)
	draft, err := journalrecord.BeginDocumentGroup(claims.owner, fixture.journal.OperationID(), []ownership.DocumentBindingIntent{membershipIntent(t, claims, value, value)}, &transition, nil)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := roots.Qualify(t.Context(), fixture.read.Budget)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithNamespace(t.Context(), namespace)
	if err != nil {
		t.Fatal(err)
	}
	original := fixture.comparison.BeforeDocument()
	comparison := publishedNativeComparison(t, original, original, other, fixture.read.Codecs, fixture.read.Limits)
	candidate, err := draft.WithComparison(comparison, 1, []topology.SubjectID{other.Subject()})
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := candidate.Seal(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	groups := append(slices.Clone(fixture.capturedGroups), second)
	journal, err := journalrecord.NewNativeCapture(t.Context(), fixture.journal.OperationID(), time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), claims.owner, grants, before, after, groups, fixture.codec)
	if _, accessible := journal.DocumentAt(0); err == nil || accessible == nil {
		t.Fatal("two logical groups at one writer escaped capture")
	}
}

func TestNativeNamespaceReobservesRealCreationWithoutForgingExactAuthority(t *testing.T) {
	pi := nativeNamespaceRoot(t, filepath.Join(t.TempDir(), "pi"))
	alias := nativeNamespaceAddress(t, target.TargetPi, target.ScopeGlobal, "@pi-agent/Caf\u00e9.json")
	roots := namespacetest.LegacyRoots(t, map[output.RootRole]journalnamespace.RootSelection{output.RootProject: nativeNamespaceRoot(t, t.TempDir()), output.RootPiAgent: pi})
	budget := imageBudget(t)
	before, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), budget)
	if err != nil {
		t.Fatal(err)
	}
	retained := namespaceRecordViewForTest(t, before)
	capability, err := before.AcquireReferent(t.Context(), budget)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(`{"created":true}`)
	if err := journalTestFilesystem().CreateRootedFile(t.Context(), capability, content, 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), budget)
	if err != nil {
		t.Fatal(err)
	}
	if _, known := after.Observation().Exact(); !known {
		t.Fatal("real visible entry did not supply exact namespace evidence")
	}
	if err := retained.RequireRetainedNamespace(t.Context(), after.Observation()); err != nil {
		t.Fatalf("captured missing path did not admit its actual visible entry: %v", err)
	}
	if _, provisional := before.Observation().Provisional(); provisional {
		if capability, err := before.AcquireReferent(t.Context(), budget); err == nil || capability != nil {
			t.Fatal("provisional proof silently promoted itself after creation")
		}
	}
	capability, err = after.AcquireReferent(t.Context(), budget)
	if err != nil {
		t.Fatal(err)
	}
	actual, _, _, readErr := journalTestFilesystem().ReadRootedRegularFileUpTo(t.Context(), capability, 4096)
	closeErr := capability.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(actual, content) {
		t.Fatalf("fresh exact referent did not read the created bytes: %v, %v", readErr, closeErr)
	}
}

func TestNativeMissingRootSelectionRetainsOriginalAnchorWithoutCreatingIt(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(base, "new", "agent")
	budget := physicalwork.NewCaptureBudget(nil)
	root, err := journalnamespace.CaptureRoot(t.Context(), selected, budget)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Root.Close() })
	alias := nativeNamespaceAddress(t, target.TargetPi, target.ScopeGlobal, "@pi-agent/settings.json")
	roots := namespacetest.LegacyRoots(t, map[output.RootRole]journalnamespace.RootSelection{output.RootProject: nativeNamespaceRoot(t, t.TempDir()), output.RootPiAgent: root})
	namespace, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), budget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(base, "new")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("observation created selected root scaffolding", err)
	}
	authority, err := root.Root.AuthorityBounded(budget)
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := authority.Provenance()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	reopened, err := journalnamespace.CaptureRecordedRoot(t.Context(), selected, provenance, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Root.Close()
	current, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, namespacetest.LegacyRoots(t, map[output.RootRole]journalnamespace.RootSelection{output.RootPiAgent: reopened}), namespacetest.Reservations(t), journalTestFilesystem(), budget)
	if err != nil {
		t.Fatal(err)
	}
	recorded := namespaceRecordViewForTest(t, namespace)
	if err := recorded.RequireRetainedNamespace(t.Context(), current.Observation()); err != nil {
		t.Fatal("created root lost its admitted original namespace", err)
	}
	if current.WriterPin().Provenance().PhysicalRoot() != namespace.WriterPin().Provenance().PhysicalRoot() {
		t.Fatal("recovery replaced the original anchor with the created directory")
	}
}

func namespaceRecordViewForTest(t *testing.T, namespace journalnamespace.DocumentNamespace) journalrecord.Document {
	t.Helper()
	owner := documentClaimsForTest(t).owner
	draft, err := journalrecord.BeginDocumentGroup(owner, "namespace-view", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := namespace.QualifyRoots(t.Context(), imageBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithNamespace(t.Context(), namespace)
	if err != nil {
		t.Fatal(err)
	}
	comparison, err := journaldocument.NewWholeComparison(t.Context(), journaldocument.ComparisonInput{Before: aggregate.AbsentDocument(), Expected: aggregate.AbsentDocument(), Limits: configdocument.Limits{MaximumBytes: 4096, MaximumDepth: 32}})
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := draft.WithComparison(comparison, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	group, _, err := candidate.Seal(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := journalrecord.NewNativeCapture(t.Context(), "namespace-view", time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), owner, grants, durable.EmptySnapshot(), durable.EmptySnapshot(), []journalrecord.SealedDocumentGroup{group}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	record, err := journal.DocumentAt(0)
	if err != nil {
		t.Fatal(err)
	}
	return record
}
