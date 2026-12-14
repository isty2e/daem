package managementrelease

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

// captureManagementRelease publishes an immutable record and its ready
// witness in one private tree. The caller holds the recovery-root lease.
func captureManagementRelease(ctx context.Context, recoveryDir string, release journalrecord.ManagementRelease, images map[string][]byte, entry *rootedpath.EntryAuthority, filesystem mutationfs.Store, work *physicalwork.Budget) (active journalinventory.ActiveJournal, resultErr error) {
	if ctx == nil || entry == nil || filesystem == nil || work == nil {
		return journalinventory.ActiveJournal{}, fmt.Errorf("management release requires selected journal authority and work allocation")
	}
	if err := release.ValidateEncoding(ctx); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	if err := work.RequireCapturePending(); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	options := journalinventory.ManagementReleaseOptions(filesystem, work)
	if err := journalinventory.RequireClear(ctx, recoveryDir, options); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	directory, err := mutation.CanonicalDirectoryEntryPathBounded(filepath.Join(recoveryDir, release.OperationID()), physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	content, witness := release.Encode(), release.Witness()
	members := release.StateImages()
	if len(members) != len(images) {
		return journalinventory.ActiveJournal{}, fmt.Errorf("management release has a different State image set")
	}
	size := int64(len(content) + len(witness))
	for _, image := range members {
		if err := image.Verify(images[image.Name]); err != nil {
			return journalinventory.ActiveJournal{}, err
		}
		size += image.Size
	}
	cost, err := workmeasure.NewArtifactWork(3+len(members), size)
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	if err := work.AdmitTree(cost); err != nil {
		return journalinventory.ActiveJournal{}, err
	}

	capability, err := entry.Acquire()
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	if err := journalqualification.RequireOperationDestination(capability, directory); err != nil {
		return journalinventory.ActiveJournal{}, errors.Join(err, capability.Close())
	}
	prepared, err := filesystem.PrepareRootedTree(ctx, capability, func(writer mutationfs.RootedTreeWriter) error {
		return stageManagementRelease(writer, content, witness, members, images)
	})
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	outcome, commitErr := prepared.CommitWithOutcome(ctx)
	defer func() {
		resultErr = errors.Join(resultErr, prepared.Abort(context.WithoutCancel(ctx)), ctx.Err())
		if resultErr != nil {
			active = journalinventory.ActiveJournal{}
			resultErr = journalpublication.NewPublicationError(directory, outcome, resultErr)
		}
	}()
	if commitErr != nil {
		return journalinventory.ActiveJournal{}, commitErr
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return journalinventory.ActiveJournal{}, fmt.Errorf("management release journal was not durably published")
	}

	observed, err := journalinventory.LoadRoot(ctx, recoveryDir, options)
	if err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	source := observed.Active()
	if observed.Decision().State() != retirement.StateActive || source == nil || source.OperationDir() != directory ||
		source.Identity().OperationID() != release.OperationID() || source.Identity().JournalAuthorityFingerprint() != journalrecord.Fingerprint(content) {
		return journalinventory.ActiveJournal{}, fmt.Errorf("published management release did not reload as the selected operation")
	}
	if err := journalinventory.ValidateActiveJournalAuthority(ctx, filesystem, entry, source.PhysicalAuthority()); err != nil {
		return journalinventory.ActiveJournal{}, err
	}
	return *source, nil
}

func stageManagementRelease(writer mutationfs.RootedTreeWriter, content, witness []byte, members []journalrecord.StateImage, images map[string][]byte) error {
	if err := writer.SetRootMode(retirement.DirectoryMode); err != nil {
		return err
	}
	recordPath, err := mutationfs.NewTreeRelativePath(journalrecord.FileName)
	if err != nil {
		return err
	}
	if err := writer.WriteFile(recordPath, journalrecord.Mode, bytes.NewReader(content)); err != nil {
		return err
	}
	phaseDir, err := mutationfs.NewTreeRelativePath(journalrecord.ReleasePhaseDirectory)
	if err != nil {
		return err
	}
	if err := writer.CreateDirectory(phaseDir, retirement.DirectoryMode); err != nil {
		return err
	}
	ready, err := mutationfs.NewTreeRelativePath(journalrecord.ReleasePhaseDirectory, journalrecord.ReleaseReadyName)
	if err != nil {
		return err
	}
	if err := writer.WriteFile(ready, journalrecord.Mode, bytes.NewReader(witness)); err != nil {
		return err
	}
	for _, image := range members {
		path, err := mutationfs.NewTreeRelativePath(image.Name)
		if err != nil {
			return err
		}
		if err := writer.WriteFile(path, journalrecord.Mode, bytes.NewReader(images[image.Name])); err != nil {
			return err
		}
	}
	return nil
}
