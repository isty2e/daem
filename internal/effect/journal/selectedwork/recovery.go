// Package selectedwork admits the observed selected-output recovery schedule
// against the existing physical operation budget. Work measurements do not
// grant access to the journal, registry, or host.
package selectedwork

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
)

// JournalTree accounts the JSON and every payload leaf, including the payload
// directory when present. Recovery and staging use the same inclusive limit.
func JournalTree(recordBytes int64, payloads []record.SelectedPayload) (filesystem.TreeTraversalLimits, error) {
	limit := inventory.RecoveryTreeTraversalLimits()
	entries, depth := 1, 0
	if len(payloads) > 0 {
		entries++
		depth = 1
	}
	if recordBytes <= 0 || recordBytes > limit.MaximumBytes() || len(payloads) > limit.MaximumEntries()-entries || depth > limit.MaximumDepth() {
		return filesystem.TreeTraversalLimits{}, fmt.Errorf("selected journal exceeds retirement tree limits")
	}
	total := recordBytes
	for _, p := range payloads {
		if p.Size < 0 || p.Size > limit.MaximumBytes()-total {
			return filesystem.TreeTraversalLimits{}, fmt.Errorf("selected journal exceeds retirement tree byte limits")
		}
		total += p.Size
	}
	return filesystem.NewTreeTraversalLimits(entries+len(payloads), depth, total)
}

type observation struct {
	paths, entries int
	bytes          int64
}

func (w *observation) add(n int, item observation) {
	w.paths = int(boundedAdd(int64(w.paths), int64(n), int64(item.paths), filesystem.MaximumPhysicalPathComponentVisits))
	w.entries = int(boundedAdd(int64(w.entries), int64(n), int64(item.entries), physicalwork.MaximumPhysicalEntries))
	w.bytes = boundedAdd(w.bytes, int64(n), item.bytes, physicalwork.MaximumPhysicalBytes)
}

func boundedAdd(current, count, unit, maximum int64) int64 {
	if current < 0 || count < 0 || unit < 0 || current > maximum || count != 0 && unit > (maximum-current)/count {
		return maximum + 1
	}
	return current + count*unit
}

// HostWork is bounded work from the declared images and qualified topology.
// Listing entries include the complete observed immediate-child scans and any
// growth from the planned effect. Unrelated file bodies are never counted.
func HostWork(value record.SelectedPayloadRecord, skillListings int) (scan, write observation) {
	switch r := value.(type) {
	case record.Skill:
		scan.entries = skillListings
		for _, p := range r.Placements() {
			seen := make(map[string]bool)
			for _, m := range p.Effects {
				// Member capture is at most one direct entry and one bounded
				// payload read. Parents have separate metadata/name-list seals.
				depth := components(filepath.Join(p.HostPath, filepath.FromSlash(m.Path)))
				scan.add(1, observation{paths: selectedMetadataPathWork(depth), entries: 2, bytes: max(m.Before.Size, m.After.Size)})
				for parent := path.Dir(m.Path); ; parent = path.Dir(parent) {
					if !seen[parent] {
						seen[parent] = true
						scan.add(1, observation{paths: selectedMetadataPathWork(components(filepath.Join(p.HostPath, filepath.FromSlash(parent)))), entries: 1})
					}
					if parent == "." {
						break
					}
				}
				// Kind transitions can unlink first and then publish the prior
				// image. A published file needs only its selected undo blob.
				write.add(1, mutationWork(depth, m.Before.Size))
			}
		}
	case record.SelectedFile:
		for _, p := range r.Placements() {
			if p.Before == p.After {
				continue
			}
			depth := components(p.HostPath)
			scan.add(1, observation{paths: selectedMetadataPathWork(depth), entries: 1, bytes: max(p.Before.Size, p.After.Size)})
			write.add(1, mutationWork(depth, p.Before.Size))
		}
	}
	return scan, write
}

func components(name string) int {
	return len(strings.FieldsFunc(filepath.ToSlash(filepath.Clean(name)), func(r rune) bool { return r == '/' }))
}

func selectedMetadataPathWork(depth int) int {
	// Covers fresh root/parent capture, exact name/entry/metadata qualification,
	// and a bounded payload read. A full rooted traversal charges root custody
	// and path seals in addition to the corresponding unrooted file work.
	work, _ := commit.MaximumFileSnapshotWork(depth, 0)
	return (work.PathWork() + depth) * 8
}

func mutationWork(depth int, payloadBytes int64) observation {
	storage, _ := commit.MaximumFileCommitWork(depth, payloadBytes)
	return observation{paths: selectedMetadataPathWork(depth) + storage.PathWork(), entries: 1, bytes: payloadBytes}
}

// ReserveInvocation projects a complete recover onto a scratch allocation.
// The command and its rollback must fit the same physical operation budget.
func ReserveInvocation(recoveryRoot, operationID string, value record.SelectedPayloadRecord, listings int, budget *physicalwork.Budget) error {
	census, err := fileset.MaximumFenceCensusWork(filepath.Dir(recoveryRoot), physicalwork.MaximumPhysicalPathDepth)
	if err != nil {
		return err
	}
	// Public planning, the leased replan, and terminal reporting each inspect
	// the file-set fence. The first two also read the protection registry.
	for range 3 {
		if err := budget.AdmitPhysicalWork(census.PathComponents, census.Entries, census.Bytes); err != nil {
			return err
		}
	}
	for range 2 {
		if err := ownershipstore.ReserveProtectionRegistryPayload(budget); err != nil {
			return err
		}
	}
	return reserve(recoveryRoot, operationID, value, listings, budget, false)
}

// RequireRemaining verifies the remaining recovery work on the exact live
// invocation allocation, before mutation. A copied budget does not grant a
// fresh allocation; it only checks headroom while the caller retains control.
func RequireRemaining(recoveryRoot, operationID string, value record.SelectedPayloadRecord, listings int, budget *physicalwork.Budget) error {
	return budget.CheckPhysicalCapacity(func(probe *physicalwork.Budget) error {
		return reserve(recoveryRoot, operationID, value, listings, probe, true)
	})
}

func reserve(recoveryRoot, operationID string, value record.SelectedPayloadRecord, listings int, budget *physicalwork.Budget, alreadyQualified bool) error {
	if !filepath.IsAbs(recoveryRoot) {
		return fmt.Errorf("selected recovery requires its absolute recovery root")
	}
	content, err := value.Encode()
	if err != nil {
		return err
	}
	payloads := value.Payloads()
	limits, err := JournalTree(int64(len(content)), payloads)
	if err != nil {
		return err
	}
	tree, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		return err
	}
	if err := budget.AdmitRetirementDirectoryObservation(tree); err != nil {
		return err
	}
	// A selected record cannot CAS after publication. Use the identical tree
	// reservation function as active retirement, including its cleanup passes.
	if err := budget.ReserveImmutableActiveRetirementTree(tree, int64(len(content)), 2*components(recoveryRoot)); err != nil {
		return err
	}
	control, err := retirement.NewRecord(operationID, record.Fingerprint(content), retirement.PhasePrepared)
	if err != nil {
		return err
	}
	controlBytes, err := retirement.Encode(control)
	if err != nil {
		return err
	}
	final, err := control.Finalizing()
	if err != nil {
		return err
	}
	finalBytes, err := retirement.Encode(final)
	if err != nil {
		return err
	}
	// Control creation, the two phase records and its cleanup are the same
	// finite retirement vocabulary; changing payload count cannot change them.
	controlTree, _ := workmeasure.NewArtifactWork(1, int64(max(len(controlBytes), len(finalBytes))))
	if err := budget.ReserveRetirementArtifactWork(controlTree); err != nil {
		return err
	}
	if err := budget.ReserveRetirementDirectoryPasses(controlTree, 3); err != nil {
		return err
	}
	if err := budget.ReserveRetirementRootedCleanup(controlTree, 2*components(recoveryRoot)); err != nil {
		return err
	}
	controlFile, _ := workmeasure.NewArtifactWork(0, controlTree.Bytes())
	if err := budget.ReserveRetirementFilePasses(controlFile, 2); err != nil {
		return err
	}
	scan, write := HostWork(value, listings)
	depth := components(filepath.Join(recoveryRoot, operationID, record.SkillBlobDirectory, "image"))
	imageDirectory := observation{paths: selectedMetadataPathWork(depth), entries: 2*len(payloads) + 2, bytes: int64(len(content))}
	imageRead := observation{paths: selectedMetadataPathWork(depth), entries: 1}
	var digest observation
	for _, p := range payloads {
		single := imageRead
		single.bytes = p.Size
		digest.add(1, single)
	}
	placements := 0
	switch r := value.(type) {
	case record.Skill:
		placements = len(r.Placements())
	case record.SelectedFile:
		placements = len(r.Placements())
	}
	var total observation
	if !alreadyQualified {
		// Initial disclosure and leased replan each verify host and images.
		total.add(2, scan)
		total.add(2, imageDirectory)
		total.add(2, digest)
	}
	// Qualified re-assessment, per-placement undo capture, terminal validation,
	// and retained-failure diagnosis. The first three can reuse image receipts;
	// an independent retained classification still verifies image bytes.
	total.add(4, scan)
	total.add(4+placements, imageDirectory)
	total.add(1, digest)
	total.add(1, write)
	total.add(rollbackImageCount(payloads), observation{paths: imageRead.paths})
	// Existing control/StateDir/Registry traversal is independent of file
	// count. Charge explicit bounded path visits for these control operations.
	total.paths += selectedMetadataPathWork(depth) * (12 + placements)
	return budget.AdmitPhysicalWork(total.paths, total.entries, total.bytes)
}

// ReserveUndoContinuation transfers bounded undo and terminal verification
// slices from the one live budget, after fresh assessment and retirement
// reservation. It must run before the first compensation write.
func ReserveUndoContinuation(root, id string, value record.SelectedPayloadRecord, listings, placements int, budget *physicalwork.Budget) (*physicalwork.Budget, *physicalwork.Budget, error) {
	content, err := value.Encode()
	if err != nil {
		return nil, nil, err
	}
	scan, writes := HostWork(value, listings)
	depth := components(filepath.Join(root, id, record.SkillBlobDirectory, "image"))
	open := observation{paths: selectedMetadataPathWork(depth), entries: 2*len(value.Payloads()) + 2, bytes: int64(len(content))}
	undo := scan // per-placement undo acquisition, using verified payload identities
	undo.add(placements, open)
	undo.add(1, writes)
	undo.add(rollbackImageCount(value.Payloads()), observation{paths: selectedMetadataPathWork(depth)})
	terminal := scan
	terminal.add(1, open)
	terminal.paths += selectedMetadataPathWork(depth) * (12 + placements)
	forward, err := invocationWork(undo)
	if err != nil {
		return nil, nil, err
	}
	safety, err := invocationWork(terminal)
	if err != nil {
		return nil, nil, err
	}
	reservation, err := budget.ReserveInvocation(forward, safety)
	if err != nil {
		return nil, nil, err
	}
	return reservation.Take()
}

func rollbackImageCount(payloads []record.SelectedPayload) int {
	count := 0
	for _, p := range payloads {
		if strings.HasSuffix(p.Name, "-before") {
			count++
		}
	}
	return count
}

func invocationWork(w observation) (physicalwork.InvocationWork, error) {
	if w.paths < 0 || w.paths > filesystem.MaximumPhysicalPathComponentVisits {
		return physicalwork.InvocationWork{}, fmt.Errorf("selected invocation path work exceeds operation capacity")
	}
	artifact, err := workmeasure.NewArtifactWork(w.entries, w.bytes)
	if err != nil {
		return physicalwork.InvocationWork{}, err
	}
	var charges []int
	for left := w.paths; left > 0; {
		charge := min(left, physicalwork.MaximumPhysicalPathDepth)
		charges = append(charges, charge)
		left -= charge
	}
	return physicalwork.NewInvocationWork(charges, artifact)
}
