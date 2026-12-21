package nativeoperation

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/claimoperation"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"

	"github.com/isty2e/daem/internal/effect/execute/registrysettlement"

	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output/ownership"
)

func prepareNativeOrdinaryRecovery(ctx context.Context, authority *operation, operation *journal.NativeRecoveryOperation, actions []hostmutation.RestorationAction) (*hostmutation.Restoration, error) {
	plan := operation.Plan()
	if len(actions) == 0 {
		return nil, nil
	}
	if err := authority.setJournalExecutionBasis(plan.RecordFingerprint(), plan.ActiveJournalAuthority()); err != nil {
		return nil, err
	}
	for _, action := range actions {
		destination, err := hostmutation.ParseRestorationDestination(action.Scope, action.Destination)
		if err != nil {
			return nil, err
		}
		if err := authority.destinations.Bind(action.Scope, destination); err != nil {
			return nil, err
		}
	}
	if err := authority.hostBackups().Prepare(ctx, plan.OperationDir(), hostmutation.RestorationBackupRequests(actions), authority.journalBasis.ActiveAuthority()); err != nil {
		return nil, err
	}
	return authority.hostMutation().StageRestoration(ctx, authority.physicalWorkBudget, authority.control, authority.hostBackups(), actions, operation.Codecs())
}

func executeNativeOrdinaryRecovery(ctx context.Context, restoration *hostmutation.Restoration, authority *operation, operation *journal.NativeRecoveryOperation, store ownershipmutation.RegistryStore, semanticGuard func(context.Context) error, gate applyprogram.VisibilityGate) error {
	releaseCheck, err := authority.control.InstallNativeCheck(semanticGuard)
	if err != nil {
		return err
	}
	defer releaseCheck()
	transitions, err := operation.Plan().OrdinaryClaimTransitions()
	if err != nil {
		return err
	}
	intents, err := operation.Plan().OrdinaryProvisionalAcquires()
	if err != nil {
		return err
	}
	reader := func(ctx context.Context) (ownership.Registry, error) {
		initial := operation.InitialAssessment()
		registry, err := registrysettlement.Read(ctx, operation, initial, store)
		if err != nil {
			return ownership.Registry{}, err
		}
		return initial.RestorationRegistry(registry), nil
	}
	guard := claimoperation.RestorationGuard(operation.Owner().Key(), transitions, intents, reader, authority.generalTraversalPhase)
	return restoration.Execute(ctx, authority.generalExecutionWorkBudget, func(int) error { return semanticGuard(ctx) }, guard, gate)
}

func (authority *operation) beginJointGeneralRecoveryExecution() error {
	if authority == nil || authority.physicalWorkBudget == nil || authority.generalExecutionWorkBudget != nil {
		return fmt.Errorf("joint recovery requires its original unused host execution allocation")
	}
	host, err := authority.physicalWorkBudget.BeginGeneralExecutionRetainingControl()
	if err != nil {
		return err
	}
	if err := authority.generalTraversalPhase.Advance(authority.physicalWorkBudget, host); err != nil {
		return err
	}
	authority.generalExecutionWorkBudget = host
	return nil
}
