package recoveryoperation

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// ManagementReleaseRetirement reserves the existing active-journal retirement
// operation for a tree whose only permitted change is its retained phase name.
type ManagementReleaseRetirement struct {
	source   journalinventory.ActiveJournal
	prepared *RetirementContinuation
}

func PrepareManagementReleaseRetirement(ctx context.Context, source journalinventory.ActiveJournal, filesystem mutationfs.RootedStore, budget *physicalwork.Budget) (*ManagementReleaseRetirement, error) {
	if _, ok := source.Record().ManagementRelease(); !ok {
		return nil, fmt.Errorf("management release retirement requires its active journal purpose")
	}
	identity := source.Identity()
	record, err := retirement.NewRecord(identity.OperationID(), identity.JournalAuthorityFingerprint(), retirement.PhasePrepared)
	if err != nil {
		return nil, err
	}
	execution := retirementExecution{
		record: record, start: retirementStartActive, activePath: source.OperationDir(),
		activeAuthority: source.PhysicalAuthority(), journalFingerprint: identity.JournalAuthorityFingerprint(),
	}
	// Both phases have the same work: record, optional images and one witness
	// under the same private child directory. Preparation reserves a refresh,
	// the exact post-refresh checks, and cleanup before local or registry effects.
	prepared, err := prepareRetirement(ctx, execution, filepath.Dir(execution.activePath), physicalwork.MaximumPhysicalPathDepth, budget, filesystem, nil)
	if err != nil {
		return nil, err
	}
	prepared.journalDecoder = journalrecord.DecodeManagementReleaseSnapshot
	return &ManagementReleaseRetirement{source: source, prepared: prepared}, nil
}

// RetireSettled is called only after local and registry settlement. It
// requalifies the exact expected tree and retires both pieces of evidence
// together through the existing journal lifecycle.
func (retiring *ManagementReleaseRetirement) RetireSettled(ctx context.Context, phase fileset.CommitPointPhase) error {
	if ctx == nil || retiring == nil || retiring.prepared == nil {
		return fmt.Errorf("management release retirement is uninitialized")
	}
	prepared := retiring.prepared
	prepared.mu.Lock()
	defer prepared.mu.Unlock()
	if prepared.closed || prepared.consumed {
		return fmt.Errorf("management release retirement was already consumed")
	}
	expected, err := expectedManagementReleaseTree(retiring.source, phase)
	if err != nil {
		return err
	}
	current, err := observeRetirementDirectoryWithLimits(ctx, prepared.filesystem, prepared.bindings.active, prepared.evidence.activeLimits, newRetirementTreeSnapshotSink())
	if err != nil {
		return err
	}
	if !retiring.source.PhysicalAuthority().Matches(current.identity) || !expected.sameTree(current) {
		return fmt.Errorf("management release tree differs from its settled phase")
	}
	prepared.evidence.active = current
	prepared.consumed = true
	return executePreparedRetirement(ctx, prepared, nil)
}

func (retiring *ManagementReleaseRetirement) Close() error {
	if retiring == nil {
		return nil
	}
	return retiring.prepared.Close()
}

func expectedManagementReleaseTree(source journalinventory.ActiveJournal, phase fileset.CommitPointPhase) (retirementTreeEvidence, error) {
	var phaseName string
	switch phase {
	case fileset.CommitPointBefore:
		phaseName = journalrecord.ReleaseReadyName
	case fileset.CommitPointAfter:
		phaseName = journalrecord.ReleaseCommittedName
	default:
		return retirementTreeEvidence{}, fmt.Errorf("management release retirement requires a settled phase")
	}
	release, ok := source.Record().ManagementRelease()
	if !ok {
		return retirementTreeEvidence{}, fmt.Errorf("management release retirement requires its active journal record")
	}
	recordPath, err := mutationfs.NewTreeRelativePath(journalrecord.FileName)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	local, err := mutationfs.NewTreeRelativePath(journalrecord.ReleasePhaseDirectory)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	witnessPath, err := mutationfs.NewTreeRelativePath(journalrecord.ReleasePhaseDirectory, phaseName)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	sink := newRetirementTreeSnapshotSink()
	if err := sink.VisitRoot(retirement.DirectoryMode); err != nil {
		return retirementTreeEvidence{}, err
	}
	content := release.Encode()
	if err := sink.VisitRegularFile(recordPath, source.RecordMode(), int64(len(content)), bytes.NewReader(content)); err != nil {
		return retirementTreeEvidence{}, err
	}
	if err := sink.VisitDirectory(local, retirement.DirectoryMode); err != nil {
		return retirementTreeEvidence{}, err
	}
	witness := release.Witness()
	if err := sink.VisitRegularFile(witnessPath, journalrecord.Mode, int64(len(witness)), bytes.NewReader(witness)); err != nil {
		return retirementTreeEvidence{}, err
	}
	for _, image := range release.StateImages() {
		path, err := mutationfs.NewTreeRelativePath(image.Name)
		if err != nil {
			return retirementTreeEvidence{}, err
		}
		if err := sink.VisitRegularFile(path, journalrecord.Mode, image.Size, bytes.NewReader(source.StateImage(image.Name))); err != nil {
			return retirementTreeEvidence{}, err
		}
	}
	return sink.evidence(source.PhysicalAuthority().Identity())
}
