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
	"github.com/isty2e/daem/internal/effect/journal/selectedwork"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

func skillJournalTreeLimits(recordSize int, blobs []journalrecord.SkillBlob) (mutationfs.TreeTraversalLimits, error) {
	payloads := make([]journalrecord.SelectedPayload, len(blobs))
	for i, b := range blobs {
		payloads[i] = journalrecord.SelectedPayload{Name: b.Name, Size: b.State.Size, Digest: b.State.Digest}
	}
	return selectedwork.JournalTree(int64(recordSize), payloads)
}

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
	if err := admitSkillRecovery(paths, journal, options.Plans, func(plan skillrepair.Plan) (int, error) { return plan.QualifyRecoveryListingWork(ctx) }); err != nil {
		return source, err
	}
	content, err := journal.Encode()
	if err != nil {
		return source, err
	}
	inventoryOptions := journalinventory.Options{Filesystem: options.Filesystem, PhysicalPathBudget: options.Budget}
	if err := journalinventory.RequireClear(ctx, paths.RecoveryDir, inventoryOptions); err != nil {
		return source, err
	}
	directory, err := mutation.CanonicalDirectoryEntryPathBounded(filepath.Join(paths.RecoveryDir, journal.OperationID()), physicalwork.MaximumPhysicalPathDepth, options.Budget)
	if err != nil {
		return source, err
	}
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
	for _, b := range blobs {
		groups[b.Placement] = append(groups[b.Placement], b)
	}
	limits, err := skillJournalTreeLimits(len(content), blobs)
	if err != nil {
		return source, errors.Join(err, capability.Close())
	}
	work, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		return source, errors.Join(err, capability.Close())
	}
	if err := options.Budget.AdmitTree(work); err != nil {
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
	return active.VerifySelectedPayloads(ctx, options.Filesystem, options.Budget)
}

// AdmitSkillRecovery checks that this complete preview can be recovered and
// retired under the existing physical operation envelope. It does not write.
func AdmitSkillRecovery(paths Paths, value journalrecord.Skill, plans []skillrepair.Plan) error {
	return admitSkillRecovery(paths, value, plans, func(plan skillrepair.Plan) (int, error) { return plan.RecoveryListingWork(), nil })
}

func admitSkillRecovery(paths Paths, value journalrecord.Skill, plans []skillrepair.Plan, listing func(skillrepair.Plan) (int, error)) error {
	placements := value.Placements()
	if len(plans) != len(placements) {
		return fmt.Errorf("selected recovery admission requires its complete plan set")
	}
	witnesses := make(map[string]string, len(plans))
	listingWork := 0
	for _, plan := range plans {
		p := plan.Placement()
		fp, err := p.Fingerprint()
		if err != nil || plan.Fingerprint() == "" {
			return fmt.Errorf("selected recovery plan is not qualified")
		}
		witnesses[p.HostPath] = fp
		work, err := listing(plan)
		if err != nil {
			return err
		}
		listingWork += work
	}
	for _, p := range placements {
		fp, err := p.Fingerprint()
		if err != nil || witnesses[p.HostPath] != fp {
			return fmt.Errorf("selected recovery plan differs from its record")
		}
	}
	if err := selectedwork.ReserveInvocation(paths.RecoveryDir, value.OperationID(), value, listingWork, physicalwork.NewCaptureBudget(nil)); err != nil {
		return fmt.Errorf("selected changes do not fit a recoverable operation: %w", err)
	}
	return nil
}
