package apply

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute/managementrelease"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// The planning ID is independent of the eventual journal name. All other
// fields, including the old mode and persisted claim provenance, are approved.
type managedPathRelease struct {
	record    journalrecord.ManagementRelease
	statePath string
	images    map[string][]byte
}

func (release *managedPathRelease) fingerprint() string {
	if release == nil {
		return ""
	}
	return journalrecord.Fingerprint(release.record.Encode())
}

func preparePathRelease(ctx context.Context, loaded commandContext, release *readiness.PathRelease) (*managedPathRelease, error) {
	before, err := loaded.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}
	work := loaded.physicalBudget
	path, err := mutation.CanonicalDirectoryEntryPathBounded(loaded.Paths.StatefilePath, physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return nil, err
	}
	physical, raw, err := statefile.LoadPhysicalFileWithOptions(ctx, path, statefile.ReadOptions{
		Codec: statefile.DefaultPhysicalCodec(), PhysicalPathBudget: work,
	})
	if err != nil {
		return nil, err
	}
	if !before.Equal(physical.Snapshot()) {
		return nil, fmt.Errorf("management release State changed during planning")
	}

	content, err := physical.Codec().EncodeState(release.After)
	if err != nil {
		return nil, err
	}
	parent, err := rootedpath.CaptureCanonicalRootNoFollowBounded(filepath.Dir(path), physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return nil, err
	}
	authority, err := parent.AuthorityBounded(work)
	if err := errors.Join(err, parent.Close()); err != nil {
		return nil, err
	}
	provenance, err := authority.Provenance()
	if err != nil {
		return nil, err
	}

	original := raw.Content()
	input := journalrecord.ManagementReleaseInput{
		OperationID: journalpublication.PlanningOperationID(),
		Owner:       release.Owner,
		Controls: []journalrecord.ReleaseControl{{
			Role: journalrecord.ReleaseState, Namespace: release.Owner.StatefileAuthority(),
			BeforeSHA256: journalrecord.Fingerprint(original), BeforeMode: raw.Mode().Perm(),
			AfterSHA256: journalrecord.Fingerprint(content),
		}},
		Storage: &journalrecord.StateStorage{
			Parent: provenance, BeforeBytes: int64(len(original)), AfterBytes: int64(len(content)),
		},
	}
	if release.Outputs != nil {
		registry, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(loaded.Paths.OwnershipRegistryPath, physicalwork.MaximumPhysicalPathDepth, work)
		if err != nil {
			return nil, err
		}
		input.Outputs = &journalrecord.ReleaseOutputs{Registry: registry.Exact(), Selected: *release.Outputs}
	}
	record, err := journalrecord.NewManagementRelease(input)
	if err != nil {
		return nil, err
	}
	if err := record.ValidateEncoding(ctx); err != nil {
		return nil, err
	}
	return &managedPathRelease{
		record: record, statePath: path,
		images: map[string][]byte{journalrecord.StateBeforeName: original, journalrecord.StateAfterName: content},
	}, nil
}

// A mixed plan needs a new observation and comparison of the approved
// remainder after journal retirement. Never drop that work or run it against
// the pre-release State.
func requireReleaseOnly(planned commandPlan) error {
	if planned.nativePlan != nil || len(planned.result.DeferredOutputs) != 0 {
		return fmt.Errorf("management release requires an independent executable plan")
	}
	providers, err := providerInstallActions(planned.assessment.MCPProviders)
	if err != nil {
		return err
	}
	envelope, err := metadataMaintenanceEnvelopeFor(planned, providers)
	if err != nil {
		return err
	}
	if len(envelope.Obligations()) != 0 {
		return fmt.Errorf("management release cannot yet be combined with other apply effects")
	}
	return nil
}

func (guard applyExecutionGuard) executePathRelease(
	ctx context.Context,
	planned commandPlan,
	filesystem mutationfs.Store,
	leases *mutation.LeaseSet,
	requests []mutation.PhysicalAuthorityRequest,
) (progress managementrelease.Progress, resultErr error) {
	release := planned.pathRelease
	work := planned.context.physicalBudget
	paths := planned.context.Paths
	if filesystem == nil {
		filesystem = storagecommit.Adapter{}
	}

	record, err := release.record.WithOperationID(journalpublication.OperationID(time.Now()))
	if err != nil {
		return progress, err
	}
	if err := planned.barrier.Validate(ctx); err != nil {
		return progress, err
	}
	dir, err := planned.barrier.ExistingStateDir(ctx)
	if err != nil {
		return progress, err
	}
	root, err := rootedpath.CaptureCanonicalRootNoFollowBounded(dir, physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return progress, err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	recovery, err := mutation.CanonicalDirectoryEntryPathBounded(paths.RecoveryDir, physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return progress, err
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(root, dir, filepath.Join(recovery, record.OperationID()), physicalwork.MaximumPhysicalPathDepth, work)
	if err != nil {
		return progress, err
	}
	defer func() { resultErr = errors.Join(resultErr, entry.Close()) }()

	return managementrelease.ExecuteFresh(ctx, managementrelease.FreshRelease{
		Record: record, JournalEntry: entry, Images: release.images,
		Paths: managementrelease.Paths{State: paths.StatefilePath, RecoveryDir: paths.RecoveryDir, OutputRegistry: paths.OwnershipRegistryPath},
	}, managementrelease.Options{
		Filesystem: filesystem, Work: work,
		RequireControlsWritable: func(ctx context.Context, controls []pathauthority.Exact) error {
			if err := guard.requireDeclarationsCurrent(ctx, "release managed paths"); err != nil {
				return err
			}
			if _, err := projectRootFingerprint(planned); err != nil {
				return staleApplyError(guard.planWasDisclosed, err)
			}
			if ok, err := leases.MatchCurrentPhysicalRequests(ctx, requests...); err != nil || !ok {
				return staleApplyError(guard.planWasDisclosed, err)
			}
			if _, err := planned.barrier.ExistingStateDir(ctx); err != nil {
				return err
			}
			return ownershipstore.RequireWritableControls(ctx, paths.OwnershipRegistryPath, controls, physicalwork.MaximumPhysicalPathDepth, work)
		},
	})
}
