package projection

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
)

type NativeWholeAdoptionInput struct {
	Source                 lock.LockedSubjectContract
	Settings               setting.Control
	Current                observe.ManagedPathEvidence
	Participants           observe.NativeDocumentParticipants
	ManageUnmanagedMatches bool
}

// NativeWholeAdoptionPlan keeps a source-bound Record and its state-only key
// retirements together. Blocked classification never consumes prior subjects.
type NativeWholeAdoptionPlan struct {
	decision    reconcile.ManagedPathDecision
	retired     []topology.SubjectID
	initialized bool
}

func (plan NativeWholeAdoptionPlan) Validate() error {
	if !plan.initialized {
		return fmt.Errorf("native whole adoption plan is required")
	}
	return nil
}

func (plan NativeWholeAdoptionPlan) Decision() reconcile.ManagedPathDecision { return plan.decision }

func (plan NativeWholeAdoptionPlan) RetiredSubjects() []topology.SubjectID {
	return slices.Clone(plan.retired)
}

func BuildNativeWholeAdoption(ctx context.Context, input NativeWholeAdoptionInput) (NativeWholeAdoptionPlan, error) {
	if ctx == nil {
		return NativeWholeAdoptionPlan{}, fmt.Errorf("native whole adoption context is required")
	}
	if err := ctx.Err(); err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	if err := input.Participants.Validate(); err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	placement, native := input.Source.AgentConfigPlacement()
	materialized, supplied := input.Source.MaterializedFileIdentity()
	fileUse, file := input.Source.ExactFileUse()
	if !native || !supplied || !file || fileUse.Scope() != placement.Scope() {
		return NativeWholeAdoptionPlan{}, fmt.Errorf("native whole adoption requires its actual whole-file source")
	}
	projection, err := lock.NewAgentConfigDocumentSubjectContract(input.Source.EntityID(), placement)
	if err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	expected, err := NewManagedPathExpectation(projection)
	if err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	facts := expected.decisionInput()
	facts.DesiredHash = materialized.ContentHash()
	facts.DesiredFileMode = managedFileDesiredMode(facts.PermissionPolicy, facts.DesiredFileMode, fileUse.Executable())
	facts.LiveHash, facts.LiveFileMode = input.Current.ContentHash(), input.Current.FileMode()
	if input.Current.Subject() != facts.Subject || input.Current.Destination() != facts.Destination {
		return NativeWholeAdoptionPlan{}, fmt.Errorf("native whole source and current document are not correlated")
	}
	document, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	if !slices.Contains(input.Participants.Aliases(), document) {
		return NativeWholeAdoptionPlan{}, fmt.Errorf("native whole source has no observed document alias")
	}
	block := func(reason reconcile.ActionReason, detail string) (NativeWholeAdoptionPlan, error) {
		decision, err := newManagedPathBlocked(facts, reason, detail).canonical()
		if err != nil {
			return NativeWholeAdoptionPlan{}, err
		}
		if err := ctx.Err(); err != nil {
			return NativeWholeAdoptionPlan{}, err
		}
		return NativeWholeAdoptionPlan{decision: decision, initialized: true}, nil
	}
	if denial := input.Settings.Widen(facts.Subject, document, input.Participants); denial.Reason != "" {
		return block(denial.Reason, denial.Detail)
	}
	retired := input.Participants.BeforeSubjects()
	if !input.Current.Exists() {
		return block(reconcile.ReasonDriftedOutput, "native whole adoption requires an existing document; it cannot create a replacement")
	}
	decision, err := reconcileUnmanagedPath(facts, input.Current, input.ManageUnmanagedMatches, nil).canonical()
	if err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	if decision.Kind() != reconcile.ManagedPathRecord && !decision.IsBlocked() {
		return NativeWholeAdoptionPlan{}, fmt.Errorf("native widening cannot become a host mutation")
	}
	if decision.Kind() != reconcile.ManagedPathRecord {
		retired = nil
	}
	if err := ctx.Err(); err != nil {
		return NativeWholeAdoptionPlan{}, err
	}
	return NativeWholeAdoptionPlan{decision: decision, retired: retired, initialized: true}, nil
}
