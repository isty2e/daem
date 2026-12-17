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
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// The planning ID is independent of the eventual journal name. All other
// fields, including the old mode and persisted claim provenance, are approved.
type managedPathRelease struct {
	record    journalrecord.ManagementRelease
	statePath string
	images    map[string][]byte
	approval  string
}

func (release *managedPathRelease) fingerprint() string {
	if release == nil {
		return ""
	}
	return release.approval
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
	control := journalrecord.ReleaseControl{Role: journalrecord.ReleaseState, Namespace: release.Owner.StatefileAuthority()}
	images := make(map[string][]byte)
	if missing := loaded.PersistenceEpoch.MissingState(); missing.Path() != "" {
		current, err := statefile.ObserveMissingState(ctx, missing.Path(), work)
		if err != nil {
			return nil, err
		}
		if !current.Equal(missing) || !before.Equal(release.After) {
			return nil, fmt.Errorf("management release requires unchanged absent State")
		}
	} else {
		_, _, codec, err := nativePersistenceCodecs(ctx)
		if err != nil {
			return nil, err
		}
		physical, raw, err := statefile.LoadPhysicalFileWithOptions(ctx, path, statefile.ReadOptions{
			Codec: codec, PhysicalPathBudget: work,
		})
		if err != nil {
			return nil, err
		}
		if !before.Equal(physical.Snapshot()) {
			return nil, fmt.Errorf("management release State changed during planning")
		}
		original := raw.Content()
		images[journalrecord.StateBeforeName] = original
		control.BeforeSHA256 = journalrecord.Fingerprint(original)
		control.BeforeMode = raw.Mode().Perm()
		if !before.Equal(release.After) {
			content, err := physical.Codec().EncodeState(release.After)
			if err != nil {
				return nil, err
			}
			images[journalrecord.StateAfterName] = content
			control.AfterSHA256 = journalrecord.Fingerprint(content)
		}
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

	input := journalrecord.ManagementReleaseInput{
		OperationID: journalpublication.PlanningOperationID(),
		Owner:       release.Owner,
		Controls:    []journalrecord.ReleaseControl{control},
		Storage: &journalrecord.StateStorage{
			Parent:      provenance,
			BeforeBytes: int64(len(images[journalrecord.StateBeforeName])),
			AfterBytes:  int64(len(images[journalrecord.StateAfterName])),
		},
	}
	if release.Outputs != nil {
		registry, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(loaded.Paths.OwnershipRegistryPath, physicalwork.MaximumPhysicalPathDepth, work)
		if err != nil {
			return nil, err
		}
		input.Outputs = &journalrecord.ReleaseOutputs{Registry: registry.Exact(), Selected: *release.Outputs}
	}
	if release.GlobalClaims != nil {
		registry, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(loaded.Paths.CarrierClaimRegistryPath, physicalwork.MaximumPhysicalPathDepth, work)
		if err != nil {
			return nil, err
		}
		input.Carriers = &journalrecord.ReleaseCarriers{Registry: registry.Exact(), Selected: *release.GlobalClaims}
	}
	record, err := journalrecord.NewManagementRelease(input)
	if err != nil {
		return nil, err
	}
	if err := record.ValidateEncoding(ctx); err != nil {
		return nil, err
	}
	// Sharing affects consent, but recovery only needs the durable transition.
	type releaseUse struct {
		Subject string
		Uses    []reconcile.PathUse
	}
	var uses []releaseUse
	for _, path := range release.Retiring {
		uses = append(uses, releaseUse{path.Subject().String(), path.Uses()})
	}
	type skillUse struct {
		Released, Group, Child, Target, Scope, Directory string
	}
	var possible []skillUse
	for _, user := range loaded.possibleSkillUsers {
		possible = append(possible, skillUse{
			Released: user.released.String(), Group: user.group.String(), Child: user.child.String(),
			Target: string(user.consumer), Scope: string(user.scope), Directory: user.directory.String(),
		})
	}
	approval, err := marshalApplyFingerprintProjection(struct {
		Record             string
		Paths              []releaseUse
		Scripts            []scriptApproval
		PossibleSkillUsers []skillUse `json:",omitempty"`
	}{journalrecord.Fingerprint(record.Encode()), uses, scriptApprovals(release.ScriptChanges, true), possible})
	if err != nil {
		return nil, err
	}
	return &managedPathRelease{
		approval: journalrecord.Fingerprint(approval),
		record:   record, statePath: path,
		images: images,
	}, nil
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
		Paths: managementrelease.Paths{State: paths.StatefilePath, RecoveryDir: paths.RecoveryDir, OutputRegistry: paths.OwnershipRegistryPath, CarrierRegistry: paths.CarrierClaimRegistryPath},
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
