package managementrelease

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

type FreshRelease struct {
	Record       journalrecord.ManagementRelease
	Paths        Paths
	JournalEntry *rootedpath.EntryAuthority
	Controls     []fileset.FileTarget
}

// ExecuteFresh qualifies the proposed release before publishing its journal.
// The caller retains the selected workspace, control and registry leases.
func ExecuteFresh(ctx context.Context, request FreshRelease, options Options) error {
	if request.JournalEntry == nil {
		return fmt.Errorf("management release requires selected journal entry authority")
	}
	planned, err := selectOperation(ctx, request.Record, request.Paths, options.inspection())
	if err != nil {
		return err
	}
	if _, bound := planned.release.StateStorage(); bound {
		return fmt.Errorf("a State image release cannot use file-set publication")
	}
	if err := planned.qualifyFresh(ctx, request.Controls); err != nil {
		return err
	}
	source, err := captureManagementRelease(ctx, filepath.Dir(planned.directory), planned.release, nil, request.JournalEntry, options.Filesystem, options.Work)
	if err != nil {
		return err
	}
	committed := recoveryoperation.ManagementReleaseInspection{Phase: fileset.CommitPointAfter}
	return completeRelease(ctx, source, committed, request.Paths, options, func(operation *operation) error {
		return operation.commitLocal(ctx, request.Controls)
	})
}

func (operation *operation) qualifyFresh(ctx context.Context, files []fileset.FileTarget) (resultErr error) {
	controls, err := operation.qualifyControls(ctx)
	if err != nil {
		return err
	}
	if err := fileset.QualifyFreshControls(ctx, operation.stateDir, files, controls.targets(), operation.options.Work); err != nil {
		return err
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	return stores.requireBefore(ctx)
}
