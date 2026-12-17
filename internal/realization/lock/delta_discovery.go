package lock

import (
	"slices"

	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/supply/artifact"
)

// SkillListingChange compares two choices for one root request. A legacy
// snapshot with no recorded listing is not evidence of a revision change.
type SkillListingChange struct {
	Before, After SkillListing
}

func (delta Delta) SkillListingChanges() []SkillListingChange {
	return slices.Clone(delta.listingChanges)
}

func compareSkillListings(before, after LockedSection) []SkillListingChange {
	previous := make(map[skill.SkillSetDeclarationIdentity]SkillListing)
	roots := make(map[artifact.SourceID][]SkillListing)
	for _, group := range before.SkillListings() {
		previous[group.Declaration] = group
		roots[group.SourceID] = append(roots[group.SourceID], group)
	}
	current := after.SkillListings()
	uses := make(map[artifact.SourceID]int)
	for _, group := range current {
		uses[group.SourceID]++
	}

	var changes []SkillListingChange
	for _, group := range current {
		old, ok := previous[group.Declaration]
		// A filter edit can change the declaration and the revision together.
		// Do not assign the history of one split group to a different one.
		if candidates := roots[group.SourceID]; !ok && len(candidates) == 1 && uses[group.SourceID] == 1 {
			old, ok = candidates[0], true
		}
		if ok && old.Revision != group.Revision {
			changes = append(changes, SkillListingChange{Before: old, After: group})
		}
	}
	return changes
}
