package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output/ownership"
)

// LoadOwnOutputReleaseRegistry reads recorded facts in the original store.
// It does not inspect the live inputs of other owners.
func (store Store) LoadOwnOutputReleaseRegistry(ctx context.Context, original pathauthority.Exact) (ownership.Registry, error) {
	current, _, capability, err := store.openOwnOutputRelease(ctx, original)
	if err != nil {
		return ownership.Registry{}, err
	}
	if err := errors.Join(ctx.Err(), capability.Close()); err != nil {
		return ownership.Registry{}, err
	}
	return current.registry, nil
}

// ConvergeOwnOutputReleaseAfterCommit publishes only the selected reduction
// in the original registry. Callers establish the local commit and hold the
// workspace, registry and scope leases.
func (store Store) ConvergeOwnOutputReleaseAfterCommit(ctx context.Context, original pathauthority.Exact, release ownership.OwnOutputRelease) (result ownership.Registry, resultErr error) {
	current, identity, capability, err := store.openOwnOutputRelease(ctx, original)
	if err != nil {
		return ownership.Registry{}, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, capability.Close(), ctx.Err())
		if resultErr != nil {
			result = ownership.Registry{}
		}
	}()
	next, changed, err := release.ApplyAfterCommit(current.registry)
	if err != nil {
		return ownership.Registry{}, err
	}
	if !changed {
		return next, storagecommit.ConfirmRootedFilePersistence(ctx, capability, identity)
	}
	content, err := current.encodeSuccessor(ctx, next, nil, nil)
	if err != nil {
		return ownership.Registry{}, err
	}
	if _, accountsPayload := store.physicalWorkBudget.(mutation.PhysicalObservationBudget); accountsPayload {
		if err := capability.AdmitPhysicalWork(0, 1, int64(len(content))); err != nil {
			return ownership.Registry{}, err
		}
	}
	request, err := store.publication(capability, content, identity, true)
	if err != nil {
		return ownership.Registry{}, err
	}
	if err := storagecommit.CommitFile(ctx, request); err != nil {
		return ownership.Registry{}, err
	}
	return next, nil
}

func (store Store) openOwnOutputRelease(ctx context.Context, original pathauthority.Exact) (registryDocument, storagecommit.EntryIdentity, rootedpath.CommitCapability, error) {
	if ctx == nil || store.root == nil || original.Validate() != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, fmt.Errorf("output release requires context, a rooted registry and its original namespace")
	}
	if err := ctx.Err(); err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	observed, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(store.path, store.maximumPhysicalDepth, store.physicalWorkBudget)
	if err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	if !observed.Exact().Equal(original) {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, fmt.Errorf("selected output registry differs from the recorded release namespace")
	}
	current, identity, exists, capability, err := store.loadRecordedForUpdate(ctx)
	if err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	if !exists {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, errors.Join(fmt.Errorf("original output registry is missing"), capability.Close())
	}
	return current, identity, capability, nil
}
