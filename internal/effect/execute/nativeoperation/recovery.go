package nativeoperation

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/documentmutation"
	"github.com/isty2e/daem/internal/effect/execute/hostmutation"
	"github.com/isty2e/daem/internal/effect/execute/registrysettlement"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output/ownership"
)

// ExecuteNativeRecovery reopens the exact disclosed native16 operation. The
// containing workflow retains leases and last-safe-point visibility ownership.
func ExecuteNativeRecovery(ctx context.Context, plan journal.NativeRecoveryPlan, paths execute.Paths, load journal.PlanLoadOptions, options execute.RecoveryOptions) (resultErr error) {
	if ctx == nil || options.Filesystem == nil || options.ValidateBeforeEffects == nil || options.AcceptVisibilityChanges == nil || options.OwnershipRegistryBinder == nil || load.NativeDocuments == nil {
		return fmt.Errorf("native recovery requires its selected dependencies and containing authority")
	}
	operation, err := journal.OpenNativeRecovery(ctx, paths.JournalPaths(), plan, load)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	budget := operation.Budget()
	authority, err := newOperation(paths, operation.ManifestRoot(), options.Resolver, options.Filesystem, budget)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, authority.close()) }()
	if err := authority.bindProjectStatefile(paths.ManifestRoot, paths.StatefilePath); err != nil {
		return err
	}
	if err := authority.bindRecoveryJournal(paths.ManifestRoot, plan.OperationDir()); err != nil {
		return err
	}
	store, err := authority.bindOwnershipRegistry(paths.OwnershipRegistryPath, options.OwnershipRegistryBinder)
	if err != nil {
		return err
	}
	return executeNativeRecoveryOperation(ctx, operation, authority, store, options, nil)
}

func executeNativeRecoveryOperation(ctx context.Context, operation *journal.NativeRecoveryOperation, authority *operation, store ownershipmutation.RegistryStore, options execute.RecoveryOptions, retiring *journal.NativeJournalRetirement) (resultErr error) {
	budget, plan := operation.Budget(), operation.Plan()
	hostActions, err := hostmutation.RestorationActionsFor(plan.OrdinaryRollbackActions(), plan.StatefileBefore())
	if err != nil {
		return err
	}
	if plan.HasErrors() {
		return fmt.Errorf("joint recovery has blocked or unavailable cleanup evidence")
	}
	aliases, err := plan.DocumentAliases()
	if err != nil {
		return err
	}
	for index := range aliases {
		requests, err := plan.DocumentAuthorityRequests(index)
		if err != nil {
			return err
		}
		for _, request := range requests {
			if !slices.Contains(authority.physicalAuthorityRequests, request) {
				authority.physicalAuthorityRequests = append(authority.physicalAuthorityRequests, request)
			}
		}
	}
	requests, err := operation.OrdinaryPhysicalAuthorityRequests()
	if err != nil {
		return err
	}
	for _, request := range requests {
		if !slices.Contains(authority.physicalAuthorityRequests, request) {
			authority.physicalAuthorityRequests = append(authority.physicalAuthorityRequests, request)
		}
	}
	initial := operation.InitialAssessment()
	registryScope, err := operation.RegistryScope()
	if err != nil {
		return err
	}
	if !initial.CleanBefore() && !initial.CleanAfter() && !initial.RequiresRollback() && !initial.RequiresFinalization() {
		return fmt.Errorf("native recovery has no admitted execution phase")
	}
	stateReader := func(ctx context.Context) (durable.Snapshot, error) {
		return authority.projectStatefile.Read(ctx, operation.StatefileCodec(), budget)
	}
	semanticGuard := func(ctx context.Context) error {
		state, err := stateReader(ctx)
		if err != nil || !state.Equal(operation.ObservedState()) {
			return errors.Join(fmt.Errorf("joint recovery state changed before restoration"), err)
		}
		registry, err := registrysettlement.Read(ctx, operation, initial, store)
		if err != nil {
			return errors.Join(fmt.Errorf("joint recovery Registry changed before restoration"), err)
		}
		if err := registryScope.RequireWritable(registry); err != nil {
			return err
		}
		if same, err := registryScope.Matches(operation.ObservedRegistry(), registry); err != nil || !same {
			return errors.Join(fmt.Errorf("joint recovery Registry scope changed before restoration"), err)
		}
		if initial.RequiresRollback() {
			return initial.RecheckDocumentRestoration(registry)
		}
		return nil
	}
	observe := func() (journalqualification.NativeRecoveryAssessment, error) {
		state, err := stateReader(ctx)
		if err != nil || !state.Equal(operation.ObservedState()) {
			return journalqualification.NativeRecoveryAssessment{}, errors.Join(fmt.Errorf("native recovery state changed during settlement"), err)
		}
		return operation.Assess(ctx, journalqualification.NativeRecoveryOptions{Filesystem: options.Filesystem, OperationAuthority: authority.journalEntries.Directory(), State: stateReader, Registry: store, Codecs: operation.Codecs()})
	}
	beforeEffect := func() error {
		set, err := authority.physicalAuthority()
		if err != nil {
			return err
		}
		return options.ValidateBeforeEffects(ctx, set)
	}
	afterEffect := func() error { return options.AcceptVisibilityChanges(ctx) }
	if err := beforeEffect(); err != nil {
		return err
	}
	if err := prepareNativeRecoveryRemovals(ctx, authority, operation, hostActions); err != nil {
		return err
	}
	ordinary, err := prepareNativeOrdinaryRecovery(ctx, authority, operation, hostActions)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, ordinary.Cleanup(context.WithoutCancel(ctx))) }()
	if retiring == nil {
		retiring, err = operation.PrepareRetirement(ctx, options.Filesystem)
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, retiring.Close()) }()
	emptyBindings, err := ownership.NewDocumentBindingConvergence(nil)
	if err != nil {
		return err
	}
	if err := beforeEffect(); err != nil {
		return err
	}
	intents, err := plan.RemovalIntents()
	if err != nil {
		return err
	}
	discharged, err := authority.removals.CleanupIntents(ctx, intents, operation.UsesCapturedRemovalReservations(), plan.CleanupReady)
	if err != nil {
		return err
	}
	if ordinary != nil {
		if err := budget.ConcludeCleanupLifecycle(); err != nil {
			return err
		}
	}
	if err := afterEffect(); err != nil {
		return err
	}

	validateHostWrite := func(ctx context.Context) error {
		if err := beforeEffect(); err != nil {
			return err
		}
		if options.ValidateVisibilityAuthority != nil {
			if err := options.ValidateVisibilityAuthority(ctx); err != nil {
				return err
			}
		}
		return semanticGuard(ctx)
	}
	if initial.RequiresRollback() {
		for _, document := range operation.Documents() {
			if !document.Restoration().Changed() {
				continue
			}
			if err := validateHostWrite(ctx); err != nil {
				return err
			}
			destination, err := nativeRecoveryDestination(ctx, authority.destinations, document, budget)
			if err != nil {
				return err
			}
			current, mode := document.Current()
			writer := documentmutation.New(authority.destinations, authority.filesystem, authority.removals, authority.physicalWorkBudget)
			outcome := writer.PublishRestoration(ctx, destination, document.Comparison().MaximumDocumentBytes(), current, mode, document.Restoration())
			if outcome.Err() != nil {
				return nativeRestoreFailure{applyprogram.RollbackFailure{Cause: outcome.Err()}}
			}
			if err := afterEffect(); err != nil {
				return err
			}
		}
	}
	if ordinary != nil {
		if err := authority.beginJointGeneralRecoveryExecution(); err != nil {
			return err
		}
		gate := applyprogram.NewVisibilityGate(validateHostWrite, options.AcceptVisibilityChanges)
		if err := executeNativeOrdinaryRecovery(ctx, ordinary, authority, operation, store, semanticGuard, gate); err != nil {
			return nativeRestoreFailure{applyprogram.RollbackFailure{Cause: err}}
		}
		if err := ordinary.Cleanup(context.WithoutCancel(ctx)); err != nil {
			return err
		}
	}

	if err := beforeEffect(); err != nil {
		return err
	}
	assessment, err := observe()
	if err != nil {
		return err
	}
	switch {
	case assessment.RequiresRollback(), assessment.CleanBefore():
		if err := registrysettlement.Converge(ctx, operation, assessment, store, assessment.RollbackClaims(), emptyBindings); err != nil {
			return nativeRestoreFailure{applyprogram.RollbackFailure{Cause: err}}
		}
	case assessment.RequiresFinalization(), assessment.CleanAfter():
		if err := registrysettlement.Converge(ctx, operation, assessment, store, assessment.FinalizeClaims(), assessment.FinalizeBindings()); err != nil {
			return err
		}
	default:
		return fmt.Errorf("native recovery metadata phase changed")
	}
	if err := afterEffect(); err != nil {
		return err
	}

	if !plan.CleanupReady(discharged) {
		return fmt.Errorf("joint removal cleanup obligations are not discharged")
	}
	final, err := observe()
	if err != nil {
		return err
	}
	if !final.CleanBefore() && !final.CleanAfter() {
		return fmt.Errorf("joint recovery is not clean enough to retire")
	}
	gate := nativeRetirementGate{RetirementExecution: journal.NewActiveRetirementExecution(), before: beforeEffect, after: afterEffect}
	return gate.Finish(retiring.ExecuteWithGate(ctx, final, &gate))
}

// Explicit recover treats a restore failure as its own cause; automatic apply
// settlement also needs to distinguish it from the triggering apply failure.
type nativeRestoreFailure struct{ applyprogram.RollbackFailure }

func (failure nativeRestoreFailure) Unwrap() error { return failure.Cause }

type nativeRetirementGate struct {
	*journal.RetirementExecution
	before, after func() error
}

func (gate *nativeRetirementGate) AdmitRetirementStep(step journal.RetirementExecutionStep) error {
	if err := gate.before(); err != nil {
		return err
	}
	return gate.RetirementExecution.AdmitRetirementStep(step)
}

func (gate *nativeRetirementGate) SettleRetirementStep(step journal.RetirementExecutionStep, succeeded bool) error {
	if err := gate.RetirementExecution.SettleRetirementStep(step, succeeded); err != nil {
		return err
	}
	if succeeded {
		switch step {
		case journal.RetirementStepPublishControl, journal.RetirementStepRetireActiveJournal, journal.RetirementStepAdvanceRecord, journal.RetirementStepCleanupResidue, journal.RetirementStepRetireControl, journal.RetirementStepCleanupGarbage:
			return gate.after()
		}
	}
	return nil
}
