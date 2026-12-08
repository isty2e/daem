package clipresent

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
)

type compactLockPlacement struct {
	resource entity.ID
	scope    target.Scope
	consumer target.Target
}

type compactLockChanges struct {
	remaining  map[entity.ID]bool
	removed    map[entity.ID][]lock.DeltaEntry
	placements map[compactLockPlacement]int
}

func printCompactLockChanges(output io.Writer, delta lock.Delta) {
	var changes []lock.DeltaEntry
	facts := compactLockChanges{
		remaining:  make(map[entity.ID]bool),
		removed:    make(map[entity.ID][]lock.DeltaEntry),
		placements: make(map[compactLockPlacement]int),
	}
	for _, entry := range delta.Entries() {
		contract, _ := lockDeltaContract(entry)
		id := contract.EntityID()
		if entry.Status == lock.DeltaStatusRemoved {
			facts.removed[id] = append(facts.removed[id], entry)
		} else {
			facts.remaining[id] = true
		}
		if spec, ok := contract.Realization(); ok {
			for _, consumer := range spec.ConsumerTargets() {
				facts.placements[compactLockPlacement{id, spec.Scope(), consumer}]++
			}
		}
		if entry.Status != lock.DeltaStatusUnchanged {
			changes = append(changes, entry)
		}
	}
	var orders []lock.OrderDeltaEntry
	for _, order := range delta.OrderEntries() {
		if order.Status != lock.DeltaStatusUnchanged {
			orders = append(orders, order)
		}
	}
	if len(changes) == 0 && len(orders) == 0 {
		fmt.Fprintln(output, "No lockfile changes.")
		return
	}

	fmt.Fprintln(output, "Lockfile changes:")
	projection := newLockIdentityProjection(lock.File{}, delta)
	shownRemovals := make(map[entity.ID]bool)
	for _, entry := range sortedHumanRows(changes, compactLockOrder) {
		contract, _ := lockDeltaContract(entry)
		id := contract.EntityID()
		reference := lockHumanReference(entry, projection, false)
		if entry.Status == lock.DeltaStatusRemoved && id.Kind() != "" && !facts.remaining[id] {
			if shownRemovals[id] {
				continue
			}
			removed := facts.removed[id]
			location, compact := completeLockRemoval(removed)
			printChangeRow(output, "- Removed resource", reference.resource, location)
			if !compact {
				for _, detail := range sortedHumanRows(removed, compactLockOrder) {
					facts.printEntry(output, detail, lockHumanReference(detail, projection, false))
				}
			}
			shownRemovals[id] = true
			continue
		}
		facts.printEntry(output, entry, reference)
	}
	for _, order := range orders {
		printCompactLockedOrder(output, order)
	}
}

func compactLockOrder(entry lock.DeltaEntry) humanResourceOrder {
	contract, _ := lockDeltaContract(entry)
	var reference string
	if id := contract.EntityID(); id.Kind() != "" {
		reference = ResourceReference(id.Kind(), id.Name())
	}
	if spec, ok := contract.Realization(); ok {
		return humanResourceOrderFor(reference, spec.ConsumerTargets(), spec.Scope())
	}
	if use, ok := contract.ExactFileUse(); ok {
		return humanResourceOrderFor(reference, nil, use.Scope())
	}
	return humanResourceOrderFor(reference, nil, "")
}

func completeLockRemoval(entries []lock.DeltaEntry) (string, bool) {
	byScope := make(map[target.Scope][]target.Target)
	hasSource := false
	var fileSourceScope target.Scope
	for _, entry := range entries {
		spec, realized := entry.Before.Realization()
		if !realized {
			if _, source := entry.Before.ExactSupply(); !source || hasSource {
				return "", false
			}
			hasSource = true
			if use, scoped := entry.Before.ExactFileUse(); scoped {
				fileSourceScope = use.Scope()
			}
			continue
		}
		scope := spec.Scope()
		for _, consumer := range spec.ConsumerTargets() {
			if slices.Contains(byScope[scope], consumer) {
				return "", false
			}
			byScope[scope] = append(byScope[scope], consumer)
		}
	}

	locations := make([]string, 0, len(byScope)+1)
	if fileSourceScope != "" {
		locations = append(locations, "file source ("+string(fileSourceScope)+")")
	}
	for _, scope := range []target.Scope{target.ScopeGlobal, target.ScopeProject} {
		if consumers := byScope[scope]; len(consumers) != 0 {
			locations = append(locations, changeLocation(consumers, scope))
		}
	}
	return strings.Join(locations, "; "), true
}

func (facts compactLockChanges) printEntry(output io.Writer, entry lock.DeltaEntry, reference humanResourceReference) {
	contract, _ := lockDeltaContract(entry)
	name := reference.displayName()
	var location string
	verb := "+ Added"
	if entry.Status == lock.DeltaStatusRemoved {
		verb = "- Removed entry"
	}
	if spec, ok := contract.Realization(); ok {
		consumers, scope := spec.ConsumerTargets(), spec.Scope()
		location = changeLocation(consumers, scope)
		if entry.Status == lock.DeltaStatusChanged {
			if before, ok := entry.Before.Realization(); ok {
				oldConsumers := before.ConsumerTargets()
				if before.Scope() != scope || !slices.Equal(oldConsumers, consumers) {
					location = changeLocation(oldConsumers, before.Scope()) + " -> " + location
				}
				if before.PlacementID() != spec.PlacementID() {
					location += "; " + before.PlacementID() + " -> " + spec.PlacementID()
				}
			}
		}
		for _, consumer := range consumers {
			key := compactLockPlacement{contract.EntityID(), scope, consumer}
			if facts.placements[key] > 1 && reference.resource != "" {
				location += "; placement " + spec.PlacementID() + "; " + reference.subject
				break
			}
		}
		if entry.Status == lock.DeltaStatusRemoved {
			verb = "- Removed target"
		}
	} else if use, ok := contract.ExactFileUse(); ok {
		location = string(use.Scope())
	}
	if entry.Status == lock.DeltaStatusChanged {
		reasons := compactLockEntryReasons(entry)
		if len(reasons) == 1 && reasons[0] == lock.SubjectChangeRealization {
			verb = "~ Updated setup"
		} else {
			verb = "~ Updated"
			if location != "" {
				location += "; "
			}
			location += compactLockReasons(reasons)
		}
	}
	printChangeRow(output, verb, name, location)
}

func compactLockEntryReasons(entry lock.DeltaEntry) []lock.SubjectChange {
	reasons := entry.Before.ChangeReasons(entry.After)
	derivationIndex := slices.Index(reasons, lock.SubjectChangeDerivation)
	if derivationIndex >= 0 && slices.ContainsFunc(reasons, isExactSupplyChangeReason) &&
		directResolutionRepeatsSupply(entry.Before) && directResolutionRepeatsSupply(entry.After) {
		return slices.Delete(reasons, derivationIndex, derivationIndex+1)
	}

	return reasons
}

func isExactSupplyChangeReason(reason lock.SubjectChange) bool {
	switch reason {
	case lock.SubjectChangeSourceID, lock.SubjectChangeResolvedRef, lock.SubjectChangeArtifactKind,
		lock.SubjectChangeContentHash, lock.SubjectChangeExactSupply:
		return true
	default:
		return false
	}
}

func directResolutionRepeatsSupply(contract lock.LockedSubjectContract) bool {
	supply, hasSupply := contract.ExactSupply()
	derivation, hasDerivation := contract.Derivation()
	if !hasSupply || !hasDerivation {
		return false
	}

	resolved, direct := derivation.DirectResolution()
	return direct && resolved.Equal(supply)
}

func compactLockReasons(reasons []lock.SubjectChange) string {
	labels := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		switch reason {
		case lock.SubjectChangeArtifactKind:
			labels = append(labels, "source changed between file and directory")
		case lock.SubjectChangeResolvedRef:
			labels = append(labels, "source revision")
		case lock.SubjectChangeContentHash:
			labels = append(labels, "source content or executable status")
		case lock.SubjectChangeExactSupply:
			labels = append(labels, "locked source")
		case lock.SubjectChangeAgentConfigDestination:
			labels = append(labels, "destination path")
		case lock.SubjectChangeRealization:
			labels = append(labels, "setup")
		default:
			labels = append(labels, strings.ReplaceAll(lockChangeReasonName(reason), "_", " "))
		}
	}
	return strings.Join(labels, ", ")
}

func printCompactLockedOrder(output io.Writer, entry lock.OrderDeltaEntry) {
	verb := "~ Updated order"
	switch entry.Status {
	case lock.DeltaStatusAdded:
		verb = "+ Added order"
	case lock.DeltaStatusRemoved:
		verb = "- Removed order"
	}
	printChangeRow(output, verb, "desired extension order", lockedOrderLocation(entry.Key))
}

func lockedOrderLocation(class hostrelation.OrderClassID) string {
	for _, admission := range profile.ExtensionOrderAdmissions() {
		capability := admission.Capability()
		if capability.ClassID() == class {
			return changeLocation([]target.Target{admission.Target()}, capability.Scope())
		}
	}
	return "class " + string(class)
}
