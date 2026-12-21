package nativeoperation

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"

	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"

	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
)

// SettlementError keeps the original apply failure distinct from the failed
// recovery attempt. Both causes participate in ordinary error classification.
type SettlementError struct {
	Apply    error
	Recovery error
}

func (failure *SettlementError) Error() string {
	return errors.Join(failure.Apply, failure.Recovery).Error()
}
func (failure *SettlementError) Unwrap() []error { return []error{failure.Apply, failure.Recovery} }

func settleNativeApplyFailure(ctx context.Context, primary error, input NativeApplyInput, options execute.ApplyOptions, authority *operation, store ownershipmutation.RegistryStore, captured journalpublication.CapturedNativeJournal, retiring *journal.NativeJournalRetirement, execution *applyprogram.Execution, result *ApplyResult) (resultErr error) {
	if err := execution.HandoffGuardedRecovery(); err != nil {
		return &SettlementError{Apply: primary, Recovery: err}
	}
	recoveryCtx := context.WithoutCancel(ctx)
	refuse := func(err error) error {
		return &SettlementError{Apply: primary, Recovery: fmt.Errorf("automatic native settlement did not complete; preserve recovery evidence and run daem recover --dry-run: %w", err)}
	}
	if err := captured.Validate(); err != nil {
		return refuse(err)
	}
	var err error
	input.Codecs, input.StateCodec, input.StatefileCodec, err = input.RecoveryCodecs(recoveryCtx)
	if err != nil {
		return refuse(err)
	}
	if input.StateCodec == nil || input.StatefileCodec.IsZero() {
		return refuse(fmt.Errorf("native settlement requires journal and statefile codecs"))
	}
	if !captured.BeforeState().Equal(input.Preparation.BeforeState()) || !captured.AfterState().Equal(input.Preparation.AfterState()) {
		return refuse(fmt.Errorf("native settlement differs from its complete containing operation"))
	}
	operation, err := journal.OpenCapturedNativeRecovery(recoveryCtx, captured, input.StateCodec, input.StatefileCodec, authority.capturedRoot, input.Budget, journalqualification.NativeRecoveryOptions{
		Filesystem: input.Filesystem, OperationAuthority: authority.journalEntries.Directory(), Registry: store, Codecs: input.Codecs,
		State: func(ctx context.Context) (durable.Snapshot, error) {
			return authority.projectStatefile.Read(ctx, input.StatefileCodec, input.Budget)
		},
	})
	if err != nil {
		return refuse(err)
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	assessment := operation.InitialAssessment()
	if !assessment.CleanBefore() && !assessment.CleanAfter() && !assessment.RequiresRollback() && !assessment.RequiresFinalization() {
		return refuse(fmt.Errorf("native settlement has no admitted observed phase"))
	}
	if retiring != nil {
		if err := retiring.BindRecoveryOperation(operation); err != nil {
			return refuse(err)
		}
	}
	prepared, err := compileNativeRecoverySchedule(operation)
	if err != nil {
		return refuse(err)
	}
	err = executeNativeRecoveryOperation(recoveryCtx, operation, authority, store, execute.RecoveryOptions{
		Filesystem: input.Filesystem, Resolver: input.Resolver, OwnershipRegistryBinder: input.OwnershipRegistryBinder, StateCodec: input.StateCodec, Codecs: input.Codecs,
		ValidateBeforeEffects: func(ctx context.Context, _ mutation.PhysicalAuthoritySet) error {
			return options.ValidateCompensation(ctx)
		},
		ValidateVisibilityAuthority: options.ValidateCompensation,
		AcceptVisibilityChanges:     options.AcceptCompensationVisibility,
	}, retiring, prepared)
	if err != nil {
		return refuse(err)
	}
	result.State, result.StatePath = operation.ObservedState(), input.Paths.StatefilePath
	if result.State.Equal(input.Preparation.AfterState()) {
		result.ActionCount = input.Preparation.ActionCount()
		return fmt.Errorf("%w; committed native state finalized without replaying host writes", primary)
	}
	result.ActionCount = 0
	return applyprogram.NewRollbackError(primary, nil)
}
