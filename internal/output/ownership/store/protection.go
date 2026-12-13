package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output/ownership"
)

var _ ownershipmutation.ProtectionRegistryStore = Store{}

// RequireWritableControls checks only the selected control namespaces; it
// does not qualify the contents of any host output.
func RequireWritableControls(ctx context.Context, path string, controls []pathauthority.Exact, maximumPhysicalDepth int, budget rootedpath.PhysicalTraversalBudget) error {
	scope, err := ownership.NewDocumentScope(controls, nil)
	if err != nil {
		return err
	}
	registry, err := ReadProtectionRegistryBounded(ctx, path, maximumPhysicalDepth, budget)
	if err != nil {
		return err
	}
	return scope.RequireWritable(registry)
}

// ReadPendingProtectionsBounded authenticates only the registry and control
// separation. Referenced documents and claims gain no live qualification.
func ReadPendingProtectionsBounded(
	ctx context.Context,
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (rows []ownership.PendingProtection, returnErr error) {
	registry, err := ReadProtectionRegistryBounded(ctx, path, maximumPhysicalDepth, budget)
	if err != nil {
		return nil, err
	}
	return registry.PendingProtections(), nil
}

// ReadProtectionRegistryBounded reads raw comparison facts under one caller
// allocation. It does not qualify unrelated claims or grant mutation authority.
func ReadProtectionRegistryBounded(ctx context.Context, path string, maximumPhysicalDepth int, budget rootedpath.PhysicalTraversalBudget) (registry ownership.Registry, returnErr error) {
	if ctx == nil {
		return ownership.Registry{}, fmt.Errorf("ownership protection context is required")
	}
	if err := ctx.Err(); err != nil {
		return ownership.Registry{}, err
	}
	lexical, err := newLexicalStore(path)
	if err != nil {
		return ownership.Registry{}, err
	}
	root, destination, err := rootedpath.CaptureDestinationBounded(lexical.path, maximumPhysicalDepth, budget)
	if err != nil {
		return ownership.Registry{}, err
	}
	defer func() {
		returnErr = errors.Join(returnErr, root.Close(), ctx.Err())
		if returnErr != nil {
			registry = ownership.Registry{}
		}
	}()
	store, err := NewRooted(root, destination, maximumPhysicalDepth, budget)
	if err != nil {
		return ownership.Registry{}, err
	}
	return store.LoadProtectionRegistry(ctx)
}

func (store Store) LoadPendingProtections(ctx context.Context) ([]ownership.PendingProtection, error) {
	registry, err := store.LoadProtectionRegistry(ctx)
	if err != nil {
		return nil, err
	}
	return registry.PendingProtections(), nil
}

// LoadProtectionRegistry reads recorded comparison facts without qualifying
// unrelated claim paths. Permission recovery must qualify its own live targets.
func (store Store) LoadProtectionRegistry(ctx context.Context) (ownership.Registry, error) {
	document, _, _, capability, err := store.loadRecordedForUpdate(ctx)
	if capability != nil {
		err = errors.Join(err, capability.Close())
	}
	if err != nil {
		return ownership.Registry{}, err
	}
	return document.registry, nil
}

func (store Store) TransitionProtection(ctx context.Context, owner stateauthority.Authority, transition ownership.ProtectionTransition) (ownership.Registry, error) {
	if err := transition.Validate(); err != nil {
		return ownership.Registry{}, err
	}
	if err := owner.Validate(); err != nil {
		return ownership.Registry{}, err
	}
	current, expectedEntry, exists, capability, err := store.loadRecordedForUpdate(ctx)
	if err != nil {
		return ownership.Registry{}, err
	}
	capabilityConsumed := false
	defer func() {
		if capability != nil && !capabilityConsumed {
			_ = capability.Close()
		}
	}()

	next, changed, err := current.registry.ApplyProtection(owner, transition)
	if err != nil {
		return ownership.Registry{}, err
	}
	if err := ctx.Err(); err != nil {
		return ownership.Registry{}, err
	}
	if !changed {
		return next, nil
	}
	if err := store.validateProtectionSeparation(ctx, next); err != nil {
		return ownership.Registry{}, err
	}
	content, err := current.encodeSuccessor(ctx, next, nil, nil)
	if err != nil {
		return ownership.Registry{}, err
	}
	if _, accountsPayload := store.physicalWorkBudget.(mutation.PhysicalObservationBudget); capability != nil && accountsPayload {
		if err := capability.AdmitPhysicalWork(0, 1, int64(len(content))); err != nil {
			return ownership.Registry{}, fmt.Errorf("admit ownership protection publication: %w", err)
		}
	}
	request, err := store.publication(capability, content, expectedEntry, exists)
	if err != nil {
		return ownership.Registry{}, fmt.Errorf("prepare ownership protection transition: %w", err)
	}
	capabilityConsumed = capability != nil
	if err := storagecommit.CommitFile(ctx, request); err != nil {
		return ownership.Registry{}, fmt.Errorf("commit ownership protection transition: %w", err)
	}
	return next, nil
}

// This read authenticates the registry artifact, not its referenced claim paths.
// Containing operations qualify their own selected targets at the effect edge.
func (store Store) loadRecordedForUpdate(ctx context.Context) (registryDocument, storagecommit.EntryIdentity, bool, rootedpath.CommitCapability, error) {
	if ctx == nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, false, nil, fmt.Errorf("ownership registry context is required")
	}
	if err := ctx.Err(); err != nil {
		return registryDocument{}, storagecommit.EntryIdentity{}, false, nil, err
	}
	var (
		content    []byte
		identity   storagecommit.EntryIdentity
		capability rootedpath.CommitCapability
		err        error
	)
	if store.root != nil {
		capability, err = store.root.AcquireBounded(store.destination, store.maximumPhysicalDepth, store.physicalWorkBudget)
		if err != nil {
			return registryDocument{}, storagecommit.EntryIdentity{}, false, nil, err
		}
		if _, accountsPayload := store.physicalWorkBudget.(mutation.PhysicalObservationBudget); accountsPayload {
			content, _, identity, err = storagecommit.ReadRootedRegularFileWithWorkBudget(ctx, capability, maximumOwnershipRegistryBytes)
		} else {
			content, _, identity, err = storagecommit.ReadRootedRegularFileUpTo(ctx, capability, maximumOwnershipRegistryBytes)
		}
	} else {
		snapshot, readErr := storagecommit.ReadRegularFileSnapshotUpTo(ctx, store.path, maximumOwnershipRegistryBytes)
		err = readErr
		if err == nil {
			var valid bool
			identity, valid = snapshot.Identity().(storagecommit.EntryIdentity)
			if !valid {
				err = fmt.Errorf("ownership protection snapshot has unsupported entry identity %T", snapshot.Identity())
			} else {
				content = snapshot.Content()
			}
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return emptyLocatedRegistryDocument(), storagecommit.EntryIdentity{}, false, capability, nil
	}
	var document registryDocument
	if err == nil {
		document, err = decodeRegistryDocument(content)
	}
	if err == nil {
		err = store.validateProtectionSeparation(ctx, document.registry)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if capability != nil {
			err = errors.Join(err, capability.Close())
		}
		return registryDocument{}, storagecommit.EntryIdentity{}, false, nil, fmt.Errorf("read ownership protection: %w", err)
	}
	return document, identity, true, capability, nil
}

func (store Store) validateProtectionSeparation(ctx context.Context, registry ownership.Registry) error {
	protections := registry.PendingProtections()
	if len(protections) == 0 {
		return nil
	}
	control, err := store.protectionControlAuthority(ctx)
	if err != nil {
		return err
	}
	for _, protection := range protections {
		for _, document := range protection.Documents() {
			physical := document.PathAuthority()
			if physical.Contains(control) || control.Contains(physical) {
				return fmt.Errorf("protected document overlaps its ownership registry")
			}
		}
	}
	return nil
}

func (store Store) protectionControlAuthority(ctx context.Context) (pathauthority.Exact, error) {
	if store.protectionObservation != nil {
		budget, supported := store.physicalWorkBudget.(mutation.PhysicalObservationBudget)
		if !supported {
			return pathauthority.Exact{}, fmt.Errorf("prepared protection store requires complete physical allocation")
		}
		observed, err := store.protectionObservation.ObserveBounded(ctx, budget)
		if err != nil {
			return pathauthority.Exact{}, err
		}
		if exact, present := observed.Exact(); present {
			return exact, nil
		}
		return pathauthority.Exact{}, fmt.Errorf("protection registry namespace is provisional")
	}
	observations, err := store.newPathAuthorityObservationSession()
	if err != nil {
		return pathauthority.Exact{}, err
	}
	return observations.observePersisted(store.path)
}
