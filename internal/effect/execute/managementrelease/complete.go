package managementrelease

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
)

// ExecutePublished commits the selected local files, settles ownership and
// retires the published journal under the caller's unchanged leases.
func ExecutePublished(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options, files []fileset.FileTarget) error {
	return completeRelease(ctx, source, paths, options, func(operation *operation) error {
		return operation.commitLocal(ctx, files)
	})
}

// RecoverPublished settles the selected active operation without rebuilding it
// from the current manifest. A prepared retirement has only read and cleanup
// authority and cannot reopen the local or registry effects.
func RecoverPublished(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options) error {
	return completeRelease(ctx, source, paths, options, nil)
}

func completeRelease(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options Options, fresh func(*operation) error) (resultErr error) {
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
		if err := fresh(operation); err != nil {
			return err
		}
	}

	phase, err := operation.settle(ctx)
	if err != nil {
		return err
	}
	if fresh != nil && phase != fileset.CommitPointAfter {
		return fmt.Errorf("management release did not retain its local commit")
	}
	return retiring.RetireSettled(ctx, phase)
}

func (operation *operation) verifyTerminal(ctx context.Context) (_ fileset.CommitPointPhase, resultErr error) {
	phase, err := operation.rename.ObserveSettled(ctx, operation.stateDir)
	if err != nil {
		return "", err
	}
	if err := operation.requireSettledState(ctx, phase); err != nil {
		return "", err
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	switch phase {
	case fileset.CommitPointBefore:
		return phase, stores.requireBefore(ctx)
	case fileset.CommitPointAfter:
		return phase, stores.qualify(ctx, true, true)
	default:
		return "", fmt.Errorf("retiring management release has no settled phase")
	}
}
