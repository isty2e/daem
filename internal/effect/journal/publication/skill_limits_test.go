package publication

import (
	"testing"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
)

func TestSkillJournalSizeIncludesAllPlacementsAndMetadata(t *testing.T) {
	ceilings := journalinventory.RecoveryTreeTraversalLimits()
	const recordBytes = 803
	half := (ceilings.MaximumBytes() - recordBytes) / 2
	blobs := []journalrecord.SkillBlob{{Placement: 0}, {Placement: 1}}
	blobs[0].State.Size, blobs[1].State.Size = half, ceilings.MaximumBytes()-recordBytes-half
	limits, err := skillJournalTreeLimits(recordBytes, blobs)
	if err != nil || limits.MaximumBytes() != ceilings.MaximumBytes() || limits.MaximumEntries() != 4 {
		t.Fatalf("two placements at byte boundary: limits=%v err=%v", limits, err)
	}
	blobs[1].State.Size++
	if _, err := skillJournalTreeLimits(recordBytes, blobs); err == nil {
		t.Fatal("accepted blobs whose total with the record exceeds the retirement limit")
	}
	blobs = make([]journalrecord.SkillBlob, ceilings.MaximumEntries()-1)
	if _, err := skillJournalTreeLimits(recordBytes, blobs[:len(blobs)-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := skillJournalTreeLimits(recordBytes, blobs); err == nil {
		t.Fatal("accepted too many descendants including members/ and journal.json")
	}
}
