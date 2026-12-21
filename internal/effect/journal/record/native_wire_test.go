package record

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/effect/physicalwork"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func TestNativeCaptureUsesTheSameBoundNamespaceBeforeAndAfterPublicationPreparation(t *testing.T) {
	fixture := observedNativeRecordFixture(t)
	captured := fixture.record.DocumentGroups[0]
	claims, err := captured.ExclusiveClaims.canonicalObservedExact(fixture.claims.owner, fixture.record.OperationID, captured.CapturedTarget)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := fixture.nativeValue(t).documentBindings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pin := fixture.namespace.WriterPin()
	draft, err := BeginDocumentGroup(fixture.claims.owner, fixture.record.OperationID, bindings[0], &claims, nil)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithNamespace(t.Context(), fixture.namespace)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reconstructRecordFixture(t.Context(), fixture.nativeValue(t), fixture.nativeRecordFixture)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []topology.SubjectID
	for _, selected := range captured.SelectedSubjects {
		subject, err := selected.canonical()
		if err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, subject)
	}
	comparison := loaded.groups[0].Comparison()
	candidate, err := draft.WithComparison(comparison, 0, subjects)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _, err := candidate.Seal(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := fixture.namespace.QualifyRoots(t.Context(), physicalwork.NewCaptureBudget(nil))
	if err != nil {
		t.Fatal(err)
	}
	createdAt, err := time.Parse(time.RFC3339, fixture.record.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := NewNativeCapture(t.Context(), fixture.record.OperationID, createdAt, fixture.claims.owner, roots, fixture.before, fixture.after, []SealedDocumentGroup{sealed}, fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := journal.PrepareDocuments(t.Context(), []journaldocument.Comparison{comparison}, fixture.limits, fixture.codecs)
	if err != nil {
		t.Fatal(err)
	}
	content, err := prepared.Encode(t.Context(), fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeNativeJournalRecord(t.Context(), content, fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	_, originalReference, expectedReference, err := documentImageReferences(comparison, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(nativeRecordJSON(t, decoded.record.DocumentGroups[0].Original), nativeRecordJSON(t, originalReference)) || !bytes.Equal(nativeRecordJSON(t, decoded.record.DocumentGroups[0].Expected), nativeRecordJSON(t, expectedReference)) {
		t.Fatal("native image references did not survive capture/prepare serialization")
	}
	for _, value := range []Native{journal, decoded} {
		document, err := value.DocumentAt(0)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := document.WriterPin()
		if err != nil || actual != pin {
			t.Fatal("capture/prepare/serialization changed the bound writer", err)
		}
	}
}

func TestNativeRequiresProjectNativeClaims(t *testing.T) {
	fixture := nativeJournalFixture(t)
	destination, err := output.Parse(".pi/custom.json")
	if err != nil {
		t.Fatal(err)
	}
	alias, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeProject, destination)
	if err != nil {
		t.Fatal(err)
	}
	fixture.claims.alias = alias
	fixture.bindAlias(t, fixture.record.Roots[0].Provenance)
	before := selectionNativeRow(t, membershipNativeRow(t, alias, "native-json-v1", "model").Contribution().Contract(), nativeRecordCanonical(t, "true"))
	after := selectionNativeRow(t, before.Contribution().Contract(), nativeRecordCanonical(t, `"fast"`))
	fixture.withSelectedRows(t, before, after)
	wire := fixture.wire(t)
	journal, err := wire.reconstruct(t.Context(), fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	if loaded, err := reconstructRecordFixture(t.Context(), journal, fixture); err != nil || len(loaded.claims[0].Before()) != 1 {
		t.Fatal("native omitted project native membership", err)
	}
	wire.DocumentGroups[0].ExclusiveClaims = recoveryDocumentClaimSet{Kind: "absent"}
	journal, err = wire.reconstruct(t.Context(), fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	if loaded, err := reconstructRecordFixture(t.Context(), journal, fixture); err == nil || len(loaded.groups) != 0 {
		t.Fatal("native treated missing project claims as unmanaged")
	}
}

func TestNativeRetainsBoundPoliciesAndReencodesTheCurrentBody(t *testing.T) {
	fixture := nativeJournalFixture(t)
	wire := fixture.wire(t)
	value, err := wire.reconstruct(t.Context(), fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	content, err := value.Encode(t.Context(), fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeNativeJournalRecord(t.Context(), content, fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	for _, journal := range []Native{value, decoded} {
		document, err := journal.DocumentAt(0)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := document.WriterPin()
		reference, bound := pin.RootReference()
		if err != nil || !bound || reference.Identity() != "pi-agent" {
			t.Fatal("native lost its bound writer", err)
		}
		binding, recorded := document.Aliases()[0].Binding()
		if !recorded || binding.PolicyID() != "pi-native-v1" {
			t.Fatal("native lost its retained policy")
		}
		if _, err := reconstructRecordFixture(t.Context(), journal, fixture); err != nil {
			t.Fatal(err)
		}
	}
	copy := decoded
	copy.record.CreatedAt = "2026-02-01T00:00:00Z"
	changed, err := copy.Encode(t.Context(), fixture.codec)
	if err != nil || bytes.Equal(changed, content) {
		t.Fatal("encoding ignored the single current mutable body", err)
	}
	original, err := decoded.Encode(t.Context(), fixture.codec)
	if err != nil || !bytes.Equal(original, content) {
		t.Fatal("derived value changed its input envelope or body", err)
	}
}

func TestNativeRequiresTheCompletePositionalSequenceSet(t *testing.T) {
	fixture := nativeJournalFixture(t)
	fixture.withImages(
		t,
		aggregate.ExistingDocument([]byte(`{"model":true,"left":["b","retired","a"],"right":[2,1]}`)),
		aggregate.ExistingDocument([]byte(`{"model":"fast","left":["a","b"],"right":[1,2]}`)),
	)
	wire := fixture.wire(t)
	alias := wire.DocumentGroups[0].Aliases[0].Address
	wire.DocumentGroups[0].Sequences = []nativeSequenceWitness{
		{Alias: alias, Path: []string{"right"}, Syntax: "json-v1", Removed: []int{}, Order: []int{1, 0}},
		{Alias: alias, Path: []string{"left"}, Syntax: "json-v1", Removed: []int{1}, Order: []int{1, 0}},
	}
	for _, count := range []int{2, 1, 0} {
		candidate := wire
		candidate.DocumentGroups = append([]nativeDocument(nil), wire.DocumentGroups...)
		candidate.DocumentGroups[0].Sequences = wire.DocumentGroups[0].Sequences[:count]
		journal, err := candidate.reconstruct(t.Context(), fixture.codec)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := reconstructRecordFixture(t.Context(), journal, fixture)
		if count == 2 && (err != nil || len(loaded.groups) != 1) {
			t.Fatal("complete disjoint sequence set did not reconstruct", err)
		}
		if count != 2 && (err == nil || len(loaded.groups) != 0) {
			t.Fatal("incomplete sequence set escaped the outside-area check")
		}
	}
}

func TestNativeRefusesMalformedRootPolicyAndPurposeBeforeEffects(t *testing.T) {
	fixture := nativeJournalFixture(t)
	for name, mutate := range map[string]func(*nativeJournalRecord){
		"missing writer root": func(record *nativeJournalRecord) { record.DocumentGroups[0].Writer.Root.Identity = "unknown" },
		"unknown policy":      func(record *nativeJournalRecord) { record.DocumentGroups[0].Aliases[0].Policy = "pi-native-future" },
		"wrong coordinate kind": func(record *nativeJournalRecord) {
			record.DocumentGroups[0].Aliases[0].Coordinate = nativeCoordinate{Kind: "point-self"}
		},
		"directory alternative": func(record *nativeJournalRecord) { record.Roots[0].Alternative = "fallback" },
		"legacy locator reinterpreted as point": func(record *nativeJournalRecord) {
			record.Roots[0].Kind, record.Roots[0].Alternative = "point", "preferred"
		},
		"extra root": func(record *nativeJournalRecord) {
			reference, _ := output.NewRootReference("codex-home", "codex-home-location-v1")
			record.Roots = append([]nativeRoot{{Reference: persistedRootReference(reference), Kind: "directory", Provenance: record.Roots[0].Provenance}}, record.Roots...)
		},
		"release as host mutation": func(record *nativeJournalRecord) { record.Purpose = "release-only" },
		"implicit sequence set":    func(record *nativeJournalRecord) { record.DocumentGroups[0].Sequences = nil },
	} {
		t.Run(name, func(t *testing.T) {
			wire := fixture.wire(t)
			mutate(&wire)
			content, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			if value, err := decodeNativeJournalRecord(t.Context(), content, fixture.codec); err == nil || value.requireNativeValue() == nil {
				t.Fatal("malformed17 returned usable or partial native facts", err)
			}
		})
	}
}

func TestNativeRefusesSequenceContractsThatCannotReplay(t *testing.T) {
	fixture := nativeJournalFixture(t)
	for _, syntax := range []string{"toml-v1", "json-v2"} {
		t.Run(syntax, func(t *testing.T) {
			wire := fixture.wire(t)
			wire.DocumentGroups[0].Sequences = []nativeSequenceWitness{{Alias: wire.DocumentGroups[0].Aliases[0].Address, Path: []string{"packages"}, Syntax: syntax, Removed: []int{}, Order: []int{1, 0}}}
			content, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			if journal, err := decodeNativeJournalRecord(t.Context(), content, fixture.codec); err == nil || journal.requireNativeValue() == nil {
				t.Fatal("irreplayable sequence contract reached admitted native facts", err)
			}
		})
	}
}
