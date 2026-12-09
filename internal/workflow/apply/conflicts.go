package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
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
	Decision  reconcile.Decision
	Late      bool
	Dependent bool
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

func outputConflicts(assessment readiness.Assessment, boundary conflictDiscovery) []DeferredOutput {
	result := assessment.Reconciliation
	decisions := result.Decisions()
	conflicted := make(map[topology.SubjectID]struct{})
	var unavailable map[aggregate.DocumentCodecKey]struct{}
	for _, failure := range assessment.AggregateFailures {
		switch failure.Reason() {
		case aggregate.CodecFailureDocumentMalformed, aggregate.CodecFailureDuplicateKey,
			aggregate.CodecFailureSelectedShapeUnsupported, aggregate.CodecFailurePreservationUndefined:
		default:
			if !failure.ReadUnavailable() {
				continue
			}
		}
		if unavailable == nil {
			unavailable = make(map[aggregate.DocumentCodecKey]struct{})
		}
		unavailable[failure.DocumentCodecKey()] = struct{}{}
	}

	// A declaration changing placement or ownership is a single unit. Deferring
	// its old placement cannot independently authorize publishing a new one.
	type placements struct {
		first  nativeConflictPlacement
		moving bool
	}
	byConfig := make(map[entity.ID]placements)
	conflictedConfigs := make(map[entity.ID]struct{})
	for _, decision := range decisions {
		id, place, config := nativeConflictIdentity(decision)
		if config {
			seen, present := byConfig[id]
			if present {
				seen.moving = seen.moving || seen.first != place
			} else {
				seen.first = place
			}
			byConfig[id] = seen
		}
		if isOutputConflict(decision, unavailable) {
			conflicted[outputSubject(decision)] = struct{}{}
			if config {
				conflictedConfigs[id] = struct{}{}
			}
		}
	}

	// Members of a single codec projection share its composition. Document
	// siblings with independent projection contracts need not be deferred.
	coupled := make(map[topology.SubjectID]struct{})
	for _, document := range result.Aggregates() {
		for _, projection := range document.Projections() {
			subjects := projection.Subjects()
			if slices.ContainsFunc(subjects, func(subject topology.SubjectID) bool {
				_, blocked := conflicted[subject]
				return blocked
			}) {
				for _, subject := range subjects {
					coupled[subject] = struct{}{}
				}
			}
		}
	}
	var conflicts []DeferredOutput
	for _, decision := range decisions {
		subject := outputSubject(decision)
		_, blocked := conflicted[subject]
		_, sharedProjection := coupled[subject]
		id, _, _ := nativeConflictIdentity(decision)
		_, movingConflict := conflictedConfigs[id]
		sharedPlacement := movingConflict && byConfig[id].moving
		if blocked || sharedProjection || sharedPlacement {
			conflicts = append(conflicts, DeferredOutput{Decision: decision, Late: boundary == newConflicts, Dependent: !blocked})
		}
	}
	return conflicts
}

type nativeConflictPlacement struct {
	target target.Target
	scope  target.Scope
	path   output.Destination
	whole  bool
}

func nativeConflictIdentity(decision reconcile.Decision) (entity.ID, nativeConflictPlacement, bool) {
	if path, present := decision.ManagedPath(); present {
		id, declared := topologyprojection.EntityID(path.Subject())
		consumers := path.ConsumerTargets()
		if declared && id.Kind() == entity.KindAgentConfig && len(consumers) == 1 {
			return id, nativeConflictPlacement{consumers[0], path.Scope(), path.Destination(), true}, true
		}
	} else if value, present := decision.Aggregate(); present {
		if id, _, native := topologyprojection.AgentConfigKeyIdentity(value.Subject()); native {
			return id, nativeConflictPlacement{value.Target(), value.Scope(), value.Destination(), false}, true
		}
	}
	return entity.ID{}, nativeConflictPlacement{}, false
}

func isOutputConflict(decision reconcile.Decision, unavailable map[aggregate.DocumentCodecKey]struct{}) bool {
	if path, present := decision.ManagedPath(); present {
		return path.IsBlocked() && outputConflict(path.Reason())
	}
	value, present := decision.Aggregate()
	if !present || !value.IsBlocked() {
		return false
	}
	if outputConflict(value.Reason()) {
		return true
	}
	if value.Reason() != reconcile.ReasonMissingLiveObservation && value.Reason() != reconcile.ReasonInvalidDesiredState {
		return false
	}
	contract := value.Contract()
	key, err := aggregate.NewDocumentCodecKey(contract.Address().Document(), contract.CodecContractID())
	if err != nil {
		return false
	}
	_, blocked := unavailable[key]
	return blocked
}

func outputConflict(reason reconcile.ActionReason) bool {
	switch reason {
	case reconcile.ReasonDriftedOutput, reconcile.ReasonMissingOutput,
		reconcile.ReasonUnmanagedOutputExists, reconcile.ReasonWrongOutputKind:
		return true
	default:
		return false
	}
}

func outputSubject(decision reconcile.Decision) topology.SubjectID {
	if path, ok := decision.ManagedPath(); ok {
		return path.Subject()
	}
	if value, ok := decision.Aggregate(); ok {
		return value.Subject()
	}
	return topology.SubjectID{}
}

func deferOutputProjections(deferred []DeferredOutput) (reconcile.SelectedProjections, error) {
	subjects := make([]topology.SubjectID, 0, len(deferred))
	for _, row := range deferred {
		subjects = append(subjects, outputSubject(row.Decision))
	}
	slices.SortFunc(subjects, topology.CompareSubjectID)
	return reconcile.NewExcludedProjections(slices.Compact(subjects))
}
