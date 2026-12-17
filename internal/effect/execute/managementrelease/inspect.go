package managementrelease

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
)

// InspectPublished classifies one selected active release without changing its
// files, registry entries or retirement evidence. Execution qualifies it again.
func InspectPublished(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options InspectionOptions) (_ recoveryoperation.ManagementReleaseInspection, resultErr error) {
	var inspected recoveryoperation.ManagementReleaseInspection
	operation, err := observeOperation(ctx, source, paths, options)
	if err != nil {
		return inspected, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.close()) }()
	if _, bound := operation.release.StateStorage(); bound {
		return operation.inspectStateRelease(ctx)
	}
	inspected.Retiring = operation.retiring
	if operation.retiring {
		inspected.Phase, err = operation.verifyTerminal(ctx)
		return inspected, err
	}

	cleanup, err := operation.rename.InspectCleanup(ctx, operation.stateDir)
	if err != nil {
		return inspected, err
	}
	var controls qualifiedControls
	var pending bool
	if cleanup.Phase() == "" {
		controls, pending, err = operation.pendingLocalRecovery(ctx)
		if err != nil {
			return inspected, err
		}
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return inspected, err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	if cleanup.Phase() != "" {
		inspected.Cleanup, inspected.Phase = cleanup, cleanup.Phase()
		if err := operation.requireSettledState(ctx, inspected.Phase); err != nil {
			return inspected, err
		}
		return inspected, stores.requireBefore(ctx)
	}
	if pending {
		disposition, err := operation.rename.InspectRecovery(ctx, operation.stateDir, controls.targets())
		if err != nil {
			return inspected, err
		}
		switch disposition {
		case fileset.RecoveryRollback:
			inspected.Phase = fileset.CommitPointBefore
		case fileset.RecoveryFinalize:
			inspected.Phase = fileset.CommitPointAfter
		default:
			return inspected, fmt.Errorf("management release has no selected file-set disposition")
		}
		inspected.Disposition, inspected.Controls = disposition, controls
		return inspected, stores.requireBefore(ctx)
	}

	inspected.Phase, err = operation.rename.ObserveSettled(ctx, operation.stateDir)
	if err != nil {
		return inspected, err
	}
	if err := operation.requireSettledState(ctx, inspected.Phase); err != nil {
		return inspected, err
	}
	return inspected, stores.qualify(ctx, inspected.Phase == fileset.CommitPointAfter, false)
}
