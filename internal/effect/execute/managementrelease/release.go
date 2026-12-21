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

func requireDisjointJournal(release journalrecord.ManagementRelease, journal pathauthority.Exact) error {
	namespaces := []pathauthority.Exact{release.Owner().StatefileAuthority()}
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
