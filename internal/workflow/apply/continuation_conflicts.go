package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// applyContinuationConflicts retains the invocation's approved deferrals and
// distinguishes unstarted work from already settled native outputs.
type applyContinuationConflicts struct {
	policy    ConflictPolicy
	approved  []DeferredOutput
	initial   int
	authorize ConflictAuthorizer
	settled   map[topology.SubjectID]struct{}
}

func newApplyContinuationConflicts(input CommandInput, authorize ConflictAuthorizer) *applyContinuationConflicts {
	if input.ConflictPolicy == StrictConflicts {
		return nil
	}
	return &applyContinuationConflicts{
		policy: input.ConflictPolicy, approved: input.deferredOutputs, initial: len(input.deferredOutputs),
		authorize: authorize, settled: make(map[topology.SubjectID]struct{}),
	}
}

func (conflicts *applyContinuationConflicts) applyTo(request CommandInput) CommandInput {
	if conflicts != nil {
		request.ConflictPolicy = conflicts.policy
		request.deferredOutputs = conflicts.approved
		request.conflictDiscovery = newConflicts
	}
	return request
}

func (conflicts *applyContinuationConflicts) recordSettlement(prepared effectpreparation.NativeApplyStatePreparation) {
	if conflicts == nil {
		return
	}
	record := func(subject topology.SubjectID) { conflicts.settled[subject] = struct{}{} }
	for _, effect := range prepared.ManagedPathEffects() {
		record(effect.Subject())
	}
	for _, document := range prepared.AggregateEffects() {
		for _, effect := range document.SubjectEffects() {
			record(effect.Subject())
		}
	}
	for _, action := range prepared.Narrowings() {
		record(action.Baseline().Subject())
		record(action.SourceContract().SubjectID())
		for _, contribution := range action.DesiredContributions() {
			record(contribution.SubjectID())
		}
	}
	for _, adoption := range prepared.WholeAdoptions() {
		record(adoption.RecordEffect().Subject())
		for _, previous := range adoption.RetiredKeys() {
			record(previous.Subject())
		}
	}
}

// selection projects the existing suffix reservation, so it includes only
// deferrals made after the reservation was compiled.
func (conflicts *applyContinuationConflicts) selection(fresh commandPlan) (reconcile.SelectedProjections, error) {
	if conflicts == nil {
		return reconcile.SelectedProjections{}, nil
	}
	return deferOutputProjections(fresh.result.DeferredOutputs[conflicts.initial:])
}

func (conflicts *applyContinuationConflicts) bind(
	shape *nativeoperation.NativeManagedSuffixShape,
	input nativeoperation.NativeApplyInput,
	fresh commandPlan,
) (applyprogram.Plan, error) {
	selected, err := conflicts.selection(fresh)
	if err != nil {
		return applyprogram.Plan{}, err
	}
	return shape.BindSelected(input, selected)
}

func (conflicts *applyContinuationConflicts) accept(ctx context.Context, fresh commandPlan, disclosed bool) (reobserve bool, err error) {
	all := fresh.result.DeferredOutputs
	newly := all[len(conflicts.approved):]
	for _, row := range newly {
		if _, settled := conflicts.settled[row.Decision.Subject()]; settled {
			return false, staleApplyError(disclosed, fmt.Errorf("a previously applied output now conflicts"))
		}
	}
	if conflicts.policy == OfferConflicts {
		if conflicts.authorize == nil {
			return false, staleApplyError(disclosed, nil)
		}
		choice, err := conflicts.authorize(ctx, slices.Clone(newly))
		if err != nil {
			return false, fmt.Errorf("confirm newly deferred outputs: %w", err)
		}
		switch choice {
		case DeferShownConflicts:
		case IgnoreNewConflicts:
			conflicts.policy = IgnoreConflicts
		case StopForConflicts:
			return false, context.Canceled
		default:
			return false, fmt.Errorf("unknown conflict choice")
		}
		reobserve = true
	}

	conflicts.approved = all
	return reobserve, nil
}
