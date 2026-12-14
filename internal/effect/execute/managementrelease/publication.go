package managementrelease

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/effect/fileset"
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
func captureManagementRelease(ctx context.Context, recoveryDir string, release journalrecord.ManagementRelease, images map[string][]byte, entry *rootedpath.EntryAuthority, filesystem mutationfs.Store, work *physicalwork.Budget, progress *Progress) (active journalinventory.ActiveJournal, resultErr error) {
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
	if storage, ok := release.StateStorage(); ok {
		err := work.CheckPhysicalCapacity(func(probe *physicalwork.Budget) error {
			return reserveReleaseTree(probe, recoveryDir, storage, cost, int64(len(content)))
		})
		if err != nil {
			return journalinventory.ActiveJournal{}, fmt.Errorf("management release needs capacity through retirement: %w", err)
		}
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
	progress.Journal = outcome
	progress.phase = publishing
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

// Project the remaining journal and State work before publishing anything.
// Live reads still spend the original allocation. Retirement transfers its
// own reservation once the published tree can be inspected.
func reserveReleaseTree(work *physicalwork.Budget, recoveryDir string, storage journalrecord.StateStorage, tree workmeasure.ArtifactWork, recordBytes int64) error {
	// Publication readback, executor open, ready check and both settlement checks.
	for range 5 {
		if err := work.AdmitTree(tree); err != nil {
			return err
		}
	}
	// Recheck the original, then confirm the result at commit, before
	// registry changes and before retirement. Retention has only one image.
	if err := work.AdmitPhysicalWork(0, 4*2, storage.BeforeBytes+3*max(storage.BeforeBytes, storage.AfterBytes)); err != nil {
		return err
	}
	census, err := fileset.MaximumFenceCensusWork(storage.Parent.PhysicalRoot(), physicalwork.MaximumPhysicalPathDepth)
	if err != nil {
		return err
	}
	// Fresh qualification, three witness checks and both sides of the move.
	for range 6 {
		if err := work.AdmitPhysicalWork(census.PathComponents, census.Entries, census.Bytes); err != nil {
			return err
		}
	}

	if err := work.AdmitRetirementDirectoryObservation(tree); err != nil {
		return err
	}
	envelope, err := workmeasure.NewArtifactWork(tree.Entries(), tree.Bytes()-recordBytes+journalrecord.MaximumBytes)
	if err != nil {
		return err
	}
	parentWork := 2 * strings.Count(filepath.ToSlash(filepath.Clean(recoveryDir)), "/")
	if err := work.ReserveActiveRetirementTree(envelope, journalrecord.MaximumBytes, parentWork); err != nil {
		return err
	}

	// The private retirement control changes from prepared to finalizing.
	control, err := workmeasure.NewArtifactWork(1, retirement.MaximumRecordBytes)
	if err != nil {
		return err
	}
	if err := work.ReserveRetirementArtifactWork(control); err != nil {
		return err
	}
	if err := work.ReserveRetirementDirectoryPasses(control, 2); err != nil {
		return err
	}
	if err := work.ReserveRetirementRootedCleanup(control, parentWork); err != nil {
		return err
	}
	return work.AdmitPhysicalWork(0, 0, 2*control.Bytes())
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
