package apply

import (
	"context"
	"fmt"
	"slices"

	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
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

func outputConflicts(assessment readiness.Assessment, resolve liveobserve.DestinationResolver, boundary conflictDiscovery) ([]DeferredOutput, error) {
	conflicts, err := assessment.OutputConflicts(resolve, hookcodec.RecordedAssetPaths)
	if err != nil {
		return nil, err
	}
	var deferred []DeferredOutput
	for _, conflict := range conflicts {
		deferred = append(deferred, DeferredOutput{OutputConflict: conflict, Late: boundary == newConflicts})
	}
	return deferred, nil
}

func deferOutputProjections(deferred []DeferredOutput) (reconcile.SelectedProjections, error) {
	subjects := make([]topology.SubjectID, 0, len(deferred))
	for _, row := range deferred {
		subjects = append(subjects, row.Decision.Subject())
	}
	slices.SortFunc(subjects, topology.CompareSubjectID)
	return reconcile.NewExcludedProjections(slices.Compact(subjects))
}
