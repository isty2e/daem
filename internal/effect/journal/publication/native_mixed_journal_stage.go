package publication

import (
	"context"
	"errors"
	"fmt"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"

	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/filesystem/artifactstage"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
)

// ordinaryCaptureSource couples the ordinary builder's record to its private
// backup tree. Its lifetime belongs to stageMixedDocumentJournal, not publication.
type ordinaryCaptureSource struct {
	record       journalrecord.OrdinaryEvidence
	view         access.View
	identity     artifact.ExactIdentity
	work         workmeasure.ArtifactWork
	filesystem   mutationfs.RootedReader
	capabilities journalnamespace.CapabilityResolver
}

type nativeMixedStageOptions struct {
	StageOptions
	expected   []journalnamespace.DocumentNamespace
	roots      journalnamespace.Roots
	protection journalnamespace.ReservationSelectors
}

// stageMixedDocumentJournal populates one unpublished tree. Capture options must
// contain only ordinary work; the containing operation still owns live authority.
func stageMixedDocumentJournal(journal journalrecord.Native, ctx context.Context, paths Paths, capture CaptureOptions, comparisons []journaldocument.Comparison, writer mutationfs.RootedTreeWriter, options nativeMixedStageOptions) (fingerprint string, resultErr error) {
	if ctx == nil || writer == nil || options.Budget == nil || options.StateCodec == nil || capture.Filesystem == nil || capture.Resolver == nil {
		return "", fmt.Errorf("mixed journal staging requires context, private writer, codec, shared budget and ordinary capture adapters")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	basis, err := journal.OrdinaryCaptureBasis()
	if err != nil {
		return "", err
	}

	directory, err := createPrivateBuildTree("daem-journal-ordinary-", options.Budget)
	if err != nil {
		return "", fmt.Errorf("create ordinary recovery backup source: %w", err)
	}
	defer func() {
		if cleanupErr := removePrivateBuildTree(directory); cleanupErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove ordinary recovery backup source: %w", cleanupErr))
		}
		resultErr = errors.Join(resultErr, ctx.Err())
		if resultErr != nil {
			fingerprint = ""
		}
	}()

	ordinary, err := captureOrdinarySource(ctx, paths, directory, basis, capture, options.Budget)
	if err != nil {
		return "", err
	}
	return stageWithOrdinarySource(journal, ctx, ordinary, comparisons, writer, options)
}

func captureOrdinarySource(ctx context.Context, paths Paths, directory string, basis journalrecord.OrdinaryCaptureBasis, capture CaptureOptions, budget *physicalwork.Budget) (ordinaryCaptureSource, error) {
	if budget == nil {
		return ordinaryCaptureSource{}, fmt.Errorf("native ordinary capture requires the containing allocation")
	}
	if err := basis.Validate(); err != nil {
		return ordinaryCaptureSource{}, err
	}
	record, err := buildOrdinaryCaptureMaterial(ctx, paths, directory, basis.OperationID(), basis.CreatedAt(), basis.Before(), basis.After(), capture, &ordinaryCaptureWork{budget: budget})
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	view, err := access.OpenView(directory)
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	if budget.RemainingEntries() == 0 {
		return ordinaryCaptureSource{}, fmt.Errorf("ordinary source hashing requires an overflow entry allowance")
	}
	maximum, err := workmeasure.NewArtifactWork(budget.RemainingEntries()-1, budget.RemainingBytes())
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	traversal, structure, err := ordinarySourceLimits(maximum)
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	hash, measured, hashErr := view.HashDirectoryWithLimits(ctx, traversal, structure)
	work, err := workmeasure.NewArtifactWork(measured.DescendantEntries(), measured.RegularFileBytes())
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	if hashErr != nil {
		return ordinaryCaptureSource{}, errors.Join(hashErr, budget.AdmitTree(budget.RemainingTreeWork()))
	}
	if err := budget.AdmitTree(work); err != nil {
		return ordinaryCaptureSource{}, err
	}
	identity, err := artifact.NewExactIdentity("recovery:ordinary-build", artifact.ResolvedRef(basis.OperationID()), artifact.ArtifactKindDirectory, hash)
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	// Revalidation before copying ties these per-backup observations to the same
	// whole-tree identity, including changes between hashing and observation.
	entries, err := record.RecordedEntries()
	if err != nil {
		return ordinaryCaptureSource{}, err
	}
	if err := validateOrdinaryCaptureBackups(ctx, directory, view, entries, capture.Filesystem, budget); err != nil {
		return ordinaryCaptureSource{}, err
	}
	return ordinaryCaptureSource{record: record, view: view, identity: identity, work: work, filesystem: capture.Filesystem, capabilities: capture.RootedCapability}, nil
}

func stageWithOrdinarySource(journal journalrecord.Native, ctx context.Context, ordinary ordinaryCaptureSource, comparisons []journaldocument.Comparison, writer mutationfs.RootedTreeWriter, options nativeMixedStageOptions) (string, error) {
	journal, err := journal.WithOrdinaryEvidence(ordinary.record)
	if err != nil {
		return "", err
	}
	if _, err := journalqualification.LoadNamespaces(journal, ctx, journalqualification.ReadOptions{Protection: options.protection, Rules: journalqualification.ForwardRuleExpectations(options.expected), Filesystem: ordinary.filesystem, Budget: options.Budget, OrdinaryCapabilities: ordinary.capabilities}, options.roots); err != nil {
		return "", err
	}
	// Each traversal may enumerate one overflow entry when refusing source growth.
	allowance, err := workmeasure.NewArtifactWork(ordinary.work.Entries()+1, ordinary.work.Bytes())
	if err != nil {
		return "", err
	}
	work, err := workmeasure.NewArtifactWork(2*allowance.Entries(), 2*allowance.Bytes())
	if err != nil {
		return "", err
	}
	prepared, err := PrepareJournal(journal, ctx, comparisons, options.StageOptions, work)
	if err != nil {
		return "", err
	}
	traversal, structure, err := ordinarySourceLimits(ordinary.work)
	if err != nil {
		return "", err
	}
	_, measureErr := ordinary.view.MeasureVerifiedDirectory(ctx, ordinary.identity, traversal, structure)
	measuredWork := ordinary.work
	if measureErr != nil {
		measuredWork = allowance
	}
	if err := errors.Join(measureErr, options.Budget.AdmitTree(measuredWork), ctx.Err()); err != nil {
		return "", err
	}
	sink, err := artifactstage.New(writer)
	if err != nil {
		return "", err
	}
	copyErr := ordinary.view.CopyVerifiedWithLimits(ctx, ordinary.identity, sink, traversal, structure)
	copiedWork := ordinary.work
	if copyErr != nil {
		copiedWork = allowance
	}
	if err := errors.Join(copyErr, options.Budget.AdmitTree(copiedWork), ctx.Err()); err != nil {
		return "", err
	}
	return prepared.Stage(ctx, writer)
}

func ordinarySourceLimits(work workmeasure.ArtifactWork) (access.TraversalLimit, access.TreeStructureLimit, error) {
	traversal, err := access.NewTraversalLimit(uint64(work.Entries())+1, work.Bytes())
	if err != nil {
		return access.TraversalLimit{}, access.TreeStructureLimit{}, err
	}
	// files/ and the backup root wrap each independently bounded host tree.
	structure, err := access.NewTreeStructureLimit(work.Entries(), recovery.MaximumArtifactTreeDepth+2)
	return traversal, structure, err
}
