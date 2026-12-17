package recover

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/execute/managementrelease"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/operationplan"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
)

func selectedManagementReleasePaths(paths daempaths.Paths) managementrelease.Paths {
	return managementrelease.Paths{
		State: paths.StatefilePath, Manifest: paths.ManifestPath, DefaultLock: paths.LockfilePath, RecoveryDir: paths.RecoveryDir,
		OutputRegistry: paths.OwnershipRegistryPath, CarrierRegistry: paths.CarrierClaimRegistryPath,
	}
}

func inspectManagementRelease(ctx context.Context, source journalinventory.ActiveJournal, paths daempaths.Paths, filesystem mutationfs.Reader, work rootedpath.PhysicalTraversalBudget) (journal.ManagementReleaseInspection, error) {
	budget, ok := work.(*physicalwork.Budget)
	if !ok || budget == nil {
		return journal.ManagementReleaseInspection{}, fmt.Errorf("management release inspection requires the recovery work allocation")
	}
	return managementrelease.InspectPublished(ctx, source, selectedManagementReleasePaths(paths), managementrelease.InspectionOptions{
		Filesystem: filesystem, Work: budget,
		RequireControlsWritable: managementReleaseControlProtection(paths, budget),
	})
}

func managementReleaseControlProtection(paths daempaths.Paths, budget *physicalwork.Budget) func(context.Context, []pathauthority.Exact) error {
	return func(ctx context.Context, controls []pathauthority.Exact) error {
		return ownershipstore.RequireWritableControls(ctx, paths.OwnershipRegistryPath, controls, physicalwork.MaximumPhysicalPathDepth, budget)
	}
}

func managementReleaseRecoveryFingerprint(paths daempaths.Paths, plan journal.ManagementReleaseRecoveryPlan, authority recoverygate.StateDirAuthority) (mutation.OperationFingerprint, error) {
	state, err := authority.IdentityFingerprint()
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	input := operationplan.ManagementReleaseRecoveryIdentityInput{
		RecoveryDir: paths.RecoveryDir, StatefilePath: paths.StatefilePath,
		OperationID: plan.OperationID(), Observation: plan.ObservationFingerprint(), StateDirIdentity: state,
	}
	return input.Fingerprint(), nil
}

func buildManagementReleaseRecoveryAuthority(paths daempaths.Paths, plan journal.ManagementReleaseRecoveryPlan, authority recoverygate.StateDirAuthority) (recoveryAuthorityEvidence, error) {
	builder, err := newRecoveryAuthorityBuilder(paths)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	state, err := authority.IdentityFingerprint()
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	if err := builder.AddFingerprintOnly(operationplan.FactStateDirIdentity, paths.StateDir, mutation.AccessShared, mutation.PathEffectDirectoryEntry, state); err != nil {
		return recoveryAuthorityEvidence{}, err
	}

	marker, err := fileset.FileSetAuthorityPath(paths.StateDir)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	if err := builder.AddLogicalPair(paths.StateDir, mutation.AccessShared, mutation.AccessShared); err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	for _, path := range []string{paths.RecoveryDir, paths.StatefilePath, marker} {
		if err := builder.AddLogicalPair(path, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}

	release, ok := plan.Source().Record().ManagementRelease()
	if !ok {
		return recoveryAuthorityEvidence{}, fmt.Errorf("management release recovery requires its recorded metadata scope")
	}
	controls := plan.LocalControls()
	stateDecision := plan.Inspection().State
	if _, present := release.Outputs(); present {
		if err := builder.AddLogicalPair(paths.OwnershipRegistryPath, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	} else if len(controls) != 0 || stateDecision.Writes() {
		if err := builder.AddLogicalPair(paths.OwnershipRegistryPath, mutation.AccessShared, mutation.AccessShared); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}
	if _, present := release.Carriers(); present {
		if err := builder.AddLogicalPair(paths.CarrierClaimRegistryPath, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}

	// State already has a logical lease. Keep logical names separate from
	// the qualified entries a rollback may write.
	for _, control := range controls {
		if control.Role == journalrecord.ReleaseState {
			continue
		}
		if err := builder.AddLogicalPair(control.LogicalPath, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}
	for _, control := range controls {
		if !control.Target.Write {
			continue
		}
		if err := builder.AddDocumentWritePair(control.Target.Path, "metadata", "project"); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}

	if stateDecision.Writes() {
		if err := builder.AddDocumentWritePair(stateDecision.Path, "metadata", "project"); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}

	compiled := builder.Compile()
	domains, err := recoverygate.LowerDomainSteps(compiled.DomainSteps())
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	fingerprint, err := operationplan.RecoverAuthorityFingerprint(compiled)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	return recoveryAuthorityEvidence{
		domains: domains, documentWriteRequests: compiled.DocumentWriteRequests(), authorityFingerprint: fingerprint,
	}, nil
}

func executeManagementReleaseRecovery(ctx context.Context, plan journal.ManagementReleaseRecoveryPlan, paths daempaths.Paths, filesystem mutationfs.Store, work rootedpath.PhysicalTraversalBudget, validate func(context.Context) error) error {
	budget, ok := work.(*physicalwork.Budget)
	if !ok || budget == nil {
		return fmt.Errorf("management release recovery requires the recovery work allocation")
	}
	if err := validate(ctx); err != nil {
		return err
	}
	protection := managementReleaseControlProtection(paths, budget)
	return managementrelease.RecoverPublished(ctx, plan, selectedManagementReleasePaths(paths), managementrelease.Options{
		Filesystem: filesystem, Work: budget,
		RequireControlsWritable: func(ctx context.Context, controls []pathauthority.Exact) error {
			if err := validate(ctx); err != nil {
				return err
			}
			return protection(ctx, controls)
		},
	})
}
