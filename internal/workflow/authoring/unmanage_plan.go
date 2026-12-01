package authoring

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/target"
)

type unmanageCandidate struct {
	request         UnmanageExtensionRequest
	document        ManifestDocument
	manifestContent []byte
	manifestChanged bool
	lockfile        LockfileChange
	localPaths      []string
	nextState       durable.Snapshot
	stateCodec      statefile.PhysicalCodec
	stateChanged    bool
	beforeRegistry  durablecarrier.GlobalCarrierClaims
	nextRegistry    durablecarrier.GlobalCarrierClaims
	registryChanged bool
	selected        selection
	barrier         recoverygate.EffectAuthority
}

func buildUnmanageCandidate(
	ctx context.Context,
	request UnmanageExtensionRequest,
	paths daempaths.Paths,
	buildLockfile bool,
	barrier recoverygate.EffectAuthority,
	preparePersistentCache func(context.Context, []string) error,
) (unmanageCandidate, error) {
	if ctx == nil {
		return unmanageCandidate{}, fmt.Errorf("unmanage context is required")
	}
	if err := ctx.Err(); err != nil {
		return unmanageCandidate{}, err
	}
	request, err := request.validate()
	if err != nil {
		return unmanageCandidate{}, err
	}
	document, err := loadManifestDocument(ctx, paths)
	if err != nil {
		return unmanageCandidate{}, err
	}
	environment, err := declarationmanifest.Decode(document.Content)
	if err != nil {
		return unmanageCandidate{}, fmt.Errorf("invalid manifest: %w", err)
	}
	statefileAuthority, err := mutation.ObservePersistedDirectoryEntryAuthority(document.Paths.StatefilePath)
	if err != nil {
		return unmanageCandidate{}, fmt.Errorf("canonicalize state authority: %w", err)
	}
	owner, err := stateauthority.New(statefileAuthority.Exact(), document.Path)
	if err != nil {
		return unmanageCandidate{}, err
	}
	physicalState, err := statefile.LoadOptionalPhysical(ctx, document.Paths.StatefilePath)
	if err != nil {
		return unmanageCandidate{}, err
	}
	state := physicalState.Snapshot()
	registryStore, err := carrierclaim.New(document.Paths.CarrierClaimRegistryPath)
	if err != nil {
		return unmanageCandidate{}, err
	}
	registry, _, err := registryStore.LoadForSelectedAuthority(
		ctx,
		document.Paths.StatefilePath,
		document.Path,
	)
	if err != nil {
		return unmanageCandidate{}, err
	}
	selected, err := selectExtensionManagement(environment, state, registry, owner, request)
	if err != nil {
		return unmanageCandidate{}, err
	}

	manifestContent := append([]byte(nil), document.Content...)
	manifestChanged := selected.declaration != nil
	if manifestChanged {
		change, err := BuildRemoveExtensionChange(
			document,
			RemoveExtensionRequest{
				ID:      request.ID,
				Targets: optionalTarget(request.Target),
				Scope:   string(request.Scope),
			},
		)
		if err != nil {
			return unmanageCandidate{}, err
		}
		manifestContent = change.Content
	}

	nextState := state
	stateChanged := false
	nextRegistry := registry
	registryChanged := false
	if selected.hasIdentity {
		nextState, stateChanged, err = state.WithoutCarrierManagement(owner, selected.identity)
		if err != nil {
			return unmanageCandidate{}, err
		}
		for _, claim := range registry.Claims() {
			if !claim.Owner().ExactEqual(owner) ||
				!claim.Identity().ExactEqual(selected.identity) {
				continue
			}
			nextRegistry, registryChanged, err = nextRegistry.WithoutClaim(claim)
			if err != nil {
				return unmanageCandidate{}, err
			}
		}
	}

	lockInput := LockfileChangeInput{
		ManifestPath:       document.Path,
		Paths:              document.Paths,
		LockfilePath:       request.LockfilePath,
		ManifestBytes:      manifestContent,
		UsePersistentCache: request.Mode == UnmanageModeWrite,
	}
	localPaths, err := ConsumedLocalPaths(lockInput)
	if err != nil {
		return unmanageCandidate{}, err
	}
	if buildLockfile && request.Mode == UnmanageModeWrite {
		if preparePersistentCache == nil {
			return unmanageCandidate{}, fmt.Errorf("unmanage persistent-cache preparation is required")
		}
		lockInput.PreparePersistentCache = func(ctx context.Context) error {
			return preparePersistentCache(ctx, localPaths)
		}
	}
	lockfile := LockfileChange{
		path: lockInput.LockfilePath,
	}
	if lockfile.path == "" {
		lockfile.path = document.Paths.LockfilePath
	}
	if buildLockfile {
		lockfile, err = BuildLockfileChange(ctx, lockInput)
		if err != nil {
			return unmanageCandidate{}, err
		}
	}
	return unmanageCandidate{
		request:         request,
		document:        document,
		manifestContent: manifestContent,
		manifestChanged: manifestChanged,
		lockfile:        lockfile,
		localPaths:      localPaths,
		nextState:       nextState,
		stateCodec:      physicalState.Codec(),
		stateChanged:    stateChanged,
		beforeRegistry:  registry,
		nextRegistry:    nextRegistry,
		registryChanged: registryChanged,
		selected:        selected,
		barrier:         barrier,
	}, nil
}

func optionalTarget(value target.Target) []string {
	if value == "" {
		return nil
	}
	return []string{string(value)}
}
