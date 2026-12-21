package qualification_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	"github.com/isty2e/daem/internal/supply/artifact"
)

func TestPiOrderEvidenceJoinsRealImageCustodyAndSelectedRecovery(t *testing.T) {
	fixture := publishedPiOrderFixture(t)
	originalSettings := fixture.comparison.BeforeDocument()
	loaded, err := journalqualification.LoadDocuments(fixture.journal, t.Context(), fixture.read)
	if err != nil || loaded.Len() != 1 {
		t.Fatal("published Pi order did not reconstruct", err)
	}
	value := requireLoadedNativeDocument(t, loaded, 0)
	restored, err := value.Group().Comparison().RestoreBefore(t.Context(), value.Images().Expected().Document(), value.Images().Expected().Mode())
	if err != nil || !restored.Document().Equal(originalSettings) {
		t.Fatalf("actual persisted order and private images failed selected rollback: %v", err)
	}
	changed := publishedNativeGroupVariant(t, fixture, func(group map[string]json.RawMessage) {
		var image map[string]json.RawMessage
		if err := json.Unmarshal(group["expected"], &image); err != nil {
			t.Fatal(err)
		}
		var reference map[string]json.RawMessage
		if err := json.Unmarshal(image["artifact"], &reference); err != nil {
			t.Fatal(err)
		}
		reference["digest"] = nativeRecordJSON(t, artifact.HashFileContent(originalSettings.Content()))
		reference["size"] = nativeRecordJSON(t, originalSettings.ContentSize())
		image["artifact"] = nativeRecordJSON(t, reference)
		group["expected"] = nativeRecordJSON(t, image)
	})
	session, err := changed.BeginLoadedDocuments(t.Context(), fixture.read.Limits, fixture.read.Codecs)
	if err != nil {
		t.Fatal(err)
	}
	demand, present, err := session.Next(t.Context())
	if err != nil || !present {
		t.Fatal("Pi variant has no image demand", err)
	}
	reference, err := demand.Expected().FileReference()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fixture.read.Artifacts.Authority()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root.PhysicalRoot(), filepath.FromSlash(reference)), originalSettings.Content(), 0o600); err != nil {
		t.Fatal(err)
	}
	original, expected, err := journalqualification.LoadImages(t.Context(), demand.Original(), demand.Expected(), fixture.read.Artifacts, journalTestFilesystem(), nativeFixtureBudget(t), fixture.read.Limits.MaximumBytes)
	if err != nil || !expected.Document().Equal(originalSettings) {
		t.Fatal("wrong-order image did not reach semantic validation with a valid hash", err)
	}
	if err := session.SupplyLoaded(t.Context(), demand, original, expected); err == nil {
		t.Fatal("a valid hashed image incorrectly substituted for the actual expected Pi order")
	}
	if result, err := session.FinishLoaded(t.Context()); err == nil || result.Len() != 0 {
		t.Fatal("wrong expected Pi order returned a reconstructed prefix")
	}
}
