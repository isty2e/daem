package publication

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/encoding/configdocument"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/compose"
	"github.com/isty2e/daem/internal/topology"
)

func requireAssessedDocument(t testing.TB, assessment journalqualification.Assessment, index int) journalqualification.DocumentAssessment {
	t.Helper()
	document, present := assessment.Facts().DocumentAt(index)
	if !present {
		t.Fatalf("assessed document %d is missing from %d observations", index, assessment.Facts().DocumentCount())
	}
	return document
}

type nativeAssessmentGroup struct {
	namespace          journalnamespace.DocumentNamespace
	original, expected aggregate.Document
	claims             *ownershipmutation.DocumentClaimTransition
	bindings           []ownership.DocumentBindingIntent
	provisional        []journaldocument.ProvisionalAcquire
	whole              bool
	order              *piorder.OrderObservation
}

func newNativeAssessmentFixture(t *testing.T) nativeAssessmentFixture {
	t.Helper()
	fixture, roots := nativeNamespaceRecordFixture(t)
	statePath := filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootProject).SelectedPath, "state.json")
	observed, err := mutation.ObservePersistedDirectoryEntryAuthority(statePath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.claims.owner, err = stateauthority.New(observed.Exact(), filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootProject).SelectedPath, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	claim := documentActiveClaim(t, fixture.claims, documentKeyFootprint(t, "model"))
	transition, err := ownershipmutation.NewDocumentClaimTransition([]ownership.Claim{claim}, []ownership.Claim{claim}, fixture.journal.OperationID())
	if err != nil {
		t.Fatal(err)
	}
	value := membershipBindingValue(t, fixture.claims)
	namespace, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{fixture.claims.alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), nativeFixtureBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	return nativeAssessmentFixture{
		fixture: fixture, roots: roots, statePath: statePath,
		registry: filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootProject).SelectedPath, "ownership.json"),
		host:     filepath.Join(namespacetest.LegacyRoot(t, roots, output.RootPiAgent).SelectedPath, "custom.json"),
		groups: []nativeAssessmentGroup{{
			namespace: namespace, original: fixture.comparison.BeforeDocument(), expected: fixture.comparison.ExpectedDocument(),
			claims: &transition, bindings: []ownership.DocumentBindingIntent{membershipIntent(t, fixture.claims, value, value)},
		}},
	}
}

func (setup *nativeAssessmentFixture) withImages(original, expected aggregate.Document) {
	setup.groups[0].original, setup.groups[0].expected = original, expected
}

func (setup nativeAssessmentFixture) image(expected bool) []byte {
	if expected {
		return setup.groups[0].expected.Content()
	}
	return setup.groups[0].original.Content()
}

func (setup *nativeAssessmentFixture) publish(t *testing.T) {
	t.Helper()
	if setup.published {
		return
	}
	fixture := &setup.fixture
	budget := physicalwork.NewCaptureBudget(nil)
	roots, err := setup.roots.Qualify(t.Context(), budget)
	if err != nil {
		t.Fatal(err)
	}
	indexes, err := journaldocument.IndexSnapshots(t.Context(), fixture.before, fixture.after)
	if err != nil {
		t.Fatal(err)
	}
	candidates := make([]nativeDocumentCaptureCandidate, 0, len(setup.groups))
	for index, group := range setup.groups {
		if group.original.Exists() {
			path, err := group.namespace.WriterPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, group.original.Content(), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		subjects := assessmentSubjects(fixture, group)
		selections, err := indexes.SelectedContracts(t.Context(), subjects, group.namespace.Addresses())
		if err != nil {
			t.Fatal(err)
		}
		participants := make([]compose.Participant, 0, len(selections))
		for _, selection := range selections {
			participant, err := journaldocument.Participant(selection, fixture.read.Codecs)
			if err != nil {
				t.Fatal(err)
			}
			participants = append(participants, participant)
		}
		var beforeMode, expectedMode *recovery.PermissionMode
		if group.original.Exists() {
			beforeMode = recovery.NewPermissionMode(0o600)
		}
		if group.expected.Exists() {
			expectedMode = recovery.NewPermissionMode(0o600)
		}
		images := journaldocument.ComparisonInput{Before: group.original, Expected: group.expected, BeforeMode: beforeMode, ExpectedMode: expectedMode, Limits: fixture.read.Limits}
		var arrays []configdocument.JSONArrayEdit
		if group.order != nil {
			edit := selectedPiDocument(t, *group.order)
			completed, err := selecteddoc.CompleteSelectedImage(t.Context(), group.original, images.Limits, nil, []selecteddoc.SelectedDocumentEdit{edit})
			if err != nil {
				t.Fatal(err)
			}
			arrays = []configdocument.JSONArrayEdit{completed.Sequences()[0].ArrayEdit()}
		}
		var comparison journaldocument.Comparison
		if group.whole {
			comparison, err = journaldocument.NewWholeComparison(t.Context(), images)
		} else {
			var selected journaldocument.SelectedCandidate
			selected, err = journaldocument.ReconstructSelected(t.Context(), images, participants, arrays)
			comparison = selected.Comparison()
		}
		if err != nil {
			t.Fatal(err)
		}
		draft, err := journalrecord.BeginDocumentGroup(fixture.claims.owner, fixture.journal.OperationID(), group.bindings, group.claims, group.provisional)
		if err != nil {
			t.Fatal(err)
		}
		draft, err = draft.WithNamespace(t.Context(), group.namespace)
		if err != nil {
			t.Fatal(err)
		}
		if len(arrays) != 0 {
			witness, err := journalrecord.NewSequenceWitness(group.namespace.Addresses()[0], arrays[0])
			if err != nil {
				t.Fatal(err)
			}
			draft, err = draft.WithSequences([]journalrecord.SequenceWitness{witness})
			if err != nil {
				t.Fatal(err)
			}
		}
		candidate, err := draft.WithComparison(comparison, index, subjects)
		if err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, nativeDocumentCaptureCandidate{record: candidate, namespace: group.namespace, relations: group.namespace.Addresses(), budget: budget})
	}
	groups, comparisons, _, err := captureNativeDocumentCandidates(t.Context(), candidates, recovery.RemovalDemandSet{}, budget)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := journalrecord.NewNativeCapture(t.Context(), fixture.journal.OperationID(), time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), fixture.claims.owner, roots, fixture.before, fixture.after, groups, fixture.codec)
	if err != nil {
		t.Fatal(err)
	}
	destination := setup.destination
	if destination == "" {
		destination = filepath.Join(t.TempDir(), "published-assessment")
	}
	fixture.journal, fixture.read.Artifacts = publishNativeFixtureAt(t, destination, journal, comparisons, StageOptions{StateCodec: fixture.codec, Codecs: fixture.read.Codecs, Limits: fixture.read.Limits, Budget: budget})
	fixture.capturedGroups = groups
	setup.published = true
}

func assessmentSubjects(fixture *nativeRecordFixture, group nativeAssessmentGroup) []topology.SubjectID {
	var subjects []topology.SubjectID
	if group.whole {
		return subjects
	}
	seen := make(map[topology.SubjectID]bool)
	for _, snapshot := range []durable.Snapshot{fixture.before, fixture.after} {
		for _, row := range snapshot.ManagedAggregates() {
			for _, alias := range group.namespace.Addresses() {
				if row.Contribution().Contract().Address().Document() == alias && !seen[row.Subject()] {
					subjects = append(subjects, row.Subject())
					seen[row.Subject()] = true
				}
			}
		}
	}
	return subjects
}
