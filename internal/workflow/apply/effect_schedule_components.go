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
	if statefile.err != nil {
		return applyForwardEffectSchedule{}, statefile.err
	}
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
	schedule := compileApplyContinuationSchedule(
		builder,
		statefile,
		input,
	)
	finalRoutePlan, err := compileApplyFinalRoutePlan(
		input.finalRoutes,
		schedule.finalRoutePhaseEstablished,
		schedule.finalRoutePrefixStatefileInitiallyBound,
	)
	if err != nil {
		return applyContinuationPlan{}, err
	}
	carrierRemovalStructure, err := builder.Compile(builder.ForwardPhase(
		"apply/carrier-removals",
		schedule.carrierRemovals,
	))
	if err != nil {
		return applyContinuationPlan{}, err
	}
	finalRoutePrefix := schedule.finalRoutePrefix
	if schedule.finalRoutePrefixHasForward {
		finalRoutePrefix = builder.ForwardPhase(
			"apply/final-routes/pre-host-prefix",
			finalRoutePrefix,
		)
	}
	finalRoutePrefixStructure, err := builder.Compile(finalRoutePrefix)
	if err != nil {
		return applyContinuationPlan{}, err
	}
	structure, err := builder.Compile(builder.ForwardPhase(
		"apply/continuation",
		schedule.segment,
	))
	if err != nil {
		return applyContinuationPlan{}, err
	}
	return applyContinuationPlan{
		segment:                   schedule.segment,
		structure:                 structure,
		phaseEstablished:          input.coreChanged,
		carrierRemovalStructure:   carrierRemovalStructure,
		carrierPhaseEstablished:   input.coreChanged || input.hasGlobalRetirement,
		finalRoutePrefixStructure: finalRoutePrefixStructure,
		statefileInitiallyBound:   initiallyBound,
		carrierRemovals:           append([]applyCarrierScheduleFact(nil), input.carrierRemovals...),
		finalRoutePlan:            finalRoutePlan,
		available:                 true,
	}, nil
}

type compiledApplyContinuationSchedule struct {
	segment                                 operationplan.EffectNode
	carrierRemovals                         operationplan.EffectNode
	finalRoutePrefix                        operationplan.EffectNode
	finalRoutePrefixHasForward              bool
	finalRoutePhaseEstablished              bool
	finalRoutePrefixStatefileInitiallyBound bool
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

func compileApplyContinuationSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	input applyScheduleInput,
) compiledApplyContinuationSchedule {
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
	carrierRemovals := compileApplyCarrierRemovalSchedules(
		builder,
		statefile,
		input.carrierRemovals,
	)
	nodes = append(nodes, carrierRemovals)
	finalRoutePhaseEstablished := input.coreChanged ||
		input.hasGlobalRetirement ||
		applyCarrierRemovalScheduleHasForward(input.carrierRemovals)
	finalRouteStatefileInitiallyBound := statefile.bound
	finalRoutes := compileApplyFinalRouteSchedule(
		builder,
		statefile,
		input.finalRoutes,
	)
	nodes = append(nodes, finalRoutes.whole...)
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
	return compiledApplyContinuationSchedule{
		segment:                                 operationplan.EffectSequence(nodes...),
		carrierRemovals:                         carrierRemovals,
		finalRoutePrefix:                        operationplan.EffectSequence(finalRoutes.prefix...),
		finalRoutePrefixHasForward:              finalRoutes.hasForward,
		finalRoutePhaseEstablished:              finalRoutePhaseEstablished,
		finalRoutePrefixStatefileInitiallyBound: finalRouteStatefileInitiallyBound,
	}
}

func applyCarrierRemovalScheduleHasForward(removals []applyCarrierScheduleFact) bool {
	for _, removal := range removals {
		switch removal.mode {
		case applyCarrierScheduleRetireProject,
			applyCarrierScheduleVerifyPending,
			applyCarrierScheduleHostRoute,
			applyCarrierScheduleDirectProjection:
			return true
		}
	}
	return false
}

func compileApplyCarrierRemovalSchedules(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removals []applyCarrierScheduleFact,
) operationplan.EffectNode {
	nodes := make([]operationplan.EffectNode, 0, len(removals))
	for _, removal := range removals {
		if removal.mode == applyCarrierScheduleNone {
			continue
		}
		nodes = append(nodes, compileApplyCarrierRemovalSchedule(
			builder,
			statefile,
			removal,
		))
	}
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

type compiledApplyFinalRouteSchedule struct {
	whole      []operationplan.EffectNode
	prefix     []operationplan.EffectNode
	hasForward bool
}

func compileApplyFinalRouteSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	routes []applyRouteScheduleFact,
) compiledApplyFinalRouteSchedule {
	preflightRejected := false
	preflightNodes := make([]operationplan.EffectNode, 0, len(routes))
	promotions := make([]applyRouteScheduleFact, 0, len(routes))
	prepared := make([]applyRouteScheduleFact, 0, len(routes))
	for _, route := range routes {
		if route.work.InvokesHost {
			preflightNodes = append(preflightNodes, operationplan.EffectSequence(
				builder.Step(route.ref+"/preflight", operationplan.EffectStepObservation),
				builder.Choice(
					route.ref+"/preflight-outcome",
					builder.Step(route.ref+"/preflight-accepted", operationplan.EffectStepNoOp),
					builder.Step(route.ref+"/preflight-rejected", operationplan.EffectStepNoOp),
				),
			))
		}
		switch {
		case route.work.InvokesHost && route.preflight.rejected():
			preflightRejected = true
		case route.work.InvokesHost:
			prepared = append(prepared, route)
		case route.work.Promotion:
			promotions = append(promotions, route)
		}
	}
	if !preflightRejected && len(promotions) == 0 && len(prepared) == 0 {
		return compiledApplyFinalRouteSchedule{}
	}

	prefix := make([]operationplan.EffectNode, 0, len(preflightNodes)+len(promotions)+5)
	prefix = append(prefix, preflightNodes...)
	prefix = append(prefix, compileApplyCheckedStep(
		builder,
		"apply/final-routes/initial-project-root",
		operationplan.EffectStepObservation,
	))
	hasForward := false
	if preflightRejected || len(promotions) != 0 {
		hasForward = true
		prefix = append(
			prefix,
			compileApplyCheckedStep(
				builder,
				"apply/final-routes/preflight-state/forward",
				operationplan.EffectStepForwardEffect,
			),
			statefile.checkedEnsure("apply/final-routes/preflight-state/statefile"),
		)
	}
	if preflightRejected {
		prefix = append(
			prefix,
			statefile.checkedPublication("apply/final-routes/preflight-records"),
			statefile.checkedValidation("apply/final-routes/preflight-records"),
			compileApplyCheckedStep(
				builder,
				"apply/final-routes/preflight-declarations",
				operationplan.EffectStepObservation,
			),
			compileApplyCheckedStep(
				builder,
				"apply/final-routes/preflight-project-root",
				operationplan.EffectStepObservation,
			),
		)
	}
	for _, route := range promotions {
		prefix = append(prefix, compileApplyRoutePromotionSchedule(builder, statefile, route))
	}
	nodes := append([]operationplan.EffectNode(nil), prefix...)
	for _, route := range prepared {
		nodes = append(nodes, compileApplyPreparedRouteSchedule(builder, statefile, route))
	}
	return compiledApplyFinalRouteSchedule{
		whole:      nodes,
		prefix:     prefix,
		hasForward: hasForward,
	}
}

func compileApplyRoutePromotionSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	route applyRouteScheduleFact,
) operationplan.EffectNode {
	ref := route.ref
	return operationplan.EffectSequence(
		compileApplyCheckedStep(
			builder,
			ref+"/declarations-before-registry",
			operationplan.EffectStepObservation,
		),
		compileApplyCheckedStep(
			builder,
			ref+"/project-root-before-registry",
			operationplan.EffectStepObservation,
		),
		statefile.checkedValidation(ref+"/statefile/pre-registry"),
		compileApplyCheckedStep(
			builder,
			ref+"/global-registry",
			operationplan.EffectStepPersistence,
		),
		statefile.checkedValidation(ref+"/statefile/post-registry"),
		compileApplyCheckedStep(
			builder,
			ref+"/registry-visibility",
			operationplan.EffectStepObservation,
		),
		statefile.checkedPublication(ref+"/statefile/project-claim"),
		statefile.checkedValidation(ref+"/statefile/post-claim"),
		compileApplyCheckedStep(
			builder,
			ref+"/statefile-visibility",
			operationplan.EffectStepObservation,
		),
		compileApplyCheckedStep(
			builder,
			ref+"/project-root-after-claim",
			operationplan.EffectStepObservation,
		),
		compileApplyCheckedStep(
			builder,
			ref+"/declarations-after-claim",
			operationplan.EffectStepObservation,
		),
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
			validate("pre-global-registry"),
			validate("post-global-registry"),
			publish("global-claim"),
			validate("post-global-claim"),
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
	switch removal.mode {
	case applyCarrierScheduleRetireProject:
		return operationplan.EffectSequence(
			compileApplyCheckedStep(
				builder,
				removal.ref+"/forward",
				operationplan.EffectStepForwardEffect,
			),
			statefile.checkedEnsure(removal.ref+"/statefile"),
			compileApplyCarrierRetirementSchedule(builder, statefile, removal, false),
		)
	case applyCarrierScheduleVerifyPending:
		return operationplan.EffectSequence(
			compileApplyCheckedStep(
				builder,
				removal.ref+"/verify-current",
				operationplan.EffectStepObservation,
			),
			compileApplyCheckedStep(
				builder,
				removal.ref+"/forward",
				operationplan.EffectStepForwardEffect,
			),
			statefile.checkedEnsure(removal.ref+"/statefile"),
			compileApplyCarrierRetirementSchedule(
				builder,
				statefile,
				removal,
				false,
			),
		)
	case applyCarrierScheduleDirectProjection:
		return operationplan.EffectSequence(
			compileApplyCheckedStep(
				builder,
				removal.ref+"/prepare-direct",
				operationplan.EffectStepObservation,
			),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/bind-direct",
				operationplan.EffectStepObservation,
			),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/forward",
				operationplan.EffectStepForwardEffect,
			),
			statefile.checkedEnsureWithFailureCleanup(removal.ref+"/statefile"),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/effect-baselines",
				operationplan.EffectStepObservation,
			),
			statefile.checkedPublicationWithFailureCleanup(removal.ref+"/statefile/pending"),
			statefile.checkedValidationWithFailureCleanup(removal.ref+"/statefile/pre-effect"),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/effect",
				operationplan.EffectStepPersistence,
			),
			statefile.checkedValidationWithFailureCleanup(removal.ref+"/statefile/post-effect"),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/retained-boundary",
				operationplan.EffectStepObservation,
			),
			compileApplyCheckedStepWithFailureCleanup(
				builder,
				removal.ref+"/verify-current",
				operationplan.EffectStepObservation,
			),
			compileApplyCarrierRetirementSchedule(
				builder,
				statefile,
				removal,
				true,
			),
			compileApplyCheckedStep(
				builder,
				removal.ref+"/bound-close",
				operationplan.EffectStepCleanup,
			),
		)
	case applyCarrierScheduleHostRoute:
		return compileApplyCarrierHostRouteSchedule(builder, statefile, removal)
	case applyCarrierScheduleNoOp:
		return builder.Step(removal.ref+"/no-op", operationplan.EffectStepNoOp)
	case applyCarrierScheduleNone:
		return operationplan.EffectSequence()
	default:
		if statefile.err == nil {
			statefile.err = fmt.Errorf("apply carrier removal mode %d is invalid", removal.mode)
		}
		return operationplan.EffectSequence()
	}
}

func compileApplyCarrierHostRouteSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removal applyCarrierScheduleFact,
) operationplan.EffectNode {
	// Only the bound path can continue to the next removal.
	preflightStatefile := *statefile
	preflightRef := removal.ref + "/preflight-rejected"
	preflightRejected := operationplan.EffectSequence(
		compileApplyCheckedStep(
			builder,
			preflightRef+"/record",
			operationplan.EffectStepObservation,
		),
		compileApplyCheckedStep(
			builder,
			preflightRef+"/forward",
			operationplan.EffectStepForwardEffect,
		),
		preflightStatefile.checkedEnsure(preflightRef+"/statefile"),
		compileApplyCarrierAttemptPersistenceSchedule(
			builder,
			&preflightStatefile,
			preflightRef+"/attempt",
		),
		builder.Step(preflightRef+"/failure", operationplan.EffectStepTerminal),
	)

	missingBindingStatefile := *statefile
	missingBinding := compileApplyCarrierMissingBindingSchedule(
		builder,
		&missingBindingStatefile,
		removal,
	)
	prepared := compileApplyCarrierPreparedHostSchedule(builder, statefile, removal)

	return operationplan.EffectSequence(
		builder.Step(removal.ref+"/preflight", operationplan.EffectStepObservation),
		builder.Choice(
			removal.ref+"/preflight-outcome",
			preflightRejected,
			operationplan.EffectSequence(
				builder.Step(removal.ref+"/binding", operationplan.EffectStepObservation),
				builder.Choice(
					removal.ref+"/binding-outcome",
					missingBinding,
					prepared,
				),
			),
		),
	)
}

func compileApplyCarrierMissingBindingSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removal applyCarrierScheduleFact,
) operationplan.EffectNode {
	ref := removal.ref + "/binding-failed"
	return operationplan.EffectSequence(
		compileApplyCheckedStep(
			builder,
			ref+"/forward",
			operationplan.EffectStepForwardEffect,
		),
		statefile.checkedEnsure(ref+"/statefile"),
		builder.Step(ref+"/host", operationplan.EffectStepExternal),
		compileApplyCheckedStep(
			builder,
			ref+"/classify",
			operationplan.EffectStepObservation,
		),
		compileApplyCarrierAttemptPersistenceSchedule(
			builder,
			statefile,
			ref+"/attempt",
		),
		builder.Step(ref+"/failure", operationplan.EffectStepTerminal),
	)
}

func compileApplyCarrierPreparedHostSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removal applyCarrierScheduleFact,
) operationplan.EffectNode {
	ref := removal.ref + "/prepared"
	return operationplan.EffectSequence(
		compileApplyCheckedStepWithFailureCleanup(
			builder,
			ref+"/baselines",
			operationplan.EffectStepObservation,
		),
		compileApplyCheckedStepWithFailureCleanup(
			builder,
			ref+"/forward",
			operationplan.EffectStepForwardEffect,
		),
		statefile.checkedEnsureWithFailureCleanup(ref+"/statefile"),
		statefile.checkedPublicationWithFailureCleanup(ref+"/statefile/pending"),
		compileApplyCheckedStepWithFailureCleanup(
			builder,
			ref+"/context-before-host",
			operationplan.EffectStepObservation,
		),
		statefile.checkedValidationWithFailureCleanup(ref+"/statefile/pre-host"),
		builder.Step(ref+"/host", operationplan.EffectStepExternal),
		builder.Step(ref+"/statefile/post-host/validate", operationplan.EffectStepValidateDescendant),
		builder.Choice(
			ref+"/post-host-outcome",
			builder.Step(ref+"/post-host-success", operationplan.EffectStepNoOp),
			operationplan.EffectSequence(
				builder.Step(
					ref+"/post-host-failure/classify",
					operationplan.EffectStepObservation,
				),
				builder.Step(ref+"/post-host-failure", operationplan.EffectStepTerminal),
			),
			builder.Step(ref+"/post-host-canceled", operationplan.EffectStepTerminal),
		),
		builder.Step(
			ref+"/post-host-observation",
			operationplan.EffectStepObservation,
		),
		builder.Step(ref+"/classify", operationplan.EffectStepObservation),
		builder.Choice(
			ref+"/classify-outcome",
			builder.Step(ref+"/classify-usable", operationplan.EffectStepNoOp),
			builder.Step(ref+"/classify-failure", operationplan.EffectStepTerminal),
		),
		builder.Step(ref+"/retained-boundary", operationplan.EffectStepObservation),
		compileApplyCheckedStep(
			builder,
			ref+"/attempt-record",
			operationplan.EffectStepObservation,
		),
		compileApplyCarrierAttemptPersistenceSchedule(
			builder,
			statefile,
			ref+"/attempt",
		),
		builder.Choice(
			ref+"/attempt-outcome",
			compileApplyCarrierRetirementSchedule(
				builder,
				statefile,
				removal,
				false,
			),
			builder.Step(
				ref+"/attempt-failure",
				operationplan.EffectStepTerminal,
			),
		),
	)
}

func compileApplyCarrierAttemptPersistenceSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	ref string,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		statefile.checkedValidation(ref+"/pre-persistence"),
		statefile.checkedPublication(ref+"/persistence"),
		statefile.checkedValidation(ref+"/post-persistence"),
	)
}

func compileApplyCarrierRetirementSchedule(
	builder *operationplan.EffectStructureBuilder,
	statefile *applyStatefileSchedule,
	removal applyCarrierScheduleFact,
	cleanupOnFailure bool,
) operationplan.EffectNode {
	checkedStep := compileApplyCheckedStep
	if cleanupOnFailure {
		checkedStep = compileApplyCheckedStepWithFailureCleanup
	}
	checkedValidation := statefile.checkedValidation
	checkedPublication := statefile.checkedPublication
	if cleanupOnFailure {
		checkedValidation = statefile.checkedValidationWithFailureCleanup
		checkedPublication = statefile.checkedPublicationWithFailureCleanup
	}
	nodes := []operationplan.EffectNode{
		checkedValidation(removal.ref + "/statefile/pre-retirement"),
		checkedPublication(removal.ref + "/statefile/retirement"),
		checkedValidation(removal.ref + "/statefile/post-retirement"),
	}
	if removal.claimStore == durablecarrier.ClaimStoreGlobalRegistry {
		nodes = append(
			[]operationplan.EffectNode{
				checkedStep(
					builder,
					removal.ref+"/derive-global-retirement",
					operationplan.EffectStepObservation,
				),
			},
			nodes...,
		)
		nodes = append(
			nodes,
			checkedStep(
				builder,
				removal.ref+"/global-registry-retirement",
				operationplan.EffectStepPersistence,
			),
			checkedValidation(removal.ref+"/statefile/post-registry"),
		)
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

func compileApplyCheckedStep(
	builder *operationplan.EffectStructureBuilder,
	ref string,
	kind operationplan.EffectStepKind,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		builder.Step(ref, kind),
		compileApplyFailFastChoice(builder, ref+"/outcome"),
	)
}

func compileApplyCheckedStepWithFailureCleanup(
	builder *operationplan.EffectStructureBuilder,
	ref string,
	kind operationplan.EffectStepKind,
) operationplan.EffectNode {
	return operationplan.EffectSequence(
		builder.Step(ref, kind),
		compileApplyFailFastChoiceWithFailureCleanup(builder, ref+"/outcome"),
	)
}

func compileApplyFailFastChoice(
	builder *operationplan.EffectStructureBuilder,
	ref string,
) operationplan.EffectNode {
	return builder.Choice(
		ref,
		builder.Step(ref+"/success", operationplan.EffectStepNoOp),
		builder.Step(ref+"/failure", operationplan.EffectStepTerminal),
	)
}

func compileApplyFailFastChoiceWithFailureCleanup(
	builder *operationplan.EffectStructureBuilder,
	ref string,
) operationplan.EffectNode {
	return builder.Choice(
		ref,
		builder.Step(ref+"/success", operationplan.EffectStepNoOp),
		operationplan.EffectSequence(
			builder.Step(ref+"/failure-cleanup", operationplan.EffectStepCleanup),
			builder.Step(ref+"/failure", operationplan.EffectStepTerminal),
		),
	)
}

type applyStatefileSchedule struct {
	builder *operationplan.EffectStructureBuilder
	bound   bool
	err     error
}

func (schedule *applyStatefileSchedule) checkedEnsure(prefix string) operationplan.EffectNode {
	return schedule.checkedEnsureWithCleanup(prefix, false)
}

func (schedule *applyStatefileSchedule) checkedEnsureWithFailureCleanup(
	prefix string,
) operationplan.EffectNode {
	return schedule.checkedEnsureWithCleanup(prefix, true)
}

func (schedule *applyStatefileSchedule) checkedEnsureWithCleanup(
	prefix string,
	cleanupOnFailure bool,
) operationplan.EffectNode {
	if schedule == nil || schedule.builder == nil {
		return operationplan.EffectSequence()
	}

	authority := schedule.ensure(prefix)
	outcome := compileApplyFailFastChoice(schedule.builder, prefix+"/ensure-outcome")
	if cleanupOnFailure {
		outcome = compileApplyFailFastChoiceWithFailureCleanup(
			schedule.builder,
			prefix+"/ensure-outcome",
		)
	}
	return operationplan.EffectSequence(authority, outcome)
}

func (schedule *applyStatefileSchedule) checkedValidation(prefix string) operationplan.EffectNode {
	return compileApplyCheckedStep(schedule.builder, prefix+"/validate", operationplan.EffectStepValidateDescendant)
}

func (schedule *applyStatefileSchedule) checkedValidationWithFailureCleanup(prefix string) operationplan.EffectNode {
	return compileApplyCheckedStepWithFailureCleanup(schedule.builder, prefix+"/validate", operationplan.EffectStepValidateDescendant)
}

func (schedule *applyStatefileSchedule) checkedPublication(prefix string) operationplan.EffectNode {
	return compileApplyCheckedStep(schedule.builder, prefix+"/publish", operationplan.EffectStepPublishDescendant)
}

func (schedule *applyStatefileSchedule) checkedPublicationWithFailureCleanup(prefix string) operationplan.EffectNode {
	return compileApplyCheckedStepWithFailureCleanup(schedule.builder, prefix+"/publish", operationplan.EffectStepPublishDescendant)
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

func applyCarrierScheduleFacts(
	actions []carrierabsence.Action,
) ([]applyCarrierScheduleFact, error) {
	return applyCarrierScheduleFactsForOwner(actions, projectCarrierRetirementCore)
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
