// Package managementrelease settles metadata-only management releases.
package managementrelease

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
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
	Filesystem mutationfs.Reader
	Work       *physicalwork.Budget
	// RequireControlsWritable checks pending protection for the selected
	// control namespaces. It is called only if local files may be touched.
	RequireControlsWritable func(context.Context, []pathauthority.Exact) error
}

// CommitLocal commits only the published release's selected local files.
// Completion does not retire the journal: Settle still has to settle claims.
func CommitLocal(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options, files []fileset.FileTarget) (resultErr error) {
	operation, err := openOperation(ctx, source, paths, options)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.close(), ctx.Err()) }()
	targets, err := operation.qualifyControls(ctx)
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
	return operation.rename.Commit(ctx, fileset.FileSetInput{StateDir: operation.stateDir, Targets: files}, targets)
}

// Settle first resolves any exact local FileSet and then settles the selected
// old facts in their original stores. Before never changes a registry.
// The journal remains active throughout this operation.
func Settle(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options) (phase fileset.CommitPointPhase, resultErr error) {
	operation, err := openOperation(ctx, source, paths, options)
	if err != nil {
		return "", err
	}
	defer func() {
		resultErr = errors.Join(resultErr, operation.close(), ctx.Err())
		if resultErr != nil {
			phase = ""
		}
	}()
	var targets []fileset.RecoveryTarget
	fenceErr := fileset.ObserveClearFenceAt(ctx, operation.stateDir, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if fenceErr != nil {
		if fileset.FileSetFenceKindOf(fenceErr) != fileset.FileSetFencePublishedTransaction {
			return "", fenceErr
		}
		targets, err = operation.qualifyControls(ctx)
		if err != nil {
			return "", err
		}
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	if fenceErr != nil {
		// A pending local transaction cannot already have settled registry
		// effects. Qualify the original facts and their protection first.
		if err := stores.requireBefore(ctx); err != nil {
			return "", err
		}
	}

	phase, err = operation.rename.Recover(ctx, operation.stateDir, targets)
	if err != nil {
		return "", err
	}
	if err := operation.reopen(ctx); err != nil {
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
	release   journalrecord.ManagementRelease
	paths     Paths
	options   Options
	statePath string
	stateDir  string
	localRoot *rootedpath.CapturedRoot
	rename    fileset.CommitRename
}

func openOperation(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options) (*operation, error) {
	if ctx == nil || options.Work == nil || options.Filesystem == nil {
		return nil, fmt.Errorf("management release requires selected filesystem and work allocation")
	}
	release, ok := source.Record().ManagementRelease()
	if !ok {
		return nil, fmt.Errorf("management release requires its exact active journal")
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
	if filepath.Join(recoveryDir, release.OperationID()) != source.OperationDir() {
		return nil, fmt.Errorf("selected recovery root differs from the recorded operation")
	}
	journal, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(source.OperationDir(), physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	if err := requireDisjointJournal(release, journal.Exact()); err != nil {
		return nil, err
	}

	releaseOperation := &operation{source: source, release: release, paths: paths, options: options, statePath: statePath, stateDir: filepath.Dir(statePath)}
	if err := releaseOperation.reopen(ctx); err != nil {
		return nil, err
	}
	localPath := filepath.Join(source.OperationDir(), journalrecord.ReleasePhaseDirectory)
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(localPath, physicalwork.MaximumPhysicalPathDepth, options.Work)
	if err != nil {
		return nil, err
	}
	rename, err := fileset.BindCommitRename(root, journalrecord.ReleaseReadyName, journalrecord.ReleaseCommittedName, release.Witness(), options.Work)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	releaseOperation.localRoot, releaseOperation.rename = root, rename
	return releaseOperation, nil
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
	source := operation.source
	_, err := journalinventory.ReopenPublished(ctx, source.OperationDir(), source.Identity().JournalAuthorityFingerprint(), source.PhysicalAuthority().Identity(), journalinventory.ManagementReleaseOptions(operation.options.Filesystem, operation.options.Work))
	return err
}

func (operation *operation) close() error { return operation.localRoot.Close() }

func (operation *operation) qualifyControls(ctx context.Context) ([]fileset.RecoveryTarget, error) {
	controls := operation.release.Controls()
	targets := make([]fileset.RecoveryTarget, 0, len(controls))
	namespaces := make([]pathauthority.Exact, 0, len(controls))
	for _, control := range controls {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var selected string
		switch control.Role {
		case journalrecord.ReleaseManifest:
			selected = operation.paths.Manifest
		case journalrecord.ReleaseDefaultLock:
			selected = operation.paths.DefaultLock
		case journalrecord.ReleaseState:
			selected = operation.statePath
		}
		if selected == "" {
			return nil, fmt.Errorf("management release control file was not independently selected")
		}
		if control.Role != journalrecord.ReleaseState {
			referent, err := rootedpath.ResolveReferentPathBounded(selected, physicalwork.MaximumPhysicalPathDepth, operation.options.Work)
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
		targets = append(targets, fileset.RecoveryTarget{
			Path: selected, BeforeExists: control.BeforeSHA256 != "", BeforeHash: control.BeforeSHA256,
			BeforeMode: control.BeforeMode, AfterHash: control.AfterSHA256, Write: control.AfterSHA256 != "",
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
	return targets, nil
}
