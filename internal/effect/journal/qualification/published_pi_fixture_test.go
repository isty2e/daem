package qualification_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/assurance/statefile"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/target"
)

func publishedPiOrderFixture(t *testing.T) nativeRecordFixture {
	t.Helper()
	manifest := nativeNamespaceRoot(t, t.TempDir())
	roots := namespacetest.LegacyRoots(t, map[output.RootRole]journalnamespace.RootSelection{output.RootProject: manifest})
	alias := nativeNamespaceAddress(t, target.TargetPi, target.ScopeProject, ".pi/settings.json")
	original := aggregate.ExistingDocument([]byte(`{"packages":[{"source":"npm:b@1","opaque":{"User-Key":null}},"npm:foreign@1","npm:a@1"],"theme":"day"}`))
	expected := aggregate.ExistingDocument([]byte(`{"packages":["npm:a@1","npm:foreign@1",{"source":"npm:b@1","opaque":{"User-Key":null}}],"theme":"day"}`))
	path := filepath.Join(manifest.SelectedPath, ".pi", "settings.json")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original.Content(), 0o640); err != nil {
		t.Fatal(err)
	}
	setupBudget := nativeFixtureBudget(t)
	namespace, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{alias}, roots, namespacetest.Reservations(t), journalTestFilesystem(), setupBudget)
	if err != nil {
		t.Fatal(err)
	}
	claims := documentClaimsForTest(t)
	claims.alias = alias
	var present bool
	claims.exact, present = namespace.Observation().Exact()
	if !present {
		t.Fatal("Pi order fixture has no exact namespace observation")
	}
	draft, err := journalrecord.BeginDocumentGroup(claims.owner, "native-pi-order", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := namespace.QualifyRoots(t.Context(), setupBudget)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithNamespace(t.Context(), namespace)
	if err != nil {
		t.Fatal(err)
	}
	mode := recovery.NewPermissionMode(0o640)
	limits := configdocument.Limits{MaximumBytes: piorder.MaximumSettingsBytes, MaximumDepth: 64}
	parsed, err := configdocument.Parse(t.Context(), original.Content(), configdocument.JSON, limits)
	if err != nil {
		t.Fatal(err)
	}
	packages, err := output.NewKeyPath("packages")
	if err != nil {
		t.Fatal(err)
	}
	array, err := configdocument.PrepareJSONArrayEdit(t.Context(), parsed, packages, nil, []int{2, 1, 0})
	if err != nil {
		t.Fatal(err)
	}
	witness, err := journalrecord.NewSequenceWitness(alias, array)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithSequences([]journalrecord.SequenceWitness{witness})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := journaldocument.ReconstructSelected(t.Context(), journaldocument.ComparisonInput{Before: original, Expected: expected, BeforeMode: mode, ExpectedMode: mode, Limits: limits}, nil, []configdocument.JSONArrayEdit{array})
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := draft.WithComparison(selected, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	group, comparison, err := candidate.Seal(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	before, after := durable.EmptySnapshot(), durable.EmptySnapshot()
	journal, err := journalrecord.NewNativeCapture(t.Context(), "native-pi-order", time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), claims.owner, grants, before, after, []journalrecord.SealedDocumentGroup{group}, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	codec, codecs := statefile.Codec{}, aggregatecodec.Catalog()
	decoded, artifacts := publishNativeFixture(t, journal, comparison, journalpublication.StageOptions{StateCodec: codec, Codecs: codecs, Limits: limits, Budget: setupBudget})
	return nativeRecordFixture{journal: decoded, before: before, after: after, codec: codec, read: journalqualification.ReadOptions{Protection: namespacetest.Reservations(t), Rules: journalqualification.RecordedRuleExpectations(), Artifacts: artifacts, Filesystem: journalTestFilesystem(), Budget: nativeFixtureBudget(t), Limits: limits, Codecs: codecs}, claims: claims, roots: roots, comparison: comparison, capturedGroups: []journalrecord.SealedDocumentGroup{group}}
}
