package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// ConflictPolicy is the invocation's permission to defer ordinary output conflicts.
// OfferConflicts requires terminal approval of the resulting plan before execution.
type ConflictPolicy uint8

const (
	StrictConflicts ConflictPolicy = iota
	OfferConflicts
	IgnoreConflicts
)

// ConflictChoice applies to the displayed new conflicts, or to all later ones.
type ConflictChoice uint8

const (
	StopForConflicts ConflictChoice = iota
	DeferShownConflicts
	IgnoreNewConflicts
)

type ConflictAuthorizer func(context.Context, []DeferredOutput) (ConflictChoice, error)

// DeferredOutput retains the diagnosis independently of the executable plan.
type DeferredOutput struct {
	reconcile.OutputConflict
	Late bool
}

func (policy ConflictPolicy) validate(input CommandInput) error {
	switch policy {
	case StrictConflicts:
		return nil
	case OfferConflicts, IgnoreConflicts:
		if len(input.NamedSelection.resources) == 0 && input.ExpectedFingerprint == "" && input.nativeReplacement == nil {
			return nil
		}
		return fmt.Errorf("conflict deferral cannot be combined with exact selection or preview approval")
	default:
		return fmt.Errorf("unknown apply conflict policy")
	}
}

type conflictDiscovery uint8

const (
	fixedDeferrals conflictDiscovery = iota
	initialConflicts
	newConflicts
)

func (input CommandInput) requalifyHookAssetsFrom(approved commandPlan) CommandInput {
	if input.conflictDiscovery == newConflicts {
		input.approvedHookAssets = approved.assessment.HookAssetSettlements()
	}
	return input
}

func (input CommandInput) outputConflicts(assessment readiness.Assessment, selection reconcile.SelectedProjections) []DeferredOutput {
	var deferred []DeferredOutput
	for _, conflict := range assessment.OutputConflicts(input.approvedHookAssets, selection) {
		deferred = append(deferred, DeferredOutput{OutputConflict: conflict, Late: input.conflictDiscovery == newConflicts})
	}
	return deferred
}

func deferOutputProjections(deferred []DeferredOutput) (reconcile.SelectedProjections, error) {
	subjects := make([]topology.SubjectID, 0, len(deferred))
	for _, row := range deferred {
		subjects = append(subjects, row.Decision.Subject())
		// A single relocation decision can consume a second projection.
		if path, ok := row.Decision.ManagedPath(); ok {
			if previous, ok := path.PreviousState(); ok && previous.Subject() != path.Subject() {
				subjects = append(subjects, previous.Subject())
			}
		}
	}
	slices.SortFunc(subjects, topology.CompareSubjectID)
	return reconcile.NewExcludedProjections(slices.Compact(subjects))
}
