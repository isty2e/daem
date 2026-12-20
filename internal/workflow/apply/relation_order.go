package apply

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/effect/execute/configrelation"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/effect/mutation"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	daempaths "github.com/isty2e/daem/internal/paths"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

var (
	ErrRelationOrderRiskExpansion = errors.New("extension order risk expanded after carrier changes")
	ErrRelationOrderNotAuthorized = errors.New("updated extension order plan was not authorized")
)

// RelationOrderOutcome is the closed execution outcome for one physical
// sequence in the final post-carrier plan.
type RelationOrderOutcome string

const (
	RelationOrderExact        RelationOrderOutcome = "exact"
	RelationOrderConverged    RelationOrderOutcome = "converged"
	RelationOrderFailed       RelationOrderOutcome = "failed"
	RelationOrderNotAttempted RelationOrderOutcome = "not_attempted"
)

// RelationOrderExecutionResult records one final physical-sequence outcome.
type RelationOrderExecutionResult struct {
	target     target.Target
	scope      target.Scope
	classID    hostrelation.OrderClassID
	sequenceID hostrelation.PhysicalSequenceID
	outcome    RelationOrderOutcome
	changed    bool
	detail     string
}

func (result RelationOrderExecutionResult) Target() target.Target { return result.target }
func (result RelationOrderExecutionResult) Scope() target.Scope   { return result.scope }
func (result RelationOrderExecutionResult) ClassID() hostrelation.OrderClassID {
	return result.classID
}

func (result RelationOrderExecutionResult) SequenceID() hostrelation.PhysicalSequenceID {
	return result.sequenceID
}
func (result RelationOrderExecutionResult) Outcome() RelationOrderOutcome { return result.outcome }
func (result RelationOrderExecutionResult) Changed() bool                 { return result.changed }
func (result RelationOrderExecutionResult) Detail() string                { return result.detail }

// PublicDetail derives path-neutral prose from a closed execution outcome.
func (result RelationOrderExecutionResult) PublicDetail() string {
	if result.detail == "" {
		return ""
	}
	switch result.outcome {
	case RelationOrderFailed:
		return "extension order update failed"
	case RelationOrderNotAttempted:
		return "extension order update was not attempted"
	default:
		return ""
	}
}

// RelationOrderRiskDelta is one immutable physical-sequence fragment containing
// only precedence changes absent from the authorized baseline.
type RelationOrderRiskDelta struct {
	target         target.Target
	scope          target.Scope
	classID        hostrelation.OrderClassID
	sequenceID     hostrelation.PhysicalSequenceID
	runtimeMeaning hostrelation.RuntimeMeaning
	changes        []observerelation.PrecedenceChange
}

func newRelationOrderRiskDelta(
	decision reconcile.RelationOrderDecision,
	changes []observerelation.PrecedenceChange,
) RelationOrderRiskDelta {
	return RelationOrderRiskDelta{
		target:         decision.Target(),
		scope:          decision.Scope(),
		classID:        decision.ClassID(),
		sequenceID:     decision.SequenceID(),
		runtimeMeaning: decision.RuntimeMeaning(),
		changes: append(
			[]observerelation.PrecedenceChange(nil),
			changes...,
		),
	}
}

func (delta RelationOrderRiskDelta) Target() target.Target { return delta.target }

func (delta RelationOrderRiskDelta) Scope() target.Scope { return delta.scope }

func (delta RelationOrderRiskDelta) ClassID() hostrelation.OrderClassID {
	return delta.classID
}

func (delta RelationOrderRiskDelta) SequenceID() hostrelation.PhysicalSequenceID {
	return delta.sequenceID
}

func (delta RelationOrderRiskDelta) RuntimeMeaning() hostrelation.RuntimeMeaning {
	return delta.runtimeMeaning
}

func (delta RelationOrderRiskDelta) PrecedenceChanges() []observerelation.PrecedenceChange {
	return append([]observerelation.PrecedenceChange(nil), delta.changes...)
}

func (delta RelationOrderRiskDelta) clone() RelationOrderRiskDelta {
	delta.changes = delta.PrecedenceChanges()
	return delta
}

// RelationOrderRiskExpansion is the exact bounded post-route risk delta that
// introduces foreign-precedence changes absent from the authorized plan.
type RelationOrderRiskExpansion struct {
	deltas []RelationOrderRiskDelta
}

func (expansion RelationOrderRiskExpansion) Deltas() []RelationOrderRiskDelta {
	result := make([]RelationOrderRiskDelta, len(expansion.deltas))
	for index, delta := range expansion.deltas {
		result[index] = delta.clone()
	}
	return result
}

func (expansion RelationOrderRiskExpansion) AddedRiskCount() int {
	count := 0
	for _, delta := range expansion.deltas {
		count += len(delta.changes)
	}
	return count
}

// RelationOrderRiskAuthorizer obtains renewed consent for a post-carrier risk
// expansion. Returning false declines the updated plan.
type RelationOrderRiskAuthorizer func(
	context.Context,
	RelationOrderRiskExpansion,
) (bool, error)

type relationOrderRunResult struct {
	reconciliation  reconcile.Result
	results         []RelationOrderExecutionResult
	actionCount     int
	updated         bool
	planFingerprint mutation.OperationFingerprint
	observed        []observedOrderClass
	nativeSequences []relationOrderSequenceKey
}

type observedOrderClass struct {
	observation relationhost.OrderObservation
	decisions   []reconcile.RelationOrderDecision
}

// A decision can describe a loaded subset. Keep the full assessed constraint
// for reservations and reobservation instead of extending that subset by guess.
type assessedOrderClass struct {
	binding    relationhost.OrderBinding
	constraint hostrelation.RelationOrderConstraint
	decisions  []reconcile.RelationOrderDecision
}

func assessedOrderClasses(work []readiness.OrderWork, decisions []reconcile.RelationOrderDecision) ([]assessedOrderClass, error) {
	pending := make(map[hostrelation.OrderClassID][]reconcile.RelationOrderDecision)
	for _, decision := range decisions {
		pending[decision.ClassID()] = append(pending[decision.ClassID()], decision)
	}
	classes := make([]assessedOrderClass, 0, len(pending))
	for _, group := range work {
		constraint, ordered := group.Binding.Constraint()
		if !ordered {
			continue
		}
		id := constraint.ClassID()
		rows := pending[id]
		if len(rows) == 0 {
			continue
		}
		admission := group.Binding.Admission()
		capability := admission.Capability()
		for _, row := range rows {
			if row.Target() != admission.Target() || row.Scope() != capability.Scope() || !capability.AdmitsPhysicalSequenceID(row.SequenceID()) {
				return nil, fmt.Errorf("extension order sequence %q is outside its assessed surface", row.SequenceID())
			}
		}
		classes = append(classes, assessedOrderClass{group.Binding, constraint, rows})
		delete(pending, id)
	}
	if len(pending) != 0 {
		return nil, fmt.Errorf("extension order decisions have no assessed class")
	}
	return classes, nil
}

func observeBoundOrder(binding relationhost.OrderBinding, options runOptions) (relationhost.OrderObservation, error) {
	if address, shared := binding.SharedDocument(); shared && options.nativeInput != nil {
		if document, _, retained := options.nativeInput.Documents.Evidence().Document(address); retained {
			return binding.Observe(&document)
		}
	}
	return binding.Observe(nil)
}

func prepareRelationOrderConvergence(
	ctx context.Context,
	reconciliation reconcile.Result,
	options runOptions,
) (relationOrderRunResult, error) {
	initial := reconciliation.RelationOrders()
	if len(initial) == 0 {
		fingerprint, err := remainingExecutionFingerprint(reconciliation)
		return relationOrderRunResult{
			reconciliation:  reconciliation,
			planFingerprint: fingerprint,
		}, err
	}
	if err := options.orderRiskBaseline.validate(); err != nil {
		return relationOrderRunResult{}, err
	}

	classes, err := assessedOrderClasses(options.orderWork, initial)
	if err != nil {
		return relationOrderRunResult{}, err
	}
	observed := make([]observedOrderClass, 0, len(classes))
	freshDecisions := make([]reconcile.RelationOrderDecision, 0, len(initial))
	for _, class := range classes {
		constraint := class.constraint
		admission := class.binding.Admission()
		selectedTarget, capability := admission.Target(), admission.Capability()
		observation, err := observeBoundOrder(class.binding, options)
		if err != nil {
			for _, sequenceID := range capability.PhysicalSequenceIDs() {
				if retained, owned := completedOrDeferredOrderDecisions(initial, options, relationOrderSequenceKey{constraint.ClassID(), sequenceID}); owned {
					freshDecisions = append(freshDecisions, retained...)
					continue
				}
				blocked, blockErr := reconcile.NewBlockedRelationOrderDecision(
					reconcile.BlockedRelationOrderDecisionInput{
						Target:     selectedTarget,
						Scope:      capability.Scope(),
						Constraint: constraint,
						SequenceID: sequenceID,
						Reason: reconcile.RelationOrderObservationFailureReason(
							err,
						),
						Detail: err.Error(),
					},
				)
				if blockErr != nil {
					return relationOrderRunResult{}, blockErr
				}
				freshDecisions = append(freshDecisions, blocked)
			}
			continue
		}
		classDecisions, err := readiness.DecideExtensionOrderObservation(
			selectedTarget,
			capability,
			constraint,
			observation,
			nil,
			nil,
		)
		if err != nil {
			return relationOrderRunResult{}, err
		}
		ordinaryDecisions := make([]reconcile.RelationOrderDecision, 0, len(classDecisions))
		for _, decision := range classDecisions {
			key := relationOrderSequenceKey{decision.ClassID(), decision.SequenceID()}
			if retained, owned := completedOrDeferredOrderDecisions(initial, options, key); owned {
				freshDecisions = append(freshDecisions, retained...)
			} else {
				freshDecisions = append(freshDecisions, decision)
				ordinaryDecisions = append(ordinaryDecisions, decision)
			}
		}
		observed = append(observed, observedOrderClass{
			observation: observation,
			decisions:   ordinaryDecisions,
		})
	}
	return prepareObservedRelationOrders(ctx, reconciliation, freshDecisions, observed, options)
}

func completedOrDeferredOrderDecisions(
	initial []reconcile.RelationOrderDecision,
	options runOptions,
	key relationOrderSequenceKey,
) ([]reconcile.RelationOrderDecision, bool) {
	if slices.Contains(options.deferredNativeOrders, key) {
		for _, decision := range initial {
			if decision.ClassID() == key.classID && decision.SequenceID() == key.sequenceID {
				return []reconcile.RelationOrderDecision{decision}, true
			}
		}
		return nil, true
	}
	if options.nativeOrderResult != nil {
		for _, decision := range options.nativeOrderResult.reconciliation.RelationOrders() {
			if decision.ClassID() == key.classID && decision.SequenceID() == key.sequenceID {
				return []reconcile.RelationOrderDecision{decision}, true
			}
		}
		if slices.Contains(options.nativeOrderResult.nativeSequences, key) {
			return nil, true
		}
	}
	return nil, false
}

func prepareObservedRelationOrders(
	ctx context.Context,
	reconciliation reconcile.Result,
	freshDecisions []reconcile.RelationOrderDecision,
	observed []observedOrderClass,
	options runOptions,
) (relationOrderRunResult, error) {
	fresh, err := reconciliation.WithRelationOrders(freshDecisions)
	if err != nil {
		return relationOrderRunResult{}, err
	}
	result := relationOrderRunResult{
		reconciliation: fresh,
		results:        initialOrderExecutionResults(freshDecisions),
		updated:        true,
	}
	result.planFingerprint, err = remainingExecutionFingerprint(fresh)
	if err != nil {
		return result, err
	}
	if err := rejectBlockedRelationOrders(fresh); err != nil {
		return result, err
	}

	var remaining []reconcile.RelationOrderDecision
	for _, class := range observed {
		remaining = append(remaining, class.decisions...)
	}
	expansion := options.orderRiskBaseline.expansion(remaining)
	if expansion.AddedRiskCount() != 0 {
		if options.RelationOrderRiskAuthorizer == nil {
			return result, fmt.Errorf(
				"%w: %d newly discovered managed/foreign precedence changes; rerun interactively or inspect a fresh dry-run",
				ErrRelationOrderRiskExpansion,
				expansion.AddedRiskCount(),
			)
		}
		authorized, err := options.RelationOrderRiskAuthorizer(ctx, expansion)
		if err != nil {
			return result, fmt.Errorf("authorize updated extension order plan: %w", err)
		}
		if !authorized {
			return result, ErrRelationOrderNotAuthorized
		}
		actualFingerprint, fingerprintErr := remainingExecutionFingerprint(fresh)
		if fingerprintErr != nil {
			return result, fingerprintErr
		}
		if err := options.executionGuard.requirePlanCurrent(
			ctx,
			result.planFingerprint,
			actualFingerprint,
			"renewed extension order authorization",
		); err != nil {
			return result, err
		}
	}

	result.observed = observed
	return result, nil
}

func runRelationOrderConvergence(
	ctx context.Context,
	paths daempaths.Paths,
	reconciliation reconcile.Result,
	options runOptions,
) (relationOrderRunResult, error) {
	result, err := prepareRelationOrderConvergence(ctx, reconciliation, options)
	if options.nativeOrderResult != nil {
		for _, completed := range options.nativeOrderResult.results {
			found := false
			for index, row := range result.results {
				if row.classID == completed.classID && row.sequenceID == completed.sequenceID {
					result.results[index] = completed
					found = true
					break
				}
			}
			if !found {
				result.results = append(result.results, completed)
			}
		}
	}
	if err != nil {
		return result, err
	}
	resultBySequence := make(map[hostrelation.PhysicalSequenceID]int, len(result.results))
	for index := range result.results {
		resultBySequence[result.results[index].sequenceID] = index
	}
	for _, class := range result.observed {
		if !relationOrderMutationRequired(class.decisions) {
			continue
		}
		edits, err := class.observation.SelectedEdits(nil)
		if err != nil {
			return result, err
		}
		ordinary := make([]selecteddoc.SelectedDocumentEdit, 0, len(edits))
		for _, edit := range edits {
			for _, decision := range class.decisions {
				if edit.Sequence().ClassID() == decision.ClassID() && edit.Sequence().SequenceID() == decision.SequenceID() {
					ordinary = append(ordinary, edit)
					break
				}
			}
		}
		plan, err := configrelation.NewOrderPlan(ctx, ordinary)
		if err != nil {
			return result, err
		}
		authority, err := plan.PhysicalAuthority()
		if err != nil {
			return result, err
		}
		if options.validateBeforeEffects == nil {
			return result, fmt.Errorf("extension order effect validation is required")
		}
		if err := options.validateBeforeEffects(ctx, authority); err != nil {
			return result, err
		}
		bound, err := plan.Bind(options.projectRoot, paths.ManifestRoot)
		if err != nil {
			return result, err
		}
		options.markAttempted()
		changed, executeErr := bound.Execute(
			ctx,
			storagecommit.Adapter{},
			func(event configrelation.OrderSequenceEvent) {
				recordRelationOrderEvent(
					event,
					class.decisions,
					result.results,
					resultBySequence,
					options.ExecuteEvents,
				)
			},
		)
		if executeErr != nil {
			executeErr = relationOrderExecutionError{cause: executeErr}
		}
		closeErr := bound.Close()
		declarationErr := options.executionGuard.requireDeclarationsCurrent(
			ctx,
			"after extension order execution",
		)
		result.actionCount += changed
		if executeErr != nil || closeErr != nil || declarationErr != nil {
			return result, errors.Join(executeErr, closeErr, declarationErr)
		}
		for _, decision := range class.decisions {
			index := resultBySequence[decision.SequenceID()]
			if result.results[index].outcome == RelationOrderNotAttempted {
				return result, fmt.Errorf(
					"extension order sequence %q produced no execution outcome",
					decision.SequenceID(),
				)
			}
		}
	}
	return result, nil
}

type relationOrderExecutionError struct {
	cause error
}

func (err relationOrderExecutionError) Error() string {
	return "extension order execution failed"
}

func (err relationOrderExecutionError) Unwrap() error {
	return err.cause
}

func initialOrderExecutionResults(
	decisions []reconcile.RelationOrderDecision,
) []RelationOrderExecutionResult {
	results := make([]RelationOrderExecutionResult, 0, len(decisions))
	for _, decision := range decisions {
		outcome := RelationOrderNotAttempted
		if decision.Kind() == reconcile.OrderExact {
			outcome = RelationOrderExact
		}
		results = append(results, RelationOrderExecutionResult{
			target:     decision.Target(),
			scope:      decision.Scope(),
			classID:    decision.ClassID(),
			sequenceID: decision.SequenceID(),
			outcome:    outcome,
		})
	}
	return results
}

func relationOrderMutationRequired(decisions []reconcile.RelationOrderDecision) bool {
	for _, decision := range decisions {
		if decision.RequiresMutation() {
			return true
		}
	}
	return false
}

func recordRelationOrderEvent(
	event configrelation.OrderSequenceEvent,
	decisions []reconcile.RelationOrderDecision,
	results []RelationOrderExecutionResult,
	resultBySequence map[hostrelation.PhysicalSequenceID]int,
	sink executionevent.Sink,
) {
	index, present := resultBySequence[event.SequenceID]
	if !present {
		return
	}
	decision, present := relationOrderDecisionForSequence(decisions, event.SequenceID)
	if !present {
		return
	}
	facts := &executionevent.RelationOrderFacts{
		Target:     decision.Target(),
		Scope:      decision.Scope(),
		SequenceID: event.SequenceID,
		Changed:    event.Changed,
	}
	switch event.Kind {
	case configrelation.OrderSequenceStarted:
		sink.Emit(executionevent.Event{
			Kind: executionevent.RelationOrderStarted, Stage: executionevent.StageRelationOrder,
			RelationOrder: facts,
		})
	case configrelation.OrderSequenceDone:
		if decision.RequiresMutation() {
			results[index].outcome = RelationOrderConverged
		} else {
			results[index].outcome = RelationOrderExact
		}
		results[index].changed = event.Changed
		sink.Emit(executionevent.Event{
			Kind: executionevent.RelationOrderDone, Stage: executionevent.StageRelationOrder,
			RelationOrder: facts,
		})
	case configrelation.OrderSequenceFailed:
		results[index].outcome = RelationOrderFailed
		results[index].changed = event.Changed
		if event.Err != nil {
			results[index].detail = event.Err.Error()
		}
		sink.Emit(executionevent.Event{
			Kind: executionevent.RelationOrderFailed, Stage: executionevent.StageRelationOrder,
			RelationOrder: facts, Err: event.Err,
		})
	}
}

func relationOrderDecisionForSequence(
	decisions []reconcile.RelationOrderDecision,
	sequenceID hostrelation.PhysicalSequenceID,
) (reconcile.RelationOrderDecision, bool) {
	for _, decision := range decisions {
		if decision.SequenceID() == sequenceID {
			return decision, true
		}
	}
	return reconcile.RelationOrderDecision{}, false
}

type relationOrderRiskKey struct {
	classID           hostrelation.OrderClassID
	sequenceID        hostrelation.PhysicalSequenceID
	managedSubject    topology.SubjectID
	foreignIdentity   hostrelation.HostLoadIdentity
	managedWasBefore  bool
	managedWillBefore bool
}

// relationOrderRiskBaseline is the immutable set of precedence risks accepted
// with the original private apply plan. Its zero value is invalid; a
// constructed empty baseline authorizes no risks.
type relationOrderRiskBaseline struct {
	authorized map[relationOrderRiskKey]struct{}
}

func newRelationOrderRiskBaseline(
	decisions []reconcile.RelationOrderDecision,
) relationOrderRiskBaseline {
	authorized := make(map[relationOrderRiskKey]struct{})
	for _, decision := range decisions {
		for _, change := range decision.PrecedenceChanges() {
			authorized[relationOrderRiskKey{
				classID:           decision.ClassID(),
				sequenceID:        decision.SequenceID(),
				managedSubject:    change.ManagedSubject(),
				foreignIdentity:   change.ForeignIdentity(),
				managedWasBefore:  change.ManagedWasBefore(),
				managedWillBefore: change.ManagedWillBeBefore(),
			}] = struct{}{}
		}
	}
	return relationOrderRiskBaseline{authorized: authorized}
}

func (baseline relationOrderRiskBaseline) validate() error {
	if baseline.authorized == nil {
		return fmt.Errorf("relation order risk baseline is required")
	}
	return nil
}

func (baseline relationOrderRiskBaseline) expansion(
	fresh []reconcile.RelationOrderDecision,
) RelationOrderRiskExpansion {
	var deltas []RelationOrderRiskDelta
	for _, decision := range fresh {
		var added []observerelation.PrecedenceChange
		for _, change := range decision.PrecedenceChanges() {
			key := relationOrderRiskKey{
				classID:           decision.ClassID(),
				sequenceID:        decision.SequenceID(),
				managedSubject:    change.ManagedSubject(),
				foreignIdentity:   change.ForeignIdentity(),
				managedWasBefore:  change.ManagedWasBefore(),
				managedWillBefore: change.ManagedWillBeBefore(),
			}
			if _, present := baseline.authorized[key]; present {
				continue
			}
			added = append(added, change)
		}
		if len(added) != 0 {
			deltas = append(deltas, newRelationOrderRiskDelta(decision, added))
		}
	}
	slices.SortFunc(deltas, func(left, right RelationOrderRiskDelta) int {
		if left.classID != right.classID {
			return cmp.Compare(left.classID, right.classID)
		}
		return cmp.Compare(left.sequenceID, right.sequenceID)
	})
	return RelationOrderRiskExpansion{deltas: deltas}
}
