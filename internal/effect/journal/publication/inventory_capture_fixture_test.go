package publication

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"

	"github.com/isty2e/daem/test/testkit/journalfixture"
)

func inventoryJournalSnapshot(t *testing.T, seed string) durable.Snapshot {
	t.Helper()
	return journalfixture.Snapshot(t, journalfixture.ProjectInstruction(t, "project", target.TargetCodex, testContentHash(seed)))
}

func captureInventoryJournal(
	t *testing.T,
	recoveryRoot string,
	operationID string,
) (retirement.Identity, CaptureResult) {
	t.Helper()

	result, err := CaptureJournalWithOptions(
		t.Context(),
		Paths{RecoveryDir: recoveryRoot, ManifestRoot: filepath.Dir(recoveryRoot)},
		operationID,
		time.Date(2026, time.July, 30, 12, 0, 0, 0, time.UTC),
		inventoryJournalSnapshot(t, "before"),
		inventoryJournalSnapshot(t, "after"),
		CaptureOptions{
			Filesystem: journalTestFilesystem(),
			Resolver: func(output.Destination) (string, error) {
				return "", nil
			},
			StateCodec: testStateCodec(),
		},
	)
	if err != nil {
		t.Fatalf("CaptureJournalWithOptions: %v", err)
	}
	snapshot, err := journalTestFilesystem().ReadRegularFileSnapshotUpTo(t.Context(), result.JournalPath, journalrecord.MaximumBytes)
	if err != nil {
		t.Fatalf("read captured inventory journal: %v", err)
	}
	loaded, err := journalrecord.DecodeOrdinarySnapshot(t.Context(), snapshot, result.JournalPath, testStateCodec())
	if err != nil {
		t.Fatalf("decode captured inventory journal: %v", err)
	}
	fingerprint, err := loaded.AuthorityFingerprint(t.Context(), testStateCodec())
	if err != nil {
		t.Fatalf("captured inventory authority fingerprint: %v", err)
	}
	identity, err := retirement.NewIdentity(operationID, fingerprint)
	if err != nil {
		t.Fatalf("retirement.NewIdentity: %v", err)
	}
	if identity.JournalAuthorityFingerprint() != journalrecord.Fingerprint(snapshot.Content()) {
		t.Fatal("inventory identity did not fingerprint its actual published journal bytes")
	}
	return identity, result
}
