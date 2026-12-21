package execute

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/execute/controlentry"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"

	"github.com/isty2e/daem/internal/effect/physicalwork"
)

func (authority *mutationAuthority) bindProjectStatefile(
	selectedRoot string,
	statefilePath string,
) error {
	if authority != nil && authority.projectStatefile != nil {
		return fmt.Errorf("project statefile authority is already bound")
	}
	if authority == nil {
		return fmt.Errorf("bind project statefile: %w", fmt.Errorf("project mutation authority is unavailable"))
	}
	selected, err := controlentry.BindStatefileEntry(authority.capturedRoot, selectedRoot, statefilePath, authority.filesystem, authority.generalTraversalPhase, authority.physicalWorkBudget)
	if err != nil {
		return err
	}
	authority.projectStatefile = selected
	return nil
}

func (authority *mutationAuthority) bindRecoveryJournal(
	selectedRoot string,
	operationDir string,
) error {
	if authority == nil {
		return fmt.Errorf("bind recovery journal: %w", fmt.Errorf("project mutation authority is unavailable"))
	}
	return authority.journalEntries.Bind(authority.capturedRoot, selectedRoot, operationDir, authority.generalTraversalPhase)
}

func (authority *mutationAuthority) captureJournalExecutionBasis(
	ctx context.Context,
	recordFingerprint string,
) error {
	if authority == nil || authority.filesystem == nil {
		return fmt.Errorf("recovery journal retirement authority is unavailable")
	}
	captured, err := journalinventory.CaptureActiveJournalAuthority(
		ctx,
		authority.filesystem,
		authority.journalEntries.Directory(),
	)
	if err != nil {
		return fmt.Errorf("capture active recovery journal authority: %w", err)
	}
	basis, err := journalinventory.NewExecutionBasis(recordFingerprint, captured)
	if err != nil {
		return fmt.Errorf("build recovery journal execution basis: %w", err)
	}
	authority.journalBasis = basis
	return nil
}

func (authority *mutationAuthority) setJournalExecutionBasis(
	recordFingerprint string,
	activeAuthority journalinventory.ActiveJournalAuthority,
) error {
	if authority == nil {
		return fmt.Errorf("recovery journal retirement authority is unavailable")
	}
	basis, err := journalinventory.NewExecutionBasis(recordFingerprint, activeAuthority)
	if err != nil {
		return err
	}
	authority.journalBasis = basis
	return nil
}

func (authority *mutationAuthority) validateJournalExecutionBasis(
	ctx context.Context,
	plan recovery.Plan,
	phase string,
) error {
	if authority == nil || authority.filesystem == nil {
		return fmt.Errorf("recovery journal retirement authority is unavailable")
	}
	if err := authority.journalBasis.Validate(); err != nil {
		return fmt.Errorf("recovery journal execution basis is unavailable: %w", err)
	}
	if err := journalinventory.ValidateActiveJournalAuthority(
		ctx,
		authority.filesystem,
		authority.journalEntries.Directory(),
		authority.journalBasis.ActiveAuthority(),
	); err != nil {
		return fmt.Errorf("active recovery journal changed %s: %w", phase, err)
	}
	return requireJournalAuthorityFingerprint(
		authority.journalBasis.RecordFingerprint(),
		plan,
		phase,
	)
}

func (authority *mutationAuthority) validateProjectSelection(selectedRoot string) error {
	if authority == nil || authority.capturedRoot == nil {
		return fmt.Errorf("project mutation authority is unavailable")
	}
	return authority.capturedRoot.ValidateSelectionBounded(
		selectedRoot,
		physicalwork.MaximumPhysicalPathDepth,
		authority.generalTraversalPhase,
	)
}

func (authority *mutationAuthority) retireActiveJournal(
	ctx context.Context,
	plan recovery.Plan,
) error {
	if authority == nil || authority.filesystem == nil {
		return fmt.Errorf("recovery journal retirement authority is unavailable")
	}
	if authority.preparedRetirement == nil {
		return fmt.Errorf("prepared recovery journal retirement is unavailable")
	}
	if err := authority.validateJournalExecutionBasis(ctx, plan, "before removal cleanup"); err != nil {
		return err
	}
	if err := authority.removals.BindPlan(plan); err != nil {
		return fmt.Errorf("validate complete removal authority before retirement: %w", err)
	}
	if plan.HasErrors() {
		return fmt.Errorf("recovery journal retirement requires an effect-admissible clean plan")
	}
	if classification := plan.Classification(); classification != recovery.ClassificationCleanBefore && classification != recovery.ClassificationCleanAfter {
		return fmt.Errorf("recovery journal retirement requires a clean classified plan")
	}

	structure, err := journal.CompileRetirementSchedule()
	if err != nil {
		return fmt.Errorf("compile active journal retirement schedule: %w", err)
	}
	if err := authority.preparedRetirement.AdvanceActiveBasis(ctx, plan, authority.journalBasis.ActiveAuthority()); err != nil {
		return fmt.Errorf("advance prepared journal retirement basis: %w", err)
	}
	if _, err := authority.removals.CleanupResidues(ctx, plan); err != nil {
		return fmt.Errorf("reconcile journaled removal residues before retirement: %w", err)
	}
	if err := authority.validateJournalExecutionBasis(ctx, plan, "before journal retirement"); err != nil {
		return err
	}
	if err := authority.control.Validate(ctx); err != nil {
		return err
	}

	execution := journal.NewRetirementExecution(structure)
	return execution.Finish(authority.preparedRetirement.ExecuteActiveWithGate(ctx, plan, execution))
}

func (authority *mutationAuthority) prepareActiveJournalRetirement(
	ctx context.Context,
	paths Paths,
	plan recovery.Plan,
	stateCodec durable.SnapshotCodec,
) error {
	if authority == nil || authority.filesystem == nil || authority.physicalWorkBudget == nil {
		return fmt.Errorf("recovery journal retirement authority is unavailable")
	}
	if authority.preparedRetirement != nil {
		return authority.preparedRetirement.RequireActivePlan(plan)
	}
	prepared, err := journal.PrepareActiveJournalRetirement(
		ctx,
		plan,
		authority.journalBasis.ActiveAuthority(),
		paths.RecoveryDir,
		physicalwork.MaximumPhysicalPathDepth,
		authority.physicalWorkBudget,
		authority.filesystem,
		stateCodec,
	)
	if err != nil {
		return err
	}
	authority.preparedRetirement = prepared
	return nil
}
