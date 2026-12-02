package publication

import (
	"testing"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
)

func TestSelectedFileStageLimitsIncludeExactRecordAndPayloadDirectory(t *testing.T) {
	retire := journalinventory.RecoveryTreeTraversalLimits()
	const recordBytes = 1024
	payloads := make([]journalrecord.SelectedPayload, retire.MaximumEntries()-2)
	payloads[0].Size = (retire.MaximumBytes() - recordBytes) / 2
	payloads[1].Size = retire.MaximumBytes() - recordBytes - payloads[0].Size
	limits, err := selectedFileStageLimits(recordBytes, payloads)
	if err != nil || limits.MaximumEntries() != retire.MaximumEntries() || limits.MaximumBytes() != retire.MaximumBytes() || limits.MaximumDepth() != 1 {
		t.Fatalf("exact inclusive limit not admitted: %v", err)
	}
	if _, err := selectedFileStageLimits(recordBytes+1, payloads); err == nil {
		t.Fatal("record pushed payloads above byte envelope")
	}
	if _, err := selectedFileStageLimits(recordBytes, append(payloads, journalrecord.SelectedPayload{})); err == nil {
		t.Fatal("selection exceeded entry envelope")
	}
	limits, err = selectedFileStageLimits(recordBytes, nil)
	if err != nil || limits.MaximumEntries() != 1 || limits.MaximumDepth() != 0 {
		t.Fatalf("record-only stage counted payload structure: %v", err)
	}
}
