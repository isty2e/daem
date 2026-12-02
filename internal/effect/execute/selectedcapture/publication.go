package selectedcapture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/journal/qualification"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/journal/selectedwork"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type selectedRecord interface {
	record.SelectedPayloadRecord
	OperationID() string
}

type stageSelectedImages func(open func(string) (io.WriteCloser, error)) error

func (o Options) publish(ctx context.Context, journal selectedRecord, estimate selectedwork.Estimate, stage stageSelectedImages) (active inventory.ActiveJournal, resultErr error) {
	if err := estimate.ReserveInvocation(physicalwork.NewCaptureBudget(nil)); err != nil {
		return active, fmt.Errorf("selected changes do not fit a recoverable operation: %w", err)
	}
	content, err := journal.Encode()
	if err != nil {
		return active, err
	}
	payloads := journal.Payloads()
	limits, err := selectedwork.JournalTree(int64(len(content)), payloads)
	if err != nil {
		return active, err
	}
	work, err := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	if err != nil {
		return active, err
	}
	if err := o.Budget.AdmitTree(work); err != nil {
		return active, err
	}

	reader := inventory.Options{Filesystem: o.Filesystem, PhysicalPathBudget: o.Budget}
	if err := inventory.RequireClear(ctx, o.RecoveryDir, reader); err != nil {
		return active, err
	}
	directory, err := mutation.CanonicalDirectoryEntryPathBounded(filepath.Join(o.RecoveryDir, journal.OperationID()), physicalwork.MaximumPhysicalPathDepth, o.Budget)
	if err != nil {
		return active, err
	}
	entry, err := o.OperationAuthority.Acquire()
	if err != nil {
		return active, err
	}
	if err := qualification.RequireOperationDestination(entry, directory); err != nil {
		return active, errors.Join(err, entry.Close())
	}
	prepared, err := commit.PrepareRootedTreeWithLimits(ctx, entry, limits, func(writer mutationfs.RootedTreeWriter) error {
		return writeSelectedTree(writer, content, payloads, stage)
	})
	if err != nil {
		return active, err
	}

	outcome, object, err := prepared.CommitWithPublishedIdentity(ctx)
	defer func() {
		resultErr = errors.Join(resultErr, prepared.Abort(context.WithoutCancel(ctx)), ctx.Err())
		if resultErr != nil {
			active = inventory.ActiveJournal{}
			resultErr = publication.NewPublicationError(directory, outcome, resultErr)
		}
	}()
	if err != nil {
		return active, err
	}
	if outcome.State() != mutationfs.CommitOutcomeComplete {
		return active, fmt.Errorf("storage did not confirm complete journal publication")
	}

	candidate, err := inventory.ReopenPublished(ctx, directory, record.Fingerprint(content), object, reader)
	if err != nil {
		return active, err
	}
	return candidate.VerifySelectedPayloads(ctx, o.Filesystem, o.Budget)
}

func writeSelectedTree(writer mutationfs.RootedTreeWriter, content []byte, payloads []record.SelectedPayload, stage stageSelectedImages) error {
	if err := writer.SetRootMode(retirement.DirectoryMode); err != nil {
		return err
	}
	name, err := mutationfs.NewTreeRelativePath(record.FileName)
	if err != nil {
		return err
	}
	if err := writer.WriteFile(name, record.Mode, bytes.NewReader(content)); err != nil {
		return err
	}
	if len(payloads) != 0 {
		dir, err := mutationfs.NewTreeRelativePath(record.SkillBlobDirectory)
		if err != nil {
			return err
		}
		if err := writer.CreateDirectory(dir, retirement.DirectoryMode); err != nil {
			return err
		}
	}
	return stageImages(writer, payloads, stage)
}
