package publication

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/execute/filerepair"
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

type SelectedFilePublicationOptions struct {
	OperationAuthority *rootedpath.EntryAuthority
	Filesystem         mutationfs.Store
	Budget             *physicalwork.Budget
	Plans              []filerepair.Plan
}

func CaptureSelectedFile(ctx context.Context, paths Paths, journal journalrecord.SelectedFile, options SelectedFilePublicationOptions) (source journalinventory.ActiveJournal, resultErr error) {
	if ctx == nil || options.OperationAuthority == nil || options.Filesystem == nil || options.Budget == nil {
		return source, fmt.Errorf("selected file journal publication requires selected authority, filesystem and budget")
	}
	if err := AdmitSelectedFileRecovery(paths, journal, options.Plans); err != nil {
		return source, err
	}
	content, err := journal.Encode()
	if err != nil {
		return source, err
	}
	placements := journal.Placements()
	plans := make(map[string]filerepair.Plan, len(options.Plans))
	for _, plan := range options.Plans {
		plans[plan.Placement().HostPath] = plan
	}
	if len(plans) != len(placements) || len(options.Plans) != len(placements) {
		return source, fmt.Errorf("selected file capture requires the complete selected plan set")
	}
	groups := make(map[int][]journalrecord.SelectedFileBlob)
	for _, blob := range journal.Blobs() {
		groups[blob.Placement] = append(groups[blob.Placement], blob)
	}
	payloads := journal.Payloads()
	limits, err := selectedFileStageLimits(int64(len(content)), payloads)
	if err != nil {
		return source, err
	}
	work, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		return source, err
	}
	if err := options.Budget.AdmitTree(work); err != nil {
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
	prepared, err := storagecommit.PrepareRootedTreeWithLimits(ctx, capability, limits, func(writer mutationfs.RootedTreeWriter) error {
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
		if len(payloads) != 0 {
			payloadDir, err := mutationfs.NewTreeRelativePath(journalrecord.SkillBlobDirectory)
			if err != nil {
				return err
			}
			if err := writer.CreateDirectory(payloadDir, retirement.DirectoryMode); err != nil {
				return err
			}
		}
		for i, p := range placements {
			plan, ok := plans[p.HostPath]
			if !ok {
				return fmt.Errorf("selected file capture plan is missing its placement")
			}
			if err := plan.StageBlobs(ctx, p, groups[i], writer); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return source, err
	}
	defer func() { resultErr = errors.Join(resultErr, prepared.Abort(context.WithoutCancel(ctx))) }()
	outcome, err := prepared.CommitWithOutcome(ctx)
	if err != nil {
		return source, &NativeJournalPublicationError{directory: directory, outcome: outcome, cause: err}
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return source, fmt.Errorf("selected file journal publication has no complete visibility conclusion")
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptions)
	if err != nil {
		return source, err
	}
	active := inventory.Active()
	if active == nil || inventory.Decision().State() != retirement.StateActive || active.OperationDir() != directory || active.Identity().JournalAuthorityFingerprint() != journalrecord.Fingerprint(content) {
		return source, fmt.Errorf("published selected file journal cannot be requalified")
	}
	return active.VerifySelectedPayloads(ctx, options.Filesystem, options.Budget)
}

// Use the same inclusive structural and byte envelope retirement will admit.
// Count the record and single payload directory in addition to the actual images.
func selectedFileStageLimits(recordBytes int64, payloads []journalrecord.SelectedPayload) (mutationfs.TreeTraversalLimits, error) {
	return selectedwork.JournalTree(recordBytes, payloads)
}

// AdmitSelectedFileRecovery checks that this complete preview can be recovered and
// retired under the existing physical operation envelope. It does not write.
func AdmitSelectedFileRecovery(paths Paths, value journalrecord.SelectedFile, plans []filerepair.Plan) error {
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
