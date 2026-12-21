package managementrelease

import (
	"context"
	"errors"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
)

// RecoverPublished settles the qualified release without choosing a different
// direction or rebuilding it from the current manifest.
func RecoverPublished(ctx context.Context, plan recoveryoperation.ManagementReleaseRecoveryPlan, paths Paths, options Options) error {
	return completeRelease(ctx, plan.Source(), plan.Inspection(), paths, options, nil)
}

func completeRelease(ctx context.Context, source journalinventory.ActiveJournal, approved recoveryoperation.ManagementReleaseInspection, paths Paths, options Options, fresh *Progress) (resultErr error) {
	operation, err := openOperation(ctx, source, paths, options)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.close(), ctx.Err()) }()
	if err := options.Work.AdmitRemovalDemands(recovery.RemovalDemandSet{}); err != nil {
		return err
	}
	retiring, err := recoveryoperation.PrepareManagementReleaseRetirement(ctx, operation.source, options.Filesystem, options.Work)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, retiring.Close()) }()
	if fresh != nil {
		if err := operation.commitState(ctx, options.Filesystem, fresh); err != nil {
			return err
		}
	}

	if err := operation.settleStateRelease(ctx, approved, options.Filesystem, fresh); err != nil {
		return err
	}
	if err := retiring.RetireSettled(ctx, approved.Phase); err != nil {
		return err
	}
	if fresh != nil {
		fresh.phase = retired
	}
	return nil
}
