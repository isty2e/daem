package clipresent

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type lockChangeGroupKey struct {
	resource entity.ID
	subject  topology.SubjectID
}

func lockChangeGroupFor(contract lock.LockedSubjectContract) lockChangeGroupKey {
	if id := contract.EntityID(); id.Kind() != "" {
		return lockChangeGroupKey{resource: id}
	}
	return lockChangeGroupKey{subject: contract.SubjectID()}
}

type lockChangeLocation struct {
	scope    target.Scope
	consumer target.Target
}

type lockChangeSnapshot struct {
	count     int
	locations map[lockChangeLocation]int
}

func (snapshot *lockChangeSnapshot) record(contract lock.LockedSubjectContract) {
	snapshot.count++
	if snapshot.locations == nil {
		snapshot.locations = make(map[lockChangeLocation]int)
	}
	if spec, ok := contract.Realization(); ok {
		for _, consumer := range spec.ConsumerTargets() {
			snapshot.locations[lockChangeLocation{spec.Scope(), consumer}]++
		}
		return
	}
	use, _ := contract.ExactFileUse()
	snapshot.locations[lockChangeLocation{scope: use.Scope()}]++
}

func (snapshot lockChangeSnapshot) uniqueTargets(scope target.Scope) ([]target.Target, bool) {
	var consumers []target.Target
	for location, count := range snapshot.locations {
		if location.scope == scope && location.consumer != "" {
			if count != 1 {
				return nil, false
			}
			consumers = append(consumers, location.consumer)
		}
	}
	slices.Sort(consumers)
	return consumers, true
}

type lockChangeGroup struct {
	entries          []lock.DeltaEntry
	before           lockChangeSnapshot
	after            lockChangeSnapshot
	placementChanges int
}

func printCompactLockChanges(output io.Writer, delta lock.Delta) {
	if !delta.HasChanges() {
		fmt.Fprintln(output, "No changes to locked entries or order.")
		return
	}

	entries := delta.Entries()
	groups := make(map[lockChangeGroupKey]*lockChangeGroup)
	var changed []lock.DeltaEntry
	for _, entry := range entries {
		if entry.Status != lock.DeltaStatusUnchanged {
			changed = append(changed, entry)
		}
	}
	var ordered []*lockChangeGroup
	for _, entry := range sortedHumanRows(changed, compactLockOrder) {
		contract, _ := lockDeltaContract(entry)
		key := lockChangeGroupFor(contract)
		group := groups[key]
		if group == nil {
			group = &lockChangeGroup{}
			groups[key] = group
			ordered = append(ordered, group)
		}
		group.entries = append(group.entries, entry)
		_, before := entry.Before.Realization()
		_, after := entry.After.Realization()
		if before || after {
			group.placementChanges++
		}
	}
	for _, entry := range entries {
		if group := groups[lockChangeGroupFor(entry.Before)]; group != nil && entry.Status != lock.DeltaStatusAdded {
			group.before.record(entry.Before)
		}
		if group := groups[lockChangeGroupFor(entry.After)]; group != nil && entry.Status != lock.DeltaStatusRemoved {
			group.after.record(entry.After)
		}
	}

	fmt.Fprintln(output, "Lockfile changes:")
	if changes := delta.SkillListingChanges(); len(changes) != 0 {
		fmt.Fprintf(output, "  skill group revisions changed: %d\n", len(changes))
	}
	projection := newLockIdentityProjection(lock.File{}, delta)
	for _, group := range ordered {
		group.print(output, projection)
	}
	for _, order := range delta.OrderEntries() {
		if order.Status != lock.DeltaStatusUnchanged {
			printCompactLockedOrder(output, order)
		}
	}
}

func compactLockOrder(entry lock.DeltaEntry) humanResourceOrder {
	contract, _ := lockDeltaContract(entry)
	var name string
	if id := contract.EntityID(); id.Kind() != "" {
		name = ResourceReference(id.Kind(), id.Name())
	}
	if spec, ok := contract.Realization(); ok {
		return humanResourceOrderFor(name, spec.ConsumerTargets(), spec.Scope())
	}
	use, _ := contract.ExactFileUse()
	return humanResourceOrderFor(name, nil, use.Scope())
}

func (group lockChangeGroup) print(output io.Writer, projection lockIdentityProjection) {
	sign := "~"
	switch {
	case group.before.count == 0:
		sign = "+"
	case group.after.count == 0:
		sign = "-"
	}
	first := group.entries[0]
	if sign == "+" && slices.ContainsFunc(group.entries, func(entry lock.DeltaEntry) bool {
		return entry.Status == lock.DeltaStatusChanged
	}) {
		sign = "~"
	}
	reference := lockHumanReference(first, projection, false)
	fmt.Fprintf(output, "  %s %s\n", sign, Escape(reference.displayName()))
	for _, entry := range group.entries {
		reference := lockHumanReference(entry, projection, false)
		group.printEntry(output, entry, reference, sign)
	}
}

func (group lockChangeGroup) printEntry(output io.Writer, entry lock.DeltaEntry, reference humanResourceReference, sign string) {
	contract, _ := lockDeltaContract(entry)
	placement, realized := contract.Realization()

	var summarizedTargets bool
	if realized && sign == "~" {
		if change, summarized := group.placementTargetTransition(entry, placement); summarized {
			printLockField(output, "targets ("+string(placement.Scope())+")", change)
			summarizedTargets = true
		}
	}

	if entry.Status == lock.DeltaStatusChanged {
		reasons := compactLockEntryReasons(entry)
		if realized {
			if !summarizedTargets {
				printLockField(output, "placement", group.placementLocation(placement, reference))
			}
		} else if use, ok := contract.ExactFileUse(); ok && !slices.Contains(reasons, lock.SubjectChangeExactFileUse) {
			printLockField(output, "file source", string(use.Scope()))
		}
		for _, reason := range reasons {
			if summarizedTargets && reason == lock.SubjectChangeRealization {
				continue
			}
			label, value := compactLockReason(entry, reason)
			printLockField(output, label, value)
		}
		return
	}

	if realized {
		if summarizedTargets {
			return
		}
		location := group.placementLocation(placement, reference)
		if sign == "~" {
			printLockField(output, lockDeltaSign(entry.Status)+" placement", location)
		} else {
			printLockField(output, "targets", location)
		}
		return
	}

	use, scoped := contract.ExactFileUse()
	value := string(use.Scope())
	if group.before.locations[lockChangeLocation{scope: use.Scope()}] > 1 ||
		group.after.locations[lockChangeLocation{scope: use.Scope()}] > 1 {
		value = strings.TrimSpace(value + " subject=" + reference.subject)
	}
	if scoped {
		field := "file source"
		if sign == "~" {
			field = lockDeltaSign(entry.Status) + " " + field
		}
		printLockField(output, field, value)
	} else if sign == "~" || value != "" {
		field := "source"
		if sign == "~" {
			field = lockDeltaSign(entry.Status) + " " + field
		}
		if value == "" {
			value = "locked"
		}
		printLockField(output, field, value)
	}
}

func (group lockChangeGroup) placementTargetTransition(entry lock.DeltaEntry, placement realization.RealizationSpec) (string, bool) {
	if entry.Status == lock.DeltaStatusChanged {
		before, _ := entry.Before.Realization()
		beforePath, hadPath := before.ManagedPathProjection()
		afterPath, hasPath := placement.ManagedPathProjection()
		if !hadPath || !hasPath || !beforePath.EqualExceptConsumers(afterPath) {
			return "", false
		}
	}
	return group.targetTransition(placement.Scope())
}

func (group lockChangeGroup) targetTransition(scope target.Scope) (string, bool) {
	if group.placementChanges != 1 {
		return "", false
	}
	before, beforeUnique := group.before.uniqueTargets(scope)
	after, afterUnique := group.after.uniqueTargets(scope)
	if !beforeUnique || !afterUnique || slices.Equal(before, after) {
		return "", false
	}
	return lockTransition(lockTargets(before), lockTargets(after)), true
}

func (group lockChangeGroup) placementLocation(spec realization.RealizationSpec, reference humanResourceReference) string {
	consumers := spec.ConsumerTargets()
	location := changeLocation(consumers, spec.Scope())
	for _, consumer := range consumers {
		key := lockChangeLocation{spec.Scope(), consumer}
		if group.before.locations[key] > 1 || group.after.locations[key] > 1 {
			return location + "; placement " + spec.PlacementID() + "; subject=" + reference.subject
		}
	}
	return location
}

func lockDeltaSign(status lock.DeltaStatus) string {
	switch status {
	case lock.DeltaStatusAdded:
		return "+"
	case lock.DeltaStatusRemoved:
		return "-"
	default:
		return "~"
	}
}

func printLockField(output io.Writer, label, value string) {
	fmt.Fprintf(output, "      %s: %s\n", label, Escape(value))
}

func lockTargets(consumers []target.Target) string {
	if len(consumers) == 0 {
		return "(none)"
	}
	return strings.Join(targetStrings(consumers), ", ")
}

func lockTransition(before string, after string) string {
	if before == after {
		return "changed"
	}
	return before + " -> " + after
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

func compactLockReason(entry lock.DeltaEntry, reason lock.SubjectChange) (string, string) {
	switch reason {
	case lock.SubjectChangeSourceID:
		return "source identity", "changed"
	case lock.SubjectChangeResolvedRef:
		return "source revision", "changed"
	case lock.SubjectChangeArtifactKind:
		before, _ := entry.Before.ExactSupply()
		after, _ := entry.After.ExactSupply()
		return "source kind", lockTransition(string(before.Kind()), string(after.Kind()))
	case lock.SubjectChangeContentHash:
		return "source fingerprint", "changed"
	case lock.SubjectChangeExactSupply:
		return "locked source", "changed"
	case lock.SubjectChangeExactFileUse:
		return "file source", lockTransition(compactFileUse(entry.Before), compactFileUse(entry.After))
	case lock.SubjectChangeAgentConfigDestination:
		return "destination path", "changed"
	case lock.SubjectChangeRealization:
		before := compactLockPlacementDescription(entry.Before)
		after := compactLockPlacementDescription(entry.After)
		return "placement contract", lockTransition(before, after)
	case lock.SubjectChangeDerivation:
		return "derivation", lockTransition(compactDerivationKind(entry.Before), compactDerivationKind(entry.After))
	default:
		return strings.ReplaceAll(lockChangeReasonName(reason), "_", " "), "changed"
	}
}

func compactFileUse(contract lock.LockedSubjectContract) string {
	use, ok := contract.ExactFileUse()
	if !ok {
		return "(none)"
	}
	if use.Executable() {
		return string(use.Scope()) + " (executable)"
	}
	return string(use.Scope()) + " (non-executable)"
}

func compactLockPlacementDescription(contract lock.LockedSubjectContract) string {
	placement, ok := contract.Realization()
	if !ok {
		return "(none)"
	}
	return changeLocation(placement.ConsumerTargets(), placement.Scope()) + "; " + placement.PlacementID()
}

func compactDerivationKind(contract lock.LockedSubjectContract) string {
	derivation, ok := contract.Derivation()
	if !ok {
		return "(none)"
	}
	if derivation.Kind() == lock.DerivationDirectResolution {
		return "direct"
	}
	return "deterministic transform"
}

func printCompactLockedOrder(output io.Writer, entry lock.OrderDeltaEntry) {
	sign := lockDeltaSign(entry.Status)
	fmt.Fprintf(output, "  %s desired extension order  %s\n", sign, Escape(lockedOrderLocation(entry.Key)))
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
