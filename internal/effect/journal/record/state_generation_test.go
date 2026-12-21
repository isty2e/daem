package record

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
)

func TestRecoveryJournalRefusesPriorFingerprintGenerationBeforeStateDecode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.json")
	content := bytes.Replace([]byte(ordinaryGolden), []byte(`"version": 23`), []byte(`"version": 15`), 1)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	codec := &countingStateGenerationCodec{SnapshotCodec: testStateCodec()}
	if _, err := loadRecoveryJournal(t.Context(), journalTestFilesystem(), path, codec); err == nil {
		t.Fatal("old journal authority generation was adopted by the new state encoder")
	}
	if codec.decodes != 0 {
		t.Fatal("old journal was reinterpreted before refusing its authority generation")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, content) {
		t.Fatalf("refusing the old authority generation rewrote the artifact: %v", err)
	}
}

type countingStateGenerationCodec struct {
	durable.SnapshotCodec
	decodes int
}

func (codec *countingStateGenerationCodec) Decode(content []byte) (durable.Snapshot, error) {
	codec.decodes++
	return codec.SnapshotCodec.Decode(content)
}
