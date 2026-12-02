package publication

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type SelectedContributionPublicationOptions struct {
	OperationAuthority *rootedpath.EntryAuthority
	Filesystem         mutationfs.Store
	Budget             *physicalwork.Budget
}

// CaptureSelectedContribution makes the v28 compensation record visible
// before the caller publishes any selected document changes.
func CaptureSelectedContribution(ctx context.Context, paths Paths, record journalrecord.SelectedContribution, options SelectedContributionPublicationOptions) (_ journalinventory.ActiveJournal, resultErr error) {
	if ctx == nil || options.OperationAuthority == nil || options.Filesystem == nil || options.Budget == nil {
		return journalinventory.ActiveJournal{}, fmt.Errorf("selected contribution publication requires rooted journal authority")
	}
	data, err := record.Encode()
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	inventoryOptions := journalinventory.Options{Filesystem: options.Filesystem, PhysicalPathBudget: options.Budget, Decoder: journalrecord.DecodeSelectedContributionSnapshot}
	if err := journalinventory.RequireClear(ctx, paths.RecoveryDir, inventoryOptions); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	work, err := workmeasure.NewArtifactWork(1, int64(len(data)))
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	if err := options.Budget.AdmitTree(work); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	limits, err := mutationfs.NewTreeTraversalLimits(1, 1, int64(len(data)))
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	directory, err := mutation.CanonicalDirectoryEntryPathBounded(filepath.Join(paths.RecoveryDir, record.OperationID()), physicalwork.MaximumPhysicalPathDepth, options.Budget)
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	capability, err := options.OperationAuthority.Acquire()
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}

	if err := journalqualification.RequireOperationDestination(capability, directory); err != nil {
		return journalinventory.ActiveJournal{}, errors.Join(err, capability.Close())
	}
	prepared, err := storagecommit.PrepareRootedTreeWithLimits(ctx, capability, limits, func(writer mutationfs.RootedTreeWriter) error {
		if err := writer.SetRootMode(retirement.DirectoryMode); err != nil {
			return err
		}
		name, err := mutationfs.NewTreeRelativePath(journalrecord.FileName)
		if err != nil {
			return err
		}
		return writer.WriteFile(name, journalrecord.Mode, bytes.NewReader(data))
	})
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, prepared.Abort(context.WithoutCancel(ctx))) }()
	outcome, err := prepared.CommitWithOutcome(ctx)
	if err != nil {
		return journalinventory.ActiveJournal{}, &NativeJournalPublicationError{directory: directory, outcome: outcome, cause: err}
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return journalinventory.ActiveJournal{}, fmt.Errorf("selected journal publication has no complete visibility conclusion")
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptions)
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	active := inventory.Active()
	if active == nil || inventory.Decision().State() != retirement.StateActive || active.OperationDir() != directory || active.Identity().JournalAuthorityFingerprint() != journalrecord.Fingerprint(data) {
		return journalinventory.ActiveJournal{}, fmt.Errorf("selected contribution journal could not be requalified")
	}
	return *active, nil
}
