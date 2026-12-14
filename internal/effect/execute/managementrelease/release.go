// Package managementrelease settles metadata-only management releases.
package managementrelease

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// Paths are independently selected under the containing workspace and global
// registry leases. Recorded namespaces are compared to these entries, never
// interpreted as filesystem paths.
type Paths struct {
	State           string
	Manifest        string
	DefaultLock     string
	RecoveryDir     string
	OutputRegistry  string
	CarrierRegistry string
}

type Options struct {
	Filesystem mutationfs.Store
	Work       *physicalwork.Budget
	// RequireControlsWritable checks pending protection for the selected
	// control namespaces. It is called only if local files may be touched.
	RequireControlsWritable func(context.Context, []pathauthority.Exact) error
}

// InspectionOptions supplies only the observation dependencies shared by
// preview and execution. The protection check must not modify the registry.
type InspectionOptions struct {
	Filesystem              mutationfs.Reader
	Work                    *physicalwork.Budget
	RequireControlsWritable func(context.Context, []pathauthority.Exact) error
}

func (options Options) inspection() InspectionOptions {
	return InspectionOptions{
		Filesystem: options.Filesystem, Work: options.Work,
		RequireControlsWritable: options.RequireControlsWritable,
	}
}

func (operation *operation) commitLocal(ctx context.Context, files []fileset.FileTarget) (resultErr error) {
	if operation.retiring {
		return fmt.Errorf("a retiring management release cannot start a local transaction")
	}
	controls, err := operation.qualifyControls(ctx)
	if err != nil {
		return err
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	if err := stores.requireBefore(ctx); err != nil {
		return err
	}
	return operation.rename.Commit(ctx, fileset.FileSetInput{StateDir: operation.stateDir, Targets: files}, controls.targets())
}

// settle resolves only the local direction selected by the containing plan.
func (operation *operation) settle(ctx context.Context, approved recoveryoperation.ManagementReleaseInspection) (phase fileset.CommitPointPhase, resultErr error) {
	defer func() {
		resultErr = errors.Join(resultErr, ctx.Err())
		if resultErr != nil {
			phase = ""
		}
	}()
	if operation.retiring != approved.Retiring || (approved.Phase != fileset.CommitPointBefore && approved.Phase != fileset.CommitPointAfter) {
		return "", mutation.StaleSnapshotError{}
	}
	if operation.retiring {
		phase, err := operation.verifyTerminal(ctx)
		if err == nil && phase != approved.Phase {
			return "", mutation.StaleSnapshotError{}
		}
		return phase, err
	}

	cleanup := approved.Cleanup.Phase() != ""
	var controls qualifiedControls
	var pending bool
	if cleanup {
		if approved.Cleanup.Phase() != approved.Phase {
			return "", mutation.StaleSnapshotError{}
		}
		if err := operation.requireSettledState(ctx, approved.Phase); err != nil {
			return "", err
		}
	} else {
		var err error
		controls, pending, err = operation.pendingLocalRecovery(ctx)
		if err != nil {
			return "", err
		}
	}
	if pending != (approved.Disposition != "") || !slices.Equal(controls, approved.Controls) {
		return "", mutation.StaleSnapshotError{}
	}

	stores, err := operation.bindRegistries()
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	if pending || cleanup {
		// Registry effects cannot precede completion of the local file set.
		if err := stores.requireBefore(ctx); err != nil {
			return "", err
		}
	}

	switch {
	case cleanup:
		phase, err = operation.rename.RecoverCleanup(ctx, operation.stateDir, approved.Cleanup)
	case pending:
		phase, err = operation.rename.Recover(ctx, operation.stateDir, controls.targets(), approved.Disposition)
	default:
		phase, err = operation.rename.ConfirmSettled(ctx, operation.stateDir)
	}
	if err != nil {
		return "", err
	}
	if phase != approved.Phase {
		return "", mutation.StaleSnapshotError{}
	}
	if err := operation.reopen(ctx); err != nil {
		return "", err
	}
	if err := operation.requireSettledState(ctx, phase); err != nil {
		return "", err
	}
	switch phase {
	case fileset.CommitPointBefore:
		return phase, stores.requireBefore(ctx)
	case fileset.CommitPointAfter:
		return phase, stores.convergeAfterCommit(ctx)
	default:
		return "", fmt.Errorf("management release has no settled local phase")
	}
}

type operation struct {
	source    journalinventory.ActiveJournal
	retiring  bool
	release   journalrecord.ManagementRelease
	paths     Paths
	options   InspectionOptions
	statePath string
	stateDir  string
	directory string
	localRoot *rootedpath.CapturedRoot
	rename    fileset.CommitRename
}

func selectOperation(ctx context.Context, release journalrecord.ManagementRelease, paths Paths, options InspectionOptions) (*operation, error) {
	if ctx == nil || options.Work == nil || options.Filesystem == nil {
		return nil, fmt.Errorf("management release requires selected filesystem and work allocation")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := release.Validate(); err != nil {
		return nil, err
	}
	if _, bound := release.StateStorage(); bound {
		return nil, fmt.Errorf("a State image release cannot use file-set settlement")
	}
	state, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(paths.State, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	if !state.Exact().Equal(release.Owner().StatefileAuthority()) {
		return nil, fmt.Errorf("selected State namespace differs from the recorded management owner")
	}
	statePath := state.Reference().Locator()
	statePath, err = mutation.CanonicalDirectoryEntryPathBounded(statePath, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	recoveryDir, err := mutation.CanonicalDirectoryEntryPathBounded(paths.RecoveryDir, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(recoveryDir, release.OperationID())
	journal, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(directory, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	if err := requireDisjointJournal(release, journal.Exact()); err != nil {
		return nil, err
	}
	return &operation{directory: directory, release: release, paths: paths, options: options, statePath: statePath, stateDir: filepath.Dir(statePath)}, nil
}

func openOperation(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options) (*operation, error) {
	return observeOperation(ctx, source, paths, options.inspection())
}

func observeOperation(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options InspectionOptions) (*operation, error) {
	release, ok := source.Record().ManagementRelease()
	if !ok {
		return nil, fmt.Errorf("management release requires its exact active journal")
	}
	operation, err := selectOperation(ctx, release, paths, options)
	if err != nil {
		return nil, err
	}
	if operation.directory != source.OperationDir() {
		return nil, fmt.Errorf("selected recovery root differs from the recorded operation")
	}

	reopened, retiring, err := journalinventory.ReopenManagementRelease(ctx, source, options.Filesystem, options.Work)
	if err != nil {
		return nil, err
	}
	operation.source, operation.retiring = reopened, retiring
	localPath := filepath.Join(source.OperationDir(), journalrecord.ReleasePhaseDirectory)
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(localPath, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	rename, err := fileset.BindCommitRename(root, journalrecord.ReleaseReadyName, journalrecord.ReleaseCommittedName, release.Witness(), options.Work)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	operation.localRoot, operation.rename = root, rename
	return operation, nil
}

func (operation *operation) pendingLocalRecovery(ctx context.Context) (qualifiedControls, bool, error) {
	fenceErr := fileset.ObserveClearFenceAt(ctx, operation.stateDir, physicalwork.MaximumPhysicalPathDepth, operation.options.Work)
	if fenceErr == nil {
		return nil, false, nil
	}
	if fileset.FileSetFenceKindOf(fenceErr) != fileset.FileSetFencePublishedTransaction {
		return nil, false, fenceErr
	}
	controls, err := operation.qualifyControls(ctx)
	return controls, true, err
}

func requireDisjointJournal(release journalrecord.ManagementRelease, journal pathauthority.Exact) error {
	namespaces := []pathauthority.Exact{release.Owner().StatefileAuthority()}
	for _, control := range release.Controls() {
		namespaces = append(namespaces, control.Namespace)
	}
	if outputs, ok := release.Outputs(); ok {
		namespaces = append(namespaces, outputs.Registry)
	}
	if carriers, ok := release.Carriers(); ok {
		namespaces = append(namespaces, carriers.Registry)
	}
	for _, namespace := range namespaces {
		if namespace.MayOverlap(journal) {
			return fmt.Errorf("management release metadata overlaps its own journal")
		}
	}
	return nil
}

func (operation *operation) reopen(ctx context.Context) error {
	_, retiring, err := journalinventory.ReopenManagementRelease(ctx, operation.source, operation.options.Filesystem, operation.options.Work)
	if err != nil {
		return err
	}
	if retiring != operation.retiring {
		return fmt.Errorf("management release retirement state changed during settlement")
	}
	return nil
}

func (operation *operation) close() error { return operation.localRoot.Close() }

type qualifiedControls []recoveryoperation.ManagementReleaseControl

func (controls qualifiedControls) targets() []fileset.RecoveryTarget {
	targets := make([]fileset.RecoveryTarget, len(controls))
	for i, control := range controls {
		targets[i] = control.Target
	}
	return targets
}

func (operation *operation) qualifyControls(ctx context.Context) (qualifiedControls, error) {
	controls := operation.release.Controls()
	qualified := make(qualifiedControls, 0, len(controls))
	namespaces := make([]pathauthority.Exact, 0, len(controls))
	for _, control := range controls {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var logical string
		switch control.Role {
		case journalrecord.ReleaseManifest:
			logical = operation.paths.Manifest
		case journalrecord.ReleaseDefaultLock:
			logical = operation.paths.DefaultLock
		case journalrecord.ReleaseState:
			logical = operation.paths.State
		}
		if logical == "" {
			return nil, fmt.Errorf("management release control file was not independently selected")
		}

		selected := operation.statePath
		if control.Role != journalrecord.ReleaseState {
			referent, err := rootedpath.ResolveReferentPathBounded(logical, physicalwork.MaximumPhysicalPathDepth, operation.options.Work)
			if err != nil {
				return nil, err
			}
			selected = referent
		}
		observed, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(selected, physicalwork.MaximumPhysicalPathDepth, operation.options.Work)
		if err != nil {
			return nil, err
		}
		if !observed.Exact().Equal(control.Namespace) {
			return nil, fmt.Errorf("selected management release control differs from its recorded namespace")
		}
		qualified = append(qualified, recoveryoperation.ManagementReleaseControl{
			Role: control.Role, LogicalPath: logical,
			Target: fileset.RecoveryTarget{
				Path: selected, BeforeExists: control.BeforeSHA256 != "", BeforeHash: control.BeforeSHA256,
				BeforeMode: control.BeforeMode, AfterHash: control.AfterSHA256, Write: control.AfterSHA256 != "",
			},
		})
		namespaces = append(namespaces, observed.Exact())
	}
	if len(namespaces) != 0 {
		if operation.options.RequireControlsWritable == nil {
			return nil, fmt.Errorf("management release control protection was not qualified")
		}
		if err := operation.options.RequireControlsWritable(ctx, namespaces); err != nil {
			return nil, err
		}
	}
	return qualified, nil
}
