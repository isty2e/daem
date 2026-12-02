// Package selectedwork estimates selected-output recovery against the physical
// operation budget. An estimate describes work, not authority to perform it.
package selectedwork

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

// Estimate is bound to one recovery directory, record and host assessment.
type Estimate struct {
	root                      string
	tree, control             workmeasure.ArtifactWork
	recordBytes               int64
	placements, imagePathWork int
	images, beforeImages      int
	scan, write               observation
}

// JournalTree counts journal.json, the optional image directory and its files
// against the same inclusive bounds used when retiring the journal.
func JournalTree(recordBytes int64, payloads []record.SelectedPayload) (filesystem.TreeTraversalLimits, error) {
	return journalTree(recordBytes, len(payloads), func(i int) int64 { return payloads[i].Size })
}

func journalTree(recordBytes int64, imageCount int, sizeAt func(int) int64) (filesystem.TreeTraversalLimits, error) {
	limit := inventory.RecoveryTreeTraversalLimits()
	entries, depth := 1, 0
	if imageCount != 0 {
		entries++
		depth = 1
	}
	if recordBytes <= 0 || recordBytes > limit.MaximumBytes() || imageCount > limit.MaximumEntries()-entries || depth > limit.MaximumDepth() {
		return filesystem.TreeTraversalLimits{}, fmt.Errorf("selected journal exceeds retirement tree limits")
	}
	total := recordBytes
	for i := range imageCount {
		size := sizeAt(i)
		if size < 0 || size > limit.MaximumBytes()-total {
			return filesystem.TreeTraversalLimits{}, fmt.Errorf("selected journal exceeds retirement tree byte limits")
		}
		total += size
	}
	return filesystem.NewTreeTraversalLimits(entries+imageCount, depth, total)
}

// ForFile measures recovery at the placements in a selected-file journal.
func ForFile(root string, value record.SelectedFile) (Estimate, error) {
	content, err := value.Encode()
	if err != nil {
		return Estimate{}, err
	}
	blobs := value.Blobs()
	w, err := estimateJournal(root, value.OperationID(), content, len(blobs), func(i int) int64 { return blobs[i].Image.Size })
	if err != nil {
		return Estimate{}, err
	}
	for _, b := range blobs {
		if b.Before {
			w.beforeImages++
		}
	}

	placements := value.Placements()
	w.placements = len(placements)
	for _, p := range placements {
		if p.Before == p.After {
			continue
		}
		depth := components(p.HostPath)
		w.scan.add(1, observation{paths: metadataPathWork(depth), entries: 1, bytes: max(p.Before.Size, p.After.Size)})
		w.write.add(1, mutationWork(depth, p.Before.Size))
	}
	return w, nil
}

// ForSkill uses the immediate-child visits qualified for this assessment.
// A later assessment supplies its own count, including unrelated entries but
// not their file contents.
func ForSkill(root string, value record.Skill, listedEntries int) (Estimate, error) {
	if listedEntries < 0 {
		return Estimate{}, fmt.Errorf("negative skill directory listing work")
	}
	content, err := value.Encode()
	if err != nil {
		return Estimate{}, err
	}
	blobs := value.Blobs()
	w, err := estimateJournal(root, value.OperationID(), content, len(blobs), func(i int) int64 { return blobs[i].State.Size })
	if err != nil {
		return Estimate{}, err
	}
	for _, b := range blobs {
		if b.Before {
			w.beforeImages++
		}
	}

	placements := value.Placements()
	w.placements = len(placements)
	w.scan.entries = listedEntries
	for _, p := range placements {
		seen := make(map[string]bool)
		for _, m := range p.Effects {
			depth := components(filepath.Join(p.HostPath, filepath.FromSlash(m.Path)))
			w.scan.add(1, observation{paths: metadataPathWork(depth), entries: 2, bytes: max(m.Before.Size, m.After.Size)})
			for parent := path.Dir(m.Path); !seen[parent]; parent = path.Dir(parent) {
				seen[parent] = true
				parentDepth := components(filepath.Join(p.HostPath, filepath.FromSlash(parent)))
				w.scan.add(1, observation{paths: metadataPathWork(parentDepth), entries: 1})
			}
			w.write.add(1, mutationWork(depth, m.Before.Size))
		}
	}
	return w, nil
}

func estimateJournal(root, id string, content []byte, imageCount int, sizeAt func(int) int64) (Estimate, error) {
	if !filepath.IsAbs(root) {
		return Estimate{}, fmt.Errorf("selected recovery requires its absolute recovery root")
	}
	recordBytes := int64(len(content))
	limits, err := journalTree(recordBytes, imageCount, sizeAt)
	if err != nil {
		return Estimate{}, err
	}
	tree, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		return Estimate{}, err
	}

	control, err := retirement.NewRecord(id, record.Fingerprint(content), retirement.PhasePrepared)
	if err != nil {
		return Estimate{}, err
	}
	preparedBytes, err := retirement.Encode(control)
	if err != nil {
		return Estimate{}, err
	}
	final, err := control.Finalizing()
	if err != nil {
		return Estimate{}, err
	}
	finalBytes, err := retirement.Encode(final)
	if err != nil {
		return Estimate{}, err
	}
	controlTree, err := workmeasure.NewArtifactWork(1, int64(max(len(preparedBytes), len(finalBytes))))
	if err != nil {
		return Estimate{}, err
	}

	imageDepth := components(filepath.Join(root, id, record.SkillBlobDirectory, "image"))
	return Estimate{
		root: root, recordBytes: recordBytes, tree: tree, control: controlTree,
		images: imageCount, imagePathWork: metadataPathWork(imageDepth),
	}, nil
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

func components(name string) int {
	return len(strings.FieldsFunc(filepath.ToSlash(filepath.Clean(name)), func(r rune) bool { return r == '/' }))
}

func metadataPathWork(depth int) int {
	// Fresh root/parent capture, exact name and metadata seals, and a bounded
	// payload read also charge root custody and path seals on a rooted walk.
	work, _ := commit.MaximumFileSnapshotWork(depth, 0)
	return (work.PathWork() + depth) * 8
}

func mutationWork(depth int, payloadBytes int64) observation {
	storage, _ := commit.MaximumFileCommitWork(depth, payloadBytes)
	return observation{paths: metadataPathWork(depth) + storage.PathWork(), entries: 1, bytes: payloadBytes}
}
