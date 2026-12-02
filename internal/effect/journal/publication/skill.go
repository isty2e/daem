package publication

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/execute/skillrepair"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type SkillPublicationOptions struct {
	OperationAuthority *rootedpath.EntryAuthority
	Filesystem         mutationfs.Store
	Budget             *physicalwork.Budget
	Plans              []skillrepair.Plan
}

// CaptureSkill publishes one complete selected member record before any member
// effect. The caller supplies the already selected journal entry authority.
func CaptureSkill(ctx context.Context, paths Paths, journal journalrecord.Skill, options SkillPublicationOptions) (source journalinventory.ActiveJournal, resultErr error) {
	if ctx == nil || options.OperationAuthority == nil || options.Filesystem == nil || options.Budget == nil {
		return source, fmt.Errorf("skill journal publication requires selected authority, filesystem and budget")
	}
	content, err := journal.Encode()
	if err != nil {
		return source, err
	}
	inventoryOptions := journalinventory.Options{Filesystem: options.Filesystem, PhysicalPathBudget: options.Budget}
	if err := journalinventory.RequireClear(ctx, paths.RecoveryDir, inventoryOptions); err != nil {
		return source, err
	}
	directory := filepath.Join(paths.RecoveryDir, journal.OperationID())
	capability, err := options.OperationAuthority.Acquire()
	if err != nil {
		return source, err
	}
	if err := journalqualification.RequireOperationDestination(capability, directory); err != nil {
		return source, errors.Join(err, capability.Close())
	}
	placements := journal.Placements()
	plans := make(map[string]skillrepair.Plan, len(options.Plans))
	for _, p := range options.Plans {
		plans[p.Placement().HostPath] = p
	}
	if len(plans) != len(placements) {
		return source, errors.Join(fmt.Errorf("skill capture requires the complete selected plan set"), capability.Close())
	}
	blobs := journal.Blobs()
	groups := make(map[int][]journalrecord.SkillBlob)
	entries, total := 1, int64(len(content))
	if len(blobs) > 0 {
		entries++
	}
	for _, b := range blobs {
		entries++
		total += b.State.Size
		groups[b.Placement] = append(groups[b.Placement], b)
	}
	work, err := workmeasure.NewArtifactWork(entries, total)
	if err != nil {
		return source, errors.Join(err, capability.Close())
	}
	if err := options.Budget.AdmitTree(work); err != nil {
		return source, errors.Join(err, capability.Close())
	}
	limits, err := mutationfs.NewTreeTraversalLimits(entries, 1, total)
	if err != nil {
		return source, errors.Join(err, capability.Close())
	}
	preparation, err := storagecommit.PrepareRootedTreeWithLimits(ctx, capability, limits, func(writer mutationfs.RootedTreeWriter) error {
		if err := writer.SetRootMode(retirement.DirectoryMode); err != nil {
			return err
		}
		name, err := mutationfs.NewTreeRelativePath(journalrecord.FileName)
		if err != nil {
			return err
		}
		if err := writer.WriteFile(name, journalrecord.Mode, bytes.NewReader(content)); err != nil {
			return err
		}
		if len(blobs) > 0 {
			members, err := mutationfs.NewTreeRelativePath(journalrecord.SkillBlobDirectory)
			if err != nil {
				return err
			}
			if err := writer.CreateDirectory(members, retirement.DirectoryMode); err != nil {
				return err
			}
		}
		for i, placement := range placements {
			p, ok := plans[placement.HostPath]
			if !ok {
				return fmt.Errorf("selected skill plan is missing")
			}
			if err := p.StageBlobs(ctx, placement, groups[i], writer); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return source, err
	}
	defer func() { resultErr = errors.Join(resultErr, preparation.Abort(context.WithoutCancel(ctx))) }()
	outcome, err := preparation.CommitWithOutcome(ctx)
	if err != nil {
		return source, &NativeJournalPublicationError{directory: directory, outcome: outcome, cause: err}
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return source, fmt.Errorf("skill journal publication has no complete visibility conclusion")
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptions)
	if err != nil {
		return source, err
	}
	active := inventory.Active()
	if active == nil || inventory.Decision().State() != retirement.StateActive || active.OperationDir() != directory || active.Identity().JournalAuthorityFingerprint() != journalrecord.Fingerprint(content) {
		return source, fmt.Errorf("published skill journal cannot be requalified")
	}
	images, err := journalinventory.OpenSkillBlobs(ctx, *active, options.Filesystem, options.Budget)
	if err != nil {
		return source, err
	}
	if err := errors.Join(images.Verify(ctx, journal), images.Close()); err != nil {
		return source, err
	}
	return *active, nil
}
