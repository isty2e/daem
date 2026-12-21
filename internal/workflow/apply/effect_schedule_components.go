package apply

import (
	"fmt"
	"strings"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
)

type applyScheduleInput struct {
	positivePrefix          *operationplan.EffectNode
	handoffRemovals         []applyCarrierScheduleFact
	handoffGlobalRetirement bool
	globalRetirementPrefix  string
	managedSuffix           *nativeoperation.NativeManagedSuffixShape
	delegateSuffix          *nativeoperation.NativeManagedSuffixShape
	coreChanged             bool
	core                    operationplan.EffectNode
	hasGlobalRetirement     bool
	carrierRemovals         []applyCarrierScheduleFact
	finalRoutes             []applyRouteScheduleFact
	orderClasses            []applyOrderScheduleFact
	mayReclassifyOrder      bool
	delegates               []reconcile.DelegateAction
	hasGlobalAdoption       bool
}

type applyRouteScheduleFact struct {
	ref       string
	action    reconcile.RelationAction
	work      operationplan.RouteWork
	preflight applyRoutePreflight
}

type applyCarrierScheduleFact struct {
	ref         string
	action      carrierabsence.Action
	fingerprint mutation.OperationFingerprint
	mode        applyCarrierScheduleMode
	claimStore  durablecarrier.ClaimStore
}

type applyCarrierScheduleMode uint8

const (
	applyCarrierScheduleNone applyCarrierScheduleMode = iota
	applyCarrierScheduleNoOp
	applyCarrierScheduleRetireProject
	applyCarrierScheduleVerifyPending
	applyCarrierScheduleHostRoute
	applyCarrierScheduleDirectProjection
)

type applyOrderScheduleFact struct {
	ref              string
	requiresMutation bool
}

func compileApplySchedule(
	input applyScheduleInput,
) (applyForwardEffectSchedule, error) {
	if err := validateApplyScheduleReferences(input); err != nil {
		return applyForwardEffectSchedule{}, err
	}
	var builder operationplan.EffectStructureBuilder
	statefile := applyStatefileSchedule{builder: &builder}
	var prefixPhase operationplan.EffectNode
	if input.positivePrefix != nil {
		prefixPhase = builder.ForwardPhase("apply/native-prefix", builder.Namespace("apply/native-prefix", *input.positivePrefix))
	}
	var handoffPlan applyContinuationPlan
	if len(input.handoffRemovals) != 0 {
		var err error
		handoffPlan, err = compileApplyContinuationPlan(&builder, &statefile, applyScheduleInput{
			carrierRemovals:        input.handoffRemovals,
			hasGlobalRetirement:    input.handoffGlobalRetirement,
			globalRetirementPrefix: "apply/carrier-handoff/global-claim-retirements",
		})
		if err != nil {
			return applyForwardEffectSchedule{}, err
		}
	}
	continuation, err := compileApplyContinuationPlan(&builder, &statefile, input)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	finalNode := compileApplyFinalSchedule(&builder, input, continuation.segment)
	finalPhase := builder.ForwardPhase("apply/final", finalNode)
	finalStructure, err := builder.Compile(finalPhase)
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	fullNodes := make([]operationplan.EffectNode, 0, 5)
	if input.positivePrefix != nil {
		fullNodes = append(fullNodes, prefixPhase, builder.Step("apply/native-prefix/replan-barrier", operationplan.EffectStepValidateBarrier))
	}
	if len(input.handoffRemovals) != 0 {
		fullNodes = append(
			fullNodes,
			builder.ForwardPhase("apply/carrier-handoff", handoffPlan.segment),
			builder.Step("apply/carrier-handoff/replan-barrier", operationplan.EffectStepValidateBarrier),
		)
	}
	fullNodes = append(fullNodes, finalPhase)
	fullStructure, err := builder.Compile(operationplan.EffectSequence(fullNodes...))
	if err != nil {
		return applyForwardEffectSchedule{}, err
	}
	return applyForwardEffectSchedule{
		full:         fullStructure,
		final:        finalStructure,
		continuation: continuation,
		handoff:      handoffPlan,
	}, nil
}

func validateApplyScheduleReferences(input applyScheduleInput) error {
	seen := make(map[string]string)
	validate := func(owner string, ref string) error {
		if strings.TrimSpace(ref) == "" || strings.TrimSpace(ref) != ref {
			return fmt.Errorf("apply schedule %s reference %q is not canonical", owner, ref)
		}
		if previous, exists := seen[ref]; exists {
			return fmt.Errorf(
				"apply schedule reference %q is shared by %s and %s",
				ref,
				previous,
				owner,
			)
		}
		seen[ref] = owner
		return nil
	}
	for index, removal := range input.carrierRemovals {
		if err := validate(fmt.Sprintf("carrier removal %d", index), removal.ref); err != nil {
			return err
		}
	}
	for index, removal := range input.handoffRemovals {
		if err := validate(fmt.Sprintf("handoff retirement %d", index), removal.ref); err != nil {
			return err
		}
	}
	for index, route := range input.finalRoutes {
		if route.work.PinChange && (!route.work.InvokesHost || route.work.Promotion) {
			return fmt.Errorf("pin change requires an invocation without install promotion")
		}
		if err := validate(fmt.Sprintf("final route %d", index), route.ref); err != nil {
			return err
		}
	}
	for index, class := range input.orderClasses {
		if err := validate(fmt.Sprintf("relation-order class %d", index), class.ref); err != nil {
			return err
		}
	}
	for index := range input.delegates {
		if err := validate(fmt.Sprintf("delegate %d", index), delegateScheduleReference(index)); err != nil {
			return err
		}
	}
	return nil
}

func compileApplyContinuationPlan(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	input applyScheduleInput,
) (applyContinuationPlan, error) {
	initiallyBound := statefile.bound
	nodes := make([]operationplan.EffectNode, 0, 7)
	if input.hasGlobalRetirement {
		prefix := input.globalRetirementPrefix
		if prefix == "" {
			prefix = "apply/global-claim-retirements"
		}
		nodes = append(nodes, compileApplyGlobalCarrierBatchSettlementSchedule(
			builder,
			prefix,
		))
	}

	carrierPhaseEstablished := input.coreChanged || input.hasGlobalRetirement
	finalRoutePhaseEstablished := carrierPhaseEstablished
	for _, removal := range input.carrierRemovals {
		switch removal.mode {
		case applyCarrierScheduleNone:
			continue
		case applyCarrierScheduleNoOp:
			nodes = append(nodes, builder.Step(removal.ref+"/no-op", operationplan.EffectStepNoOp))
		case applyCarrierScheduleRetireProject, applyCarrierScheduleVerifyPending,
			applyCarrierScheduleHostRoute, applyCarrierScheduleDirectProjection:
			finalRoutePhaseEstablished = true
			nodes = append(nodes, compileApplyCarrierRemovalSchedule(builder, statefile, removal))
		default:
			return applyContinuationPlan{}, fmt.Errorf("apply carrier removal mode %d is invalid", removal.mode)
		}
	}
	finalRoutePlan, err := compileApplyFinalRoutePlan(input.finalRoutes, finalRoutePhaseEstablished, statefile.bound)
	if err != nil {
		return applyContinuationPlan{}, err
	}
	nodes = append(nodes, compileApplyFinalRouteSchedule(builder, statefile, input.finalRoutes)...)
	if input.managedSuffix != nil {
		nodes = append(
			nodes,
			builder.Step("apply/native-suffix/replan-barrier", operationplan.EffectStepValidateBarrier),
			builder.Namespace("apply/native-suffix", input.managedSuffix.Segment()),
		)
	}
	for _, class := range input.orderClasses {
		nodes = append(nodes, compileApplyOrderSchedule(
			builder,
			class,
			input.mayReclassifyOrder,
		))
	}
	if len(input.delegates) != 0 {
		nodes = append(nodes, compileApplyDelegateSchedule(
			builder,
			statefile,
			input.delegates,
		))
	}
	if input.delegateSuffix != nil {
		nodes = append(
			nodes,
			builder.Step("apply/native-delegate-suffix/replan-barrier", operationplan.EffectStepValidateBarrier),
			builder.Namespace("apply/native-delegate-suffix", input.delegateSuffix.Segment()),
		)
	}
	if input.hasGlobalAdoption {
		nodes = append(nodes, compileApplyGlobalCarrierBatchSettlementSchedule(
			builder,
			"apply/global-claim-adoptions",
		))
	}

	segment := operationplan.EffectSequence(nodes...)
	structure, err := builder.Compile(builder.ForwardPhase("apply/continuation", segment))
	if err != nil {
		return applyContinuationPlan{}, err
	}
	return applyContinuationPlan{
		segment:                 segment,
		structure:               structure,
		phaseEstablished:        input.coreChanged,
		carrierPhaseEstablished: carrierPhaseEstablished,
		statefileInitiallyBound: initiallyBound,
		carrierRemovals:         append([]applyCarrierScheduleFact(nil), input.carrierRemovals...),
		finalRoutePlan:          finalRoutePlan,
		available:               true,
	}, nil
}

func compileApplyFinalSchedule(
	builder *operationplan.EffectStructureBuilder,
	input applyScheduleInput,
	continuation operationplan.EffectNode,
) operationplan.EffectNode {
	nodes := make([]operationplan.EffectNode, 0, 3)
	nodes = append(nodes, builder.Step(
		"apply/effect-segment",
		operationplan.EffectStepNoOp,
	))
	if input.coreChanged {
		nodes = append(nodes, input.core)
	} else {
		nodes = append(nodes, builder.Step(
			"apply/effect-segment/no-change",
			operationplan.EffectStepNoOp,
		))
	}
	nodes = append(nodes, continuation)
	return operationplan.EffectSequence(nodes...)
}

func compileApplyGlobalCarrierBatchSettlementSchedule(
	builder *operationplan.EffectStructureBuilder,
	ref string,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		builder.Step(ref+"/pre-registry", operationplan.EffectStepForwardEffect),
		builder.Step(ref+"/persistence", operationplan.EffectStepPersistence),
		builder.Step(ref+"/post-registry", operationplan.EffectStepForwardEffect),
	)
}

func compileApplyFinalRouteSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	routes []applyRouteScheduleFact,
) []operationplan.EffectNode {
	var rejected, promotions bool
	for _, route := range routes {
		rejected = rejected || route.work.InvokesHost && route.preflight.rejected()
		promotions = promotions || route.work.Promotion
	}

	var nodes []operationplan.EffectNode
	if rejected || promotions {
		nodes = append(
			nodes,
			builder.Step("apply/final-routes/preflight-state/forward", operationplan.EffectStepForwardEffect),
			statefile.ensure("apply/final-routes/preflight-state/statefile"),
		)
	}
	if rejected {
		// All rejected preflights are published in one batch before promotions.
		nodes = append(
			nodes,
			builder.Step("apply/final-routes/preflight-records", operationplan.EffectStepPublishDescendant),
			builder.Step("apply/final-routes/post-preflight", operationplan.EffectStepValidateDescendant),
		)
	}
	for _, route := range routes {
		if route.work.Promotion {
			nodes = append(nodes, globalPromotionSchedule(builder, route.ref))
		}
	}
	for _, route := range routes {
		if route.work.InvokesHost && !route.preflight.rejected() {
			nodes = append(nodes, compileApplyPreparedRouteSchedule(builder, statefile, route))
		}
	}
	return nodes
}

func globalPromotionSchedule(builder *operationplan.EffectStructureBuilder, ref string) operationplan.EffectNode {
	return operationplan.EffectSequence(
		builder.Step(ref+"/statefile/pre-global-registry", operationplan.EffectStepValidateDescendant),
		builder.Step(ref+"/statefile/post-global-registry", operationplan.EffectStepValidateDescendant),
		builder.Step(ref+"/statefile/global-claim", operationplan.EffectStepPublishDescendant),
		builder.Step(ref+"/statefile/post-global-claim", operationplan.EffectStepValidateDescendant),
	)
}

func compileApplyPreparedRouteSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	route applyRouteScheduleFact,
) operationplan.EffectNode {
	if route.work.PinChange {
		return compileApplyPinRouteSchedule(builder, statefile, route)
	}
	// The executor handles failures. Reserve the complete bound path: failed
	// binding stops earlier, and fallback can retire and record an attempt
	// but cannot promote a claim. Neither needs more of any resource.
	validate := func(phase string) operationplan.EffectNode {
		return builder.Step(route.ref+"/statefile/"+phase, operationplan.EffectStepValidateDescendant)
	}
	publish := func(phase string) operationplan.EffectNode {
		return builder.Step(route.ref+"/statefile/"+phase, operationplan.EffectStepPublishDescendant)
	}
	var claim operationplan.EffectNode
	if route.work.Global {
		claim = operationplan.EffectSequence(
			validate("pre-global-claim"),
			globalPromotionSchedule(builder, route.ref),
		)
	} else {
		claim = operationplan.EffectSequence(validate("pre-project-claim"), publish("project-claim"))
	}
	return operationplan.EffectSequence(
		builder.Step(route.ref+"/forward", operationplan.EffectStepForwardEffect),
		statefile.ensure(route.ref+"/statefile"),
		publish("pending"),
		validate("pre-host"),
		builder.Step(route.ref+"/host", operationplan.EffectStepExternal),
		validate("post-host"),
		claim,
		validate("pre-retirement"),
		publish("retirement"),
		validate("pre-attempt"),
		publish("attempt"),
		validate("post-attempt"),
	)
}

func compileApplyCarrierRemovalSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removal applyCarrierScheduleFact,
) operationplan.EffectNode {
	// Only a completed removal can reach the next action. A rejected command
	// or missing binding records one attempt without publishing pending state
	// or retiring a claim, so the full path covers both failures.
	ref := removal.ref
	if removal.mode == applyCarrierScheduleVerifyPending {
		ref += "/verify-pending"
	}
	validate := func(phase string) operationplan.EffectNode {
		return builder.Step(ref+"/statefile/"+phase, operationplan.EffectStepValidateDescendant)
	}
	publish := func(phase string) operationplan.EffectNode {
		return builder.Step(ref+"/statefile/"+phase, operationplan.EffectStepPublishDescendant)
	}
	nodes := []operationplan.EffectNode{
		builder.Step(ref+"/forward", operationplan.EffectStepForwardEffect),
		statefile.ensure(ref + "/statefile"),
	}
	if removal.mode == applyCarrierScheduleHostRoute || removal.mode == applyCarrierScheduleDirectProjection {
		nodes = append(nodes, publish("pending"), validate("pre-effect"), validate("post-effect"))
	}
	if removal.mode == applyCarrierScheduleHostRoute {
		nodes = append(nodes, validate("pre-attempt"), publish("attempt"), validate("post-attempt"))
	}
	nodes = append(nodes, validate("pre-retirement"), publish("retirement"), validate("post-retirement"))
	if removal.claimStore == durablecarrier.ClaimStoreGlobalRegistry {
		nodes = append(nodes, validate("post-registry"))
	}
	return operationplan.EffectSequence(nodes...)
}

func compileApplyOrderSchedule(
	builder *operationplan.EffectStructureBuilder,
	class applyOrderScheduleFact,
	mayReclassify bool,
) operationplan.EffectNode {
	mutating := builder.Step(class.ref+"/forward", operationplan.EffectStepForwardEffect)
	switch {
	case mayReclassify:
		return builder.Choice(
			class.ref+"/choice",
			builder.Step(class.ref+"/noop", operationplan.EffectStepNoOp),
			mutating,
		)
	case class.requiresMutation:
		return mutating
	default:
		return builder.Step(class.ref+"/noop", operationplan.EffectStepNoOp)
	}
}

func compileApplyDelegateSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	delegates []reconcile.DelegateAction,
) operationplan.EffectNode {
	// Blocked delegates also persist an attempt. Distinguish them at
	// handoff even though they reserve the same statefile work.
	nodes := []operationplan.EffectNode{
		builder.Step("apply/delegates/forward", operationplan.EffectStepForwardEffect),
		statefile.ensure("apply/delegates/statefile"),
	}
	for index, action := range delegates {
		ref := delegateScheduleReference(index)
		kind := operationplan.EffectStepNoOp
		if action.SchedulesAttempt() {
			kind = operationplan.EffectStepExternal
		}
		nodes = append(
			nodes,
			builder.Step(ref+"/pre-attempt", operationplan.EffectStepValidateDescendant),
			builder.Step(ref+"/attempt", kind),
			builder.Step(ref+"/post-attempt", operationplan.EffectStepValidateDescendant),
		)
	}
	nodes = append(
		nodes,
		builder.Step("apply/delegates/pre-persistence", operationplan.EffectStepValidateDescendant),
		builder.Step("apply/delegates/persistence", operationplan.EffectStepPublishDescendant),
		builder.Step("apply/delegates/post-persistence", operationplan.EffectStepValidateDescendant),
	)
	return operationplan.EffectSequence(nodes...)
}

type applyStatefileSchedule struct {
	builder *operationplan.EffectStructureBuilder
	bound   bool
}

func (schedule *applyStatefileSchedule) ensure(prefix string) operationplan.EffectNode {
	if schedule == nil || schedule.builder == nil {
		return operationplan.EffectSequence()
	}

	authority := schedule.builder.DescendantEnsure(prefix, schedule.bound)
	schedule.bound = true
	return authority
}

type projectCarrierRetirementOwner uint8

const (
	projectCarrierRetirementCore projectCarrierRetirementOwner = iota + 1
	projectCarrierRetirementContinuation
)

func commandCarrierScheduleFacts(current commandPlan) ([]applyCarrierScheduleFact, error) {
	owner := projectCarrierRetirementCore
	if current.nativePlan != nil {
		owner = projectCarrierRetirementContinuation
	}
	return applyCarrierScheduleFactsForOwner(current.assessment.ReservationReconciliation().CarrierAbsences(), owner)
}

func applyCarrierScheduleFactsForOwner(
	actions []carrierabsence.Action,
	owner projectCarrierRetirementOwner,
) ([]applyCarrierScheduleFact, error) {
	if owner != projectCarrierRetirementCore && owner != projectCarrierRetirementContinuation {
		return nil, fmt.Errorf("project carrier retirement owner is required")
	}
	result := make([]applyCarrierScheduleFact, 0, len(actions))
	for index := range actions {
		store := actions[index].Claim().Identity().ClaimStore()
		mode := applyCarrierScheduleNone
		switch {
		case actions[index].StateOnly():
			mode = applyCarrierScheduleNoOp
			if owner == projectCarrierRetirementContinuation && store == durablecarrier.ClaimStoreProjectStatefile {
				mode = applyCarrierScheduleRetireProject
			}
		case actions[index].VerifiesPendingRemoval():
			mode = applyCarrierScheduleVerifyPending
		case actions[index].InvokesHostRoute():
			mode = applyCarrierScheduleHostRoute
		case actions[index].MutatesDirectProjection():
			mode = applyCarrierScheduleDirectProjection
		}
		fingerprint, err := carrierRemovalScheduleFingerprint(actions[index])
		if err != nil {
			return nil, err
		}
		result = append(result, applyCarrierScheduleFact{
			ref:         applyOrdinalScheduleReference("apply/carrier-removal", index),
			action:      actions[index],
			fingerprint: fingerprint,
			mode:        mode,
			claimStore:  store,
		})
	}
	return result, nil
}
