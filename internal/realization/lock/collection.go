package lock

import (
	"fmt"
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/desired/entity"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/topology"
	resourcetopology "github.com/isty2e/daem/internal/topology/resource"
)

// CurrentVersion is the supported canonical lock snapshot schema version.
const CurrentVersion = contractversion.LockfileSchema

// LegacyVersion represents plans read from schemas 6–8 without discovery evidence.
const LegacyVersion = 8

// File is the canonical reproducible lock snapshot.
type File struct {
	Version int
	Locked  LockedSection
}

// ContainsAgentConfig reports native source or projection contracts, not execution authority.
func (file File) ContainsAgentConfig() bool {
	for _, subject := range file.Locked.subjects {
		if subject.EntityID().Kind() == entity.KindAgentConfig {
			return true
		}
	}
	return false
}

// LockedSection holds ordered subjects, order constraints and inactive group members.
type LockedSection struct {
	subjects         []LockedSubjectContract
	inactiveSkills   []InactiveSkill
	orderConstraints []hostrelation.RelationOrderConstraint
	bySubject        map[topology.SubjectID]int
	byOrderClass     map[hostrelation.OrderClassID]int
	discovery        *discovery
}

// NewLockedSection validates, sorts and defensively copies the lock facts.
func NewLockedSection(
	subjects []LockedSubjectContract,
	orderConstraints []hostrelation.RelationOrderConstraint,
	inactive ...InactiveSkill,
) (LockedSection, error) {
	canonical := append([]LockedSubjectContract(nil), subjects...)
	for index, subject := range canonical {
		if err := subject.validate(); err != nil {
			return LockedSection{}, fmt.Errorf("locked subject[%d]: %w", index, err)
		}
	}
	sort.Slice(canonical, func(left int, right int) bool {
		return canonical[left].CompareIdentity(canonical[right]) < 0
	})

	collectionIndex, err := validateLockedCollection(canonical)
	if err != nil {
		return LockedSection{}, err
	}
	for _, subject := range canonical {
		if err := validateNativeLockedSubject(subject); err != nil {
			return LockedSection{}, fmt.Errorf("locked subject %q refinement: %w", subject.SubjectID(), err)
		}
	}
	if err := validateNativeLockedCollection(collectionIndex); err != nil {
		return LockedSection{}, err
	}
	bySubject := make(map[topology.SubjectID]int, len(canonical))
	for index, subject := range canonical {
		bySubject[subject.SubjectID()] = index
	}
	canonicalInactive, err := canonicalInactiveSkills(inactive, collectionIndex.exactSupplyByEntity)
	if err != nil {
		return LockedSection{}, err
	}

	canonicalOrder, byOrderClass, err := validateLockedOrderConstraints(
		canonical,
		bySubject,
		orderConstraints,
	)
	if err != nil {
		return LockedSection{}, err
	}
	return LockedSection{
		subjects:         canonical,
		inactiveSkills:   canonicalInactive,
		orderConstraints: canonicalOrder,
		bySubject:        bySubject,
		byOrderClass:     byOrderClass,
	}, nil
}

// Subjects returns a stable defensive copy of all locked subjects.
func (section LockedSection) Subjects() []LockedSubjectContract {
	return append([]LockedSubjectContract(nil), section.subjects...)
}

// OrderConstraints returns a stable defensive copy sorted by order class.
func (section LockedSection) OrderConstraints() []hostrelation.RelationOrderConstraint {
	return append([]hostrelation.RelationOrderConstraint(nil), section.orderConstraints...)
}

// OrderConstraint returns the one locked constraint for classID when present.
func (section LockedSection) OrderConstraint(
	classID hostrelation.OrderClassID,
) (hostrelation.RelationOrderConstraint, bool) {
	index, ok := section.byOrderClass[classID]
	if !ok {
		return hostrelation.RelationOrderConstraint{}, false
	}
	return section.orderConstraints[index], true
}

// Subject returns the one contract for id when present.
func (section LockedSection) Subject(id topology.SubjectID) (LockedSubjectContract, bool) {
	index, ok := section.bySubject[id]
	if !ok {
		return LockedSubjectContract{}, false
	}
	return section.subjects[index], true
}

// ExactSupplySubject returns the canonical exact-Supply resource subject for one Desired entity.
func (section LockedSection) ExactSupplySubject(id entity.ID) (LockedSubjectContract, bool) {
	subject, err := resourcetopology.Subject(id)
	if err != nil {
		return LockedSubjectContract{}, false
	}
	return section.Subject(subject)
}

// Len returns the number of canonical locked subjects.
func (section LockedSection) Len() int { return len(section.subjects) }

// OrderLen returns the number of locked relative-order constraints.
func (section LockedSection) OrderLen() int { return len(section.orderConstraints) }

// Validate rejects malformed or non-canonical lock snapshots.
func Validate(file File) error {
	if file.Version != CurrentVersion && file.Version != LegacyVersion {
		return fmt.Errorf("unsupported lockfile version %d", file.Version)
	}
	canonical, err := NewLockedSection(
		file.Locked.subjects,
		file.Locked.orderConstraints,
		file.Locked.inactiveSkills...,
	)
	if err != nil {
		return err
	}
	if file.Version == CurrentVersion {
		if file.Locked.discovery == nil {
			return fmt.Errorf("missing lock discovery evidence")
		}
		checked, err := NewDiscoveryFile(canonical, file.Locked.discovery.groups, file.Locked.discovery.exclusions)
		if err != nil {
			return err
		}
		if checked.Locked.DiscoveryDigest() != file.Locked.DiscoveryDigest() {
			return fmt.Errorf("inconsistent lock discovery evidence")
		}
	} else if file.Locked.discovery != nil {
		return fmt.Errorf("schema %d cannot carry lock discovery evidence", file.Version)
	}
	if !slices.Equal(canonical.inactiveSkills, file.Locked.inactiveSkills) {
		return fmt.Errorf("inactive skill collection is not in canonical order")
	}
	if canonical.Len() != file.Locked.Len() {
		return fmt.Errorf("locked subject collection length changed during validation")
	}
	for index, subject := range canonical.subjects {
		if !subject.Equal(file.Locked.subjects[index]) {
			return fmt.Errorf("locked subject collection is not in canonical order at index %d", index)
		}
	}
	if canonical.OrderLen() != file.Locked.OrderLen() {
		return fmt.Errorf("locked order-constraint collection length changed during validation")
	}
	for index, constraint := range canonical.orderConstraints {
		if !constraint.Equal(file.Locked.orderConstraints[index]) {
			return fmt.Errorf(
				"locked order-constraint collection is not in canonical order at index %d",
				index,
			)
		}
	}
	return nil
}

// DeltaStatus identifies how a locked subject changed between two snapshots.
type DeltaStatus string

const (
	DeltaStatusAdded     DeltaStatus = "added"
	DeltaStatusRemoved   DeltaStatus = "removed"
	DeltaStatusChanged   DeltaStatus = "changed"
	DeltaStatusUnchanged DeltaStatus = "unchanged"
)

// DeltaEntry describes one changed or unchanged locked subject.
type DeltaEntry struct {
	Status DeltaStatus
	Key    topology.SubjectID
	Before LockedSubjectContract
	After  LockedSubjectContract
}

// DeltaCounts summarizes locked-subject statuses.
type DeltaCounts struct {
	Added     int
	Changed   int
	Removed   int
	Unchanged int
}

// Delta compares two reproducible lock snapshots.
type Delta struct {
	entries           []DeltaEntry
	orderEntries      []OrderDeltaEntry
	listingChanges    []SkillListingChange
	membershipChanged bool
}

// BuildDelta compares canonical lock snapshots by SubjectID.
func BuildDelta(before File, after File) Delta {
	beforeEntries := subjectMap(before)
	afterEntries := subjectMap(after)
	keys := make([]topology.SubjectID, 0, len(beforeEntries)+len(afterEntries))
	seen := make(map[topology.SubjectID]struct{}, len(beforeEntries)+len(afterEntries))
	for key := range beforeEntries {
		keys = appendKey(keys, seen, key)
	}
	for key := range afterEntries {
		keys = appendKey(keys, seen, key)
	}
	sort.Slice(keys, func(left int, right int) bool {
		return topology.CompareSubjectID(keys[left], keys[right]) < 0
	})

	entries := make([]DeltaEntry, 0, len(keys))
	for _, key := range keys {
		beforeSubject, hadBefore := beforeEntries[key]
		afterSubject, hasAfter := afterEntries[key]
		switch {
		case !hadBefore && hasAfter:
			entries = append(entries, DeltaEntry{Status: DeltaStatusAdded, Key: key, After: afterSubject})
		case hadBefore && !hasAfter:
			entries = append(entries, DeltaEntry{Status: DeltaStatusRemoved, Key: key, Before: beforeSubject})
		case beforeSubject.Equal(afterSubject):
			entries = append(entries, DeltaEntry{Status: DeltaStatusUnchanged, Key: key, Before: beforeSubject, After: afterSubject})
		default:
			entries = append(entries, DeltaEntry{Status: DeltaStatusChanged, Key: key, Before: beforeSubject, After: afterSubject})
		}
	}
	return Delta{
		entries:        entries,
		orderEntries:   buildOrderDelta(before, after),
		listingChanges: compareSkillListings(before.Locked, after.Locked),
		membershipChanged: before.Version == CurrentVersion && after.Version == CurrentVersion &&
			(!slices.Equal(before.Locked.inactiveSkills, after.Locked.inactiveSkills) ||
				!before.Locked.ExcludedKeys().Equal(after.Locked.ExcludedKeys())),
	}
}

// Entries returns a stable copy of delta entries.
func (delta Delta) Entries() []DeltaEntry {
	return append([]DeltaEntry(nil), delta.entries...)
}

// EntriesWithStatus returns stable entries with the selected status.
func (delta Delta) EntriesWithStatus(status DeltaStatus) []DeltaEntry {
	entries := make([]DeltaEntry, 0)
	for _, entry := range delta.entries {
		if entry.Status == status {
			entries = append(entries, entry)
		}
	}
	return entries
}

// Counts returns locked-subject status counts.
func (delta Delta) Counts() DeltaCounts {
	counts := DeltaCounts{}
	for _, entry := range delta.entries {
		switch entry.Status {
		case DeltaStatusAdded:
			counts.Added++
		case DeltaStatusRemoved:
			counts.Removed++
		case DeltaStatusChanged:
			counts.Changed++
		case DeltaStatusUnchanged:
			counts.Unchanged++
		}
	}
	return counts
}

// HasChanges includes discovery changes even when no installation is selected.
func (delta Delta) HasChanges() bool {
	counts := delta.Counts()
	orderCounts := delta.OrderCounts()
	return len(delta.listingChanges) != 0 || delta.membershipChanged || counts.Added != 0 ||
		counts.Removed != 0 ||
		counts.Changed != 0 ||
		orderCounts.Added != 0 ||
		orderCounts.Removed != 0 ||
		orderCounts.Changed != 0
}

func subjectMap(file File) map[topology.SubjectID]LockedSubjectContract {
	subjects := file.Locked.Subjects()
	entries := make(map[topology.SubjectID]LockedSubjectContract, len(subjects))
	for _, subject := range subjects {
		entries[subject.SubjectID()] = subject
	}
	return entries
}

func appendKey(
	keys []topology.SubjectID,
	seen map[topology.SubjectID]struct{},
	key topology.SubjectID,
) []topology.SubjectID {
	if _, exists := seen[key]; exists {
		return keys
	}
	seen[key] = struct{}{}
	return append(keys, key)
}
