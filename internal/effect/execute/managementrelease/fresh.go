package managementrelease

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

type FreshRelease struct {
	Record       journalrecord.ManagementRelease
	Paths        Paths
	JournalEntry *rootedpath.EntryAuthority
	Images       map[string][]byte
}

// Progress preserves the storage evidence for each publication separately.
// A complete witness chooses the recovery direction, not registry settlement.
type Progress struct {
	Journal mutationfs.CommitOutcome
	State   mutationfs.CommitOutcome
	Witness mutationfs.CommitOutcome
	phase   releasePhase
}

type releasePhase uint8

const (
	publishing releasePhase = iota + 1
	settled
	retired
)

// Attempted reports that journal publication reached the storage adapter.
func (progress Progress) Attempted() bool { return progress.phase != 0 }

// Settled reports confirmation of the witness, State and selected registries.
func (progress Progress) Settled() bool { return progress.phase >= settled }

// Retired reports that the settled journal was successfully retired.
func (progress Progress) Retired() bool { return progress.phase == retired }

// ExecuteFresh qualifies the proposed release before publishing its journal.
// The caller retains the selected workspace, control and registry leases.
func ExecuteFresh(ctx context.Context, request FreshRelease, options Options) (Progress, error) {
	var progress Progress
	if request.JournalEntry == nil {
		return progress, fmt.Errorf("management release requires selected journal entry authority")
	}
	planned, err := selectOperation(ctx, request.Record, request.Paths, options.inspection())
	if err != nil {
		return progress, err
	}
	if _, bound := planned.release.StateStorage(); !bound {
		return progress, fmt.Errorf("new management releases require State storage authority")
	}
	original, err := planned.qualifyFresh(ctx)
	if err != nil {
		return progress, err
	}
	if err := original.close(); err != nil {
		return progress, err
	}

	source, err := captureManagementRelease(ctx, filepath.Dir(planned.directory), planned.release, request.Images, request.JournalEntry, options.Filesystem, options.Work, &progress)
	if err != nil {
		return progress, err
	}
	committed := recoveryoperation.ManagementReleaseInspection{Phase: fileset.CommitPointAfter}
	err = completeRelease(ctx, source, committed, request.Paths, options, &progress)
	return progress, err
}

// Require the approved original both before publication and under the ready
// journal. Only recovery can recreate an entry that has since disappeared.
func (operation *operation) qualifyFresh(ctx context.Context) (*observedState, error) {
	if operation.retiring {
		return nil, fmt.Errorf("a retiring management release cannot start a local change")
	}
	if err := fileset.ObserveClearFenceAt(ctx, operation.stateDir, physicalwork.MaximumPhysicalPathDepth, operation.options.Work); err != nil {
		return nil, err
	}
	control := operation.release.Controls()[0]
	if control.AfterSHA256 != "" {
		if err := operation.requireStateWritable(ctx); err != nil {
			return nil, err
		}
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return nil, err
	}
	if err := errors.Join(stores.requireBefore(ctx), stores.close()); err != nil {
		return nil, err
	}

	state, err := operation.observeState(ctx)
	if err != nil {
		return nil, err
	}
	if state.digest != control.BeforeSHA256 || state.mode.Perm() != control.BeforeMode {
		return nil, errors.Join(mutation.StaleSnapshotError{}, state.close())
	}
	return state, nil
}

func (operation *operation) commitState(ctx context.Context, filesystem mutationfs.RootedEntryCommitter, progress *Progress) (resultErr error) {
	state, err := operation.qualifyFresh(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, state.close()) }()
	if err := operation.confirmReleaseWitness(ctx, fileset.CommitPointBefore); err != nil {
		return err
	}

	image := operation.release.RequiredStateImage(true)
	if image.Name == journalrecord.StateAfterName {
		progress.State, err = state.replace(ctx, filesystem, operation.source.StateImage(image.Name))
		if err != nil {
			return err
		}
		if err := operation.confirmState(ctx, fileset.CommitPointAfter); err != nil {
			return err
		}
	} else if err := state.confirm(ctx); err != nil {
		return err
	}
	progress.Witness, err = operation.rename.CommitWitness(ctx, operation.stateDir, filesystem)
	return err
}
