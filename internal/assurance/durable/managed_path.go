package durable

import (
	"fmt"
	"os"
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathState is the durable baseline for one subject-owned path.
type ManagedPathState struct {
	subject            topology.SubjectID
	consumerTargets    []target.Target
	scope              target.Scope
	destination        output.Destination
	contentHash        artifact.ContentHash
	members            artifact.TreeMembers
	contentKind        realization.PathProjectionContentKind
	permissionPolicy   realization.PathPermissionPolicy
	fileMode           os.FileMode
	retainInstallation bool
	hookWork           *HookAssetWork
}

// NewManagedPathState constructs one validated managed-path baseline.
func NewManagedPathState(
	subject topology.SubjectID,
	consumerTargets []target.Target,
	scope target.Scope,
	destination output.Destination,
	contentHash artifact.ContentHash,
	contentKind realization.PathProjectionContentKind,
	permissionPolicy realization.PathPermissionPolicy,
	fileMode os.FileMode,
) (ManagedPathState, error) {
	canonicalTargets, err := target.CanonicalSet(consumerTargets)
	if err != nil {
		return ManagedPathState{}, fmt.Errorf("managed path state consumer targets: %w", err)
	}
	state := ManagedPathState{
		subject:          subject,
		consumerTargets:  canonicalTargets,
		scope:            scope,
		destination:      destination,
		contentHash:      contentHash,
		contentKind:      contentKind,
		permissionPolicy: permissionPolicy,
		fileMode:         fileMode.Perm(),
	}
	if len(canonicalTargets) == 0 {
		state.hookWork = &HookAssetWork{}
	}
	if err := state.validate(); err != nil {
		return ManagedPathState{}, err
	}
	return state, nil
}

// RetainInstallation relinquishes deletion of this exact script when its
// last managed consumer leaves. A replacement has its own lifetime.
func (state ManagedPathState) RetainInstallation() (ManagedPathState, error) {
	state.retainInstallation = true
	return state, state.validate()
}

func (state ManagedPathState) RetainsInstallation() bool { return state.retainInstallation }

func (snapshot Snapshot) HasRetainedInstallations() bool {
	return slices.ContainsFunc(snapshot.managedPaths, ManagedPathState.RetainsInstallation)
}

func (state ManagedPathState) validate() error {
	if err := state.subject.Validate(); err != nil {
		return fmt.Errorf("managed path state subject: %w", err)
	}
	if state.subject.Kind() != topology.SubjectProjection {
		return fmt.Errorf("managed path state requires projection subject")
	}
	id, entityBacked := topologyprojection.EntityID(state.subject)
	if !entityBacked {
		return fmt.Errorf("managed path state requires entity-backed projection subject identity")
	}
	if state.retainInstallation || state.hookWork != nil {
		asset, err := topologyhook.AssetSubjectID(id, state.scope)
		if err != nil || asset != state.subject || state.contentKind != realization.PathProjectionFile {
			return fmt.Errorf("script work and retention require an installed hook asset")
		}
	}
	if state.hookWork == nil && len(state.consumerTargets) == 0 {
		return fmt.Errorf("managed path state requires at least one consumer target")
	}
	canonicalTargets, err := target.CanonicalSet(state.consumerTargets)
	if err != nil {
		return fmt.Errorf("managed path state consumer targets: %w", err)
	}
	if !slices.Equal(state.consumerTargets, canonicalTargets) {
		return fmt.Errorf("managed path state consumer targets are not canonical")
	}
	if _, err := target.ParseScope(string(state.scope)); err != nil {
		return fmt.Errorf("managed path state scope: %w", err)
	}
	if err := state.destination.ValidateScope(state.scope); err != nil {
		return fmt.Errorf("managed path state destination: %w", err)
	}
	if err := state.contentHash.ValidateManaged(); err != nil {
		return fmt.Errorf("managed path state content hash: %w", err)
	}
	if state.contentHash.IsInstalled() && !realization.IsInstalledContentSubject(state.subject) {
		return fmt.Errorf("installed-content baseline requires a copied artifact subject")
	}
	if err := realization.ValidateManagedPathPermissionState(
		state.contentKind,
		state.permissionPolicy,
		state.fileMode,
	); err != nil {
		return fmt.Errorf("managed path state: %w", err)
	}
	return nil
}

// Subject returns the projection subject that owns this baseline.
func (state ManagedPathState) Subject() topology.SubjectID { return state.subject }

// ConsumerTargets returns the original consumer list, never inferred hook users.
func (state ManagedPathState) ConsumerTargets() []target.Target {
	return append([]target.Target(nil), state.consumerTargets...)
}

func (state ManagedPathState) IsHookAsset() bool {
	return realization.IsHookAssetSubject(state.subject)
}

// Scope returns the host scope of the managed path.
func (state ManagedPathState) Scope() target.Scope { return state.scope }

// Destination returns the managed host path.
func (state ManagedPathState) Destination() output.Destination { return state.destination }

// ContentHash returns the last applied content hash.
func (state ManagedPathState) ContentHash() artifact.ContentHash { return state.contentHash }

func (state ManagedPathState) TreeMembers() artifact.TreeMembers { return state.members }

func (state ManagedPathState) WithTreeMembers(members artifact.TreeMembers) (ManagedPathState, error) {
	if members.Known() && (state.contentKind != realization.PathProjectionDirectory || !state.contentHash.IsInstalled()) {
		return ManagedPathState{}, fmt.Errorf("installed tree members require an installed directory baseline")
	}
	state.members = members
	return state, nil
}

func (snapshot Snapshot) HasTreeMembers() bool {
	for _, row := range snapshot.ManagedPaths() {
		if row.members.Known() {
			return true
		}
	}
	return false
}

func (snapshot Snapshot) HasInstalledHashes() bool {
	for _, row := range snapshot.ManagedPaths() {
		if row.ContentHash().IsInstalled() {
			return true
		}
	}
	return false
}

// ContentKind returns whether this baseline owns a file or directory path.
func (state ManagedPathState) ContentKind() realization.PathProjectionContentKind {
	return state.contentKind
}

// PermissionPolicy returns the persisted permission policy.
func (state ManagedPathState) PermissionPolicy() realization.PathPermissionPolicy {
	return state.permissionPolicy
}

// FileMode returns the exact permission baseline when exact permissions apply.
func (state ManagedPathState) FileMode() os.FileMode { return state.fileMode }

// WithVerifiedTreeBaseline upgrades only directory rows whose recorded digest
// was reproduced. The verifier does not adopt the current host contents.
func (snapshot Snapshot) WithVerifiedTreeBaseline(tree artifact.TreeInventory) (Snapshot, error) {
	if err := tree.Source.Validate(); err != nil {
		return Snapshot{}, err
	}
	if !tree.Members.Known() || !tree.Installed.IsInstalled() || tree.Installed.ValidateManaged() != nil {
		return Snapshot{}, fmt.Errorf("verified tree requires an inventory and installed digest")
	}
	paths := snapshot.ManagedPaths()
	matched := false
	for i, path := range paths {
		if path.contentKind != realization.PathProjectionDirectory || !realization.IsInstalledContentSubject(path.subject) {
			continue
		}
		switch path.contentHash {
		case tree.Source, tree.Installed:
			paths[i].contentHash = tree.Installed
			paths[i].members = tree.Members
			matched = true
		}
	}
	if !matched {
		return Snapshot{}, fmt.Errorf("baseline tree %s does not match a recorded skill in this statefile", tree.Source)
	}
	return snapshot.WithManagedPaths(paths)
}

// Equal reports semantic equality between two managed-path baselines.
func (state ManagedPathState) Equal(other ManagedPathState) bool {
	if state.subject != other.subject ||
		state.scope != other.scope ||
		state.destination != other.destination ||
		state.retainInstallation != other.retainInstallation ||
		(state.hookWork == nil) != (other.hookWork == nil) ||
		state.hookWork != nil && !state.hookWork.Equal(*other.hookWork) ||
		state.contentHash != other.contentHash ||
		!state.members.Equal(other.members) ||
		state.contentKind != other.contentKind ||
		state.permissionPolicy != other.permissionPolicy ||
		state.fileMode != other.fileMode ||
		len(state.consumerTargets) != len(other.consumerTargets) {
		return false
	}
	for index := range state.consumerTargets {
		if state.consumerTargets[index] != other.consumerTargets[index] {
			return false
		}
	}
	return true
}
