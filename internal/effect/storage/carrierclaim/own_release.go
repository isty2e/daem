package carrierclaim

import (
	"context"
	"errors"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

// OwnReleaseStore publishes reductions in one existing global claim registry.
// It never creates a registry or requalifies unrelated retained owners.
type OwnReleaseStore struct {
	root        *rootedpath.CapturedRoot
	destination rootedpath.Destination
	original    pathauthority.Exact
	work        rootedpath.PhysicalTraversalBudget
}

// BindOwnReleaseStore matches a selected retained destination to the
// namespace recorded by the release. The caller owns the root and holds the
// workspace and registry leases until the release settles.
func BindOwnReleaseStore(root *rootedpath.CapturedRoot, destination rootedpath.Destination, original pathauthority.Exact, work rootedpath.PhysicalTraversalBudget) (OwnReleaseStore, error) {
	if work == nil {
		return OwnReleaseStore{}, fmt.Errorf("carrier release store requires a work budget")
	}
	authority, err := root.AuthorityBounded(work)
	if err != nil {
		return OwnReleaseStore{}, err
	}
	if !authority.Equal(destination.Root()) || original.Validate() != nil {
		return OwnReleaseStore{}, fmt.Errorf("carrier release requires the selected original registry authority")
	}
	store := OwnReleaseStore{root: root, destination: destination, original: original, work: work}
	if err := store.matchNamespace(); err != nil {
		return OwnReleaseStore{}, err
	}
	return store, nil
}

func (store OwnReleaseStore) matchNamespace() error {
	path, err := store.destination.LexicalPath()
	if err != nil {
		return err
	}
	observed, err := mutation.ObservePersistedDirectoryEntryAuthorityBounded(path, mutationfs.MaximumPhysicalPathDepth, store.work)
	if err != nil {
		return err
	}
	if !observed.Exact().Equal(store.original) {
		return fmt.Errorf("selected carrier registry differs from the recorded release namespace")
	}
	return nil
}

func (store OwnReleaseStore) open(ctx context.Context) (registryDocument, storagecommit.EntryIdentity, rootedpath.CommitCapability, error) {
	if ctx == nil || store.root == nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, fmt.Errorf("carrier release requires context and a bound registry")
	}
	if err := ctx.Err(); err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	if err := store.matchNamespace(); err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	capability, err := store.root.AcquireBounded(store.destination, mutationfs.MaximumPhysicalPathDepth, store.work)
	if err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, err
	}
	content, _, identity, readErr := storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, maximumRegistryBytes)
	if readErr != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, errors.Join(fmt.Errorf("read original carrier registry: %w", readErr), capability.Close())
	}
	document, err := decodeRegistryDocument(content)
	if err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, nil, errors.Join(err, capability.Close())
	}
	return document, identity, capability, nil
}

// LoadRecorded observes current facts in the original registry without
// discovering any recorded owner or carrier location.
func (store OwnReleaseStore) LoadRecorded(ctx context.Context) (durablecarrier.GlobalCarrierClaims, error) {
	document, _, capability, err := store.open(ctx)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	if err := errors.Join(ctx.Err(), capability.Close()); err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	return document.registry, nil
}

// ConvergeAfterCommit removes only the recorded batch from the latest
// original registry. The caller must first establish the local commit.
func (store OwnReleaseStore) ConvergeAfterCommit(ctx context.Context, release durablecarrier.OwnRelease) (result durablecarrier.GlobalCarrierClaims, resultErr error) {
	document, identity, capability, err := store.open(ctx)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, capability.Close(), ctx.Err())
		if resultErr != nil {
			result = durablecarrier.GlobalCarrierClaims{}
		}
	}()

	next, changed, err := release.ApplyAfterCommit(document.registry)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	if !changed {
		return next, storagecommit.ConfirmRootedFilePersistence(ctx, capability, identity)
	}
	content, err := document.encodeSuccessor(ctx, next, nil)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	if err := capability.AdmitPhysicalWork(0, 1, int64(len(content))); err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	commit, err := storagecommit.NewRootedFileReplacement(capability, content, mutationfs.KeepFilePermissions, identity)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	if err := storagecommit.CommitFile(ctx, commit); err != nil {
		return durablecarrier.GlobalCarrierClaims{}, err
	}
	return next, nil
}
