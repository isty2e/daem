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
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type SkillPublicationOptions struct {
	OperationAuthority *rootedpath.EntryAuthority
	Filesystem         mutationfs.Store
	Budget             *physicalwork.Budget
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
	work, err := workmeasure.NewArtifactWork(1, int64(len(content)))
	if err != nil {
		return source, errors.Join(err, capability.Close())
	}
	if err := options.Budget.AdmitTree(work); err != nil {
		return source, errors.Join(err, capability.Close())
	}
	preparation, err := options.Filesystem.PrepareRootedTree(ctx, capability, func(writer mutationfs.RootedTreeWriter) error {
		if err := writer.SetRootMode(retirement.DirectoryMode); err != nil {
			return err
		}
		name, err := mutationfs.NewTreeRelativePath(journalrecord.FileName)
		if err != nil {
			return err
		}
		return writer.WriteFile(name, journalrecord.Mode, bytes.NewReader(content))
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
	if err := validateNativeReleaseDirectory(ctx, options.OperationAuthority, active.PhysicalAuthority()); err != nil {
		return source, err
	}
	return *active, nil
}
