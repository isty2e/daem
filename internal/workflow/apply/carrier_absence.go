package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/mutation"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
	realizationdelegate "github.com/isty2e/daem/internal/realization/delegate"
	"github.com/isty2e/daem/internal/realization/effectpostcondition"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
)

type carrierAbsenceFingerprintFacts struct {
	RecordedHome           pathAuthorityFingerprintFacts `json:",omitzero"`
	ObservedNamespace      pathAuthorityFingerprintFacts `json:",omitzero"`
	StatefileAuthority     pathAuthorityFingerprintFacts
	ManifestPath           string
	CarrierSubject         topology.SubjectID
	RelationSubject        topology.SubjectID
	Target                 string
	Scope                  string
	SourceNamespace        string
	RelationSubjectKey     string
	ManagedInstanceKey     string
	InstallRequest         realizationdelegate.Request
	Provenance             durablecarrier.ClaimProvenance
	Desired                carrierabsence.DesiredRelationState
	Decision               carrierabsence.Decision
	ObservationPresent     bool
	CorrelationState       observerelation.CorrelationState
	CorrelationReason      observerelation.ReasonCode
	EvidenceAvailability   observerelation.InventoryAvailability
	EvidenceFreshness      observerelation.EvidenceFreshness
	Watchpoints            []observerelation.Watchpoint
	DaemKnownConsumers     []carrierConsumerFingerprintFacts
	RemovalOperation       *carrierRemovalOperationFingerprintFacts
	RemovalRequest         realizationdelegate.Request
	PendingRemoval         *carrierPendingRemovalFingerprintFacts
	PreservesSharedCarrier bool
	RemovedEffects         []string
	RetainedEffects        []string
	NonClaims              []string
	InvokesHostRoute       bool
	RetiresClaim           bool
	StateOnly              bool
	VerifiesPendingRemoval bool
	BlocksOrdinaryApply    bool
}

type carrierConsumerFingerprintFacts struct {
	StatefileAuthority pathAuthorityFingerprintFacts
	ManifestPath       string
	RelationSubject    topology.SubjectID
	ManagedInstanceKey string
}

type carrierRemovalOperationFingerprintFacts struct {
	Operation            lock.OperationKind
	Actuation            lock.ActuationKind
	Authority            lock.AuthorityKind
	Route                lock.RouteContractRef
	HostCompatibility    lock.HostCompatibilityConstraint
	Preconditions        []string
	EffectEnvelope       lock.EffectEnvelopeClass
	EffectPostconditions []effectpostcondition.Requirement
	Idempotency          lock.IdempotencyContract
	Verification         lock.VerificationContract
	TrustActivation      lock.TrustActivationRequirement
	Recovery             lock.OperationRecoveryClass
}

type carrierPendingRemovalFingerprintFacts struct {
	RemovalRequest       realizationdelegate.Request
	EffectPostconditions []effectpostcondition.Requirement
	EffectBaselines      []carrierEffectBaselineFingerprintFacts
}

type carrierEffectBaselineFingerprintFacts struct {
	Requirement effectpostcondition.Requirement
	State       durablecarrier.EffectBaselineState
	ContentHash string
}

func carrierAbsenceFingerprintRows(
	actions []carrierabsence.Action,
) []carrierAbsenceFingerprintFacts {
	rows := make([]carrierAbsenceFingerprintFacts, 0, len(actions))
	for _, action := range actions {
		claim := action.Claim()
		identity := claim.Identity()
		expected := identity.ExpectedRelation()
		route := action.RouteAdmission()
		fact := carrierAbsenceFingerprintFacts{
			RecordedHome:           pathAuthorityFingerprintFactsFor(claim.CodexHome().Identity()),
			StatefileAuthority:     pathAuthorityFingerprintFactsFor(claim.Owner().StatefileAuthority()),
			ManifestPath:           claim.Owner().ManifestPath(),
			CarrierSubject:         identity.CarrierSubject(),
			RelationSubject:        identity.RelationSubject(),
			Target:                 string(action.Target()),
			Scope:                  string(action.Scope()),
			SourceNamespace:        identity.SourceNamespace(),
			RelationSubjectKey:     string(expected.SubjectKey()),
			ManagedInstanceKey:     string(expected.ManagedInstanceKey()),
			InstallRequest:         claim.InstallRequest(),
			Provenance:             claim.Provenance(),
			Desired:                action.Desired(),
			Decision:               action.Decision(),
			DaemKnownConsumers:     carrierConsumerFingerprintRows(action.Occupancy().DaemKnownConsumers()),
			RemovalRequest:         route.Request(),
			PreservesSharedCarrier: route.PreservesSharedCarrier(),
			RemovedEffects:         route.RemovedEffects(),
			RetainedEffects:        route.RetainedEffects(),
			NonClaims:              action.NonClaims(),
			InvokesHostRoute:       action.InvokesHostRoute(),
			RetiresClaim:           action.RetiresClaim(),
			StateOnly:              action.StateOnly(),
			VerifiesPendingRemoval: action.VerifiesPendingRemoval(),
			BlocksOrdinaryApply:    action.BlocksOrdinaryApply(),
		}
		if observation, present := action.Observation(); present {
			fact.ObservedNamespace = pathAuthorityFingerprintFactsFor(observation.Result.Namespace().Identity())
			fact.ObservationPresent = true
			fact.CorrelationState = observation.Result.State()
			fact.CorrelationReason = observation.Result.Reason()
			fact.EvidenceAvailability = observation.Result.EvidenceAvailability()
			fact.EvidenceFreshness = observation.Result.EvidenceFreshness()
			fact.Watchpoints = observation.Result.Watchpoints()
		}
		if route.Status() == carrierabsence.RouteAdmitted {
			operation := route.Operation()
			fact.RemovalOperation = &carrierRemovalOperationFingerprintFacts{
				Operation:            operation.Operation(),
				Actuation:            operation.Actuation(),
				Authority:            operation.Authority(),
				Route:                operation.Route(),
				HostCompatibility:    operation.HostCompatibility(),
				Preconditions:        operation.Preconditions(),
				EffectEnvelope:       operation.EffectEnvelope(),
				EffectPostconditions: operation.EffectPostconditions().Requirements(),
				Idempotency:          operation.Idempotency(),
				Verification:         operation.Verification(),
				TrustActivation:      operation.TrustActivation(),
				Recovery:             operation.Recovery(),
			}
		}
		if pending, present := action.PendingRemoval(); present {
			baselines := pending.EffectBaselines().Baselines()
			baselineFacts := make([]carrierEffectBaselineFingerprintFacts, 0, len(baselines))
			for _, baseline := range baselines {
				contentHash, _ := baseline.ContentHash()
				baselineFacts = append(baselineFacts, carrierEffectBaselineFingerprintFacts{
					Requirement: baseline.Requirement(),
					State:       baseline.State(),
					ContentHash: string(contentHash),
				})
			}
			fact.PendingRemoval = &carrierPendingRemovalFingerprintFacts{
				RemovalRequest:       pending.RemoveRequest(),
				EffectPostconditions: pending.EffectPostconditions().Requirements(),
				EffectBaselines:      baselineFacts,
			}
		}
		rows = append(rows, fact)
	}
	return rows
}

func carrierRemovalScheduleFingerprint(
	action carrierabsence.Action,
) (mutation.OperationFingerprint, error) {
	projection, err := marshalApplyFingerprintProjection(
		carrierAbsenceFingerprintRows([]carrierabsence.Action{action}),
	)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return mutation.NewOperationFingerprint(projection), nil
}

func carrierConsumerFingerprintRows(
	consumers []durablecarrier.CarrierConsumer,
) []carrierConsumerFingerprintFacts {
	rows := make([]carrierConsumerFingerprintFacts, 0, len(consumers))
	for _, consumer := range consumers {
		rows = append(rows, carrierConsumerFingerprintFacts{
			StatefileAuthority: pathAuthorityFingerprintFactsFor(consumer.Owner().StatefileAuthority()),
			ManifestPath:       consumer.Owner().ManifestPath(),
			RelationSubject:    consumer.RelationSubject(),
			ManagedInstanceKey: string(consumer.ManagedInstanceKey()),
		})
	}
	return rows
}

func stateOnlyCarrierClaimRetirements(
	actions []carrierabsence.Action,
) (
	project []durablecarrier.ManagedCarrierClaim,
	global []durablecarrier.ManagedCarrierClaim,
	err error,
) {
	for index, action := range actions {
		if err := action.Validate(); err != nil {
			return nil, nil, fmt.Errorf("state-only carrier absence[%d]: %w", index, err)
		}
		if !action.StateOnly() {
			continue
		}
		if !action.RetiresClaim() {
			return nil, nil, fmt.Errorf(
				"state-only carrier absence[%d] does not retire its exact claim",
				index,
			)
		}
		switch action.Claim().Identity().ClaimStore() {
		case durablecarrier.ClaimStoreProjectStatefile:
			project = append(project, action.Claim())
		case durablecarrier.ClaimStoreGlobalRegistry:
			global = append(global, action.Claim())
		default:
			return nil, nil, fmt.Errorf(
				"state-only carrier absence[%d] has unsupported scope %q",
				index,
				action.Scope(),
			)
		}
	}
	return project, global, nil
}

func retireAlreadyAbsentProjectClaim(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	result *carrierRemovalResult,
	execution *applyContinuationExecution,
	ref string,
) error {
	if !action.StateOnly() || action.Claim().Identity().ClaimStore() != durablecarrier.ClaimStoreProjectStatefile {
		return fmt.Errorf("project carrier retirement requires an already-absent project action")
	}
	if err := scheduledCarrierRemovalForward(execution, ref+"/forward", func() error {
		if input.ValidateBeforeEffects == nil {
			return fmt.Errorf("project carrier retirement effect validation is required")
		}
		return input.ValidateBeforeEffects(ctx, mutation.PhysicalAuthoritySet{})
	}, nil); err != nil {
		return err
	}
	authority := input.StatefileAuthority
	if authority == nil {
		return fmt.Errorf("project carrier retirement statefile authority is required")
	}
	if err := scheduledCarrierRemovalEnsure(ctx, execution, ref+"/statefile", authority, nil); err != nil {
		return err
	}
	if err := scheduledCarrierRemovalStatefileValidation(ctx, execution, ref+"/statefile/pre-retirement", authority, nil); err != nil {
		return err
	}
	if err := scheduledCarrierRemovalStatefilePublication(execution, ref+"/statefile/retirement", func() error {
		entry, err := authority.EntryForCommit()
		if err != nil {
			return err
		}
		input.markAttempted()
		next, err := execute.CommitRetiredProjectCarrierClaims(ctx, filesystem(input), entry, result.State, []durablecarrier.ManagedCarrierClaim{action.Claim()}, input.StatefileCodec)
		if err != nil {
			return err
		}
		result.State = next
		result.ActionCount++
		return nil
	}, nil); err != nil {
		return err
	}
	return scheduledCarrierRemovalStatefileValidation(ctx, execution, ref+"/statefile/post-retirement", authority, nil)
}

func retireClaim(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	pending durablecarrier.PendingCarrierRemoval,
	authority *statefileEffectAuthority,
	result *carrierRemovalResult,
	execution *applyContinuationExecution,
	ref string,
	failureCleanup func() error,
) error {
	store := action.Claim().Identity().ClaimStore()
	if store != durablecarrier.ClaimStoreProjectStatefile && store != durablecarrier.ClaimStoreGlobalRegistry {
		return fmt.Errorf("carrier removal scope %q is unsupported", action.Scope())
	}
	var expected durablecarrier.GlobalCarrierClaims
	if store == durablecarrier.ClaimStoreGlobalRegistry {
		if err := scheduledCarrierRemovalCallWithFailureCleanup(
			execution,
			ref+"/derive-global-retirement",
			operationplan.EffectStepObservation,
			func() error {
				if input.RemoveGlobalClaim == nil {
					return fmt.Errorf("global carrier removal registry capability is required")
				}
				var changed bool
				var err error
				expected, changed, err = result.GlobalClaims.WithoutClaim(action.Claim())
				if err != nil {
					return fmt.Errorf("derive retired global carrier registry: %w", err)
				}
				if !changed {
					return fmt.Errorf("derive retired global carrier registry: exact claim is absent")
				}
				return nil
			},
			failureCleanup,
		); err != nil {
			return err
		}
	}
	if err := scheduledCarrierRemovalStatefileValidation(
		ctx,
		execution,
		ref+"/statefile/pre-retirement",
		authority,
		failureCleanup,
	); err != nil {
		return err
	}
	if err := scheduledCarrierRemovalStatefilePublication(
		execution,
		ref+"/statefile/retirement",
		func() error {
			entry, err := authority.EntryForCommit()
			if err != nil {
				return err
			}
			input.markAttempted()
			var next durable.Snapshot
			if store == durablecarrier.ClaimStoreProjectStatefile {
				next, err = execute.CommitRetiredProjectCarrierRemoval(
					ctx,
					filesystem(input),
					entry,
					result.State,
					pending,
					input.StatefileCodec,
				)
			} else {
				next, err = execute.CommitClearedGlobalCarrierRemovalPending(
					ctx,
					filesystem(input),
					entry,
					result.State,
					pending,
					input.StatefileCodec,
				)
			}
			if err != nil {
				return err
			}
			result.State = next
			return nil
		},
		failureCleanup,
	); err != nil {
		return err
	}
	if err := scheduledCarrierRemovalStatefileValidation(
		ctx,
		execution,
		ref+"/statefile/post-retirement",
		authority,
		failureCleanup,
	); err != nil {
		return err
	}
	if store == durablecarrier.ClaimStoreProjectStatefile {
		return nil
	}
	if err := scheduledCarrierRemovalCallWithFailureCleanup(
		execution,
		ref+"/global-registry-retirement",
		operationplan.EffectStepPersistence,
		func() error {
			current := result.GlobalClaims
			registry, err := input.RemoveGlobalClaim(
				ctx,
				current,
				action.Claim(),
			)
			if err != nil {
				result.GlobalClaims, err = globalCarrierClaimsAfterPersistence(
					current,
					expected,
					registry,
					err,
				)
				return fmt.Errorf("retire global carrier claim: %w", err)
			}
			if !registry.Equal(expected) {
				return fmt.Errorf(
					"retire global carrier claim: registry returned an inexact successor",
				)
			}
			result.GlobalClaims = registry
			return nil
		},
		failureCleanup,
	); err != nil {
		return err
	}
	return scheduledCarrierRemovalStatefileValidation(
		ctx,
		execution,
		ref+"/statefile/post-registry",
		authority,
		failureCleanup,
	)
}

func runAfterCarrierClaimRetirements(
	ctx context.Context,
	paths daempaths.Paths,
	locked lock.File,
	selection targetselection.Selection,
	stateResult execute.ApplyResult,
	carrierOwner stateauthority.Authority,
	globalClaims durablecarrier.GlobalCarrierClaims,
	globalRetirements []durablecarrier.ManagedCarrierClaim,
	globalAdoptions []durablecarrier.ManagedCarrierClaim,
	reconciliation reconcile.Result,
	relationObservations observerelation.Batch,
	options runOptions,
) (runResult, error) {
	retired, err := runCarrierClaimRetirements(ctx, paths, stateResult, globalClaims, globalRetirements,
		reconciliation.CarrierAbsences(), relationObservations, options)
	if err != nil {
		return retired, err
	}
	next, err := runHostRoutesOrderDelegatesAndPersistAttemptRecords(
		ctx, paths, locked, selection, retired.StatePath, retired.State,
		carrierOwner, retired.GlobalCarrierClaims, retired.ActionCount, reconciliation, options,
	)
	next.HostRouteAttempts = append(retired.HostRouteAttempts, next.HostRouteAttempts...)
	next.CarrierRecordRetirements = retired.CarrierRecordRetirements
	if err != nil {
		return next, err
	}
	adoptionPlan := globalCarrierSettlementPlan{}
	if len(globalAdoptions) != 0 {
		adoptionPlan, err = newGlobalCarrierBatchSettlementPlan(globalCarrierSettlementAdoption,
			paths.CarrierClaimRegistryPath, next.GlobalCarrierClaims, globalAdoptions)
		if err != nil {
			return next, err
		}
	}
	nextGlobalClaims, adoptionCount, err := commitGlobalCarrierAdoptions(ctx, paths,
		next.GlobalCarrierClaims, globalAdoptions, adoptionPlan, options)
	next.GlobalCarrierClaims = nextGlobalClaims
	next.ActionCount += adoptionCount
	return next, err
}

func runCarrierClaimRetirements(
	ctx context.Context,
	paths daempaths.Paths,
	stateResult execute.ApplyResult,
	globalClaims durablecarrier.GlobalCarrierClaims,
	globalRetirements []durablecarrier.ManagedCarrierClaim,
	actions []carrierabsence.Action,
	relationObservations observerelation.Batch,
	options runOptions,
) (result runResult, resultErr error) {
	result = runResult{
		ActionCount:         stateResult.ActionCount,
		StatePath:           stateResult.StatePath,
		State:               stateResult.State,
		GlobalCarrierClaims: globalClaims,
	}
	defer func() {
		var recordOnly []carrierabsence.Action
		for _, action := range actions {
			if action.RetiresRecordOnly() {
				recordOnly = append(recordOnly, action)
			}
		}
		result.CarrierRecordRetirements = result.confirmedCarrierRetirements(recordOnly, resultErr)
	}()

	retirementPlan := globalCarrierSettlementPlan{}
	if len(globalRetirements) != 0 {
		var err error
		retirementPlan, err = newGlobalCarrierBatchSettlementPlan(
			globalCarrierSettlementRetirement,
			paths.CarrierClaimRegistryPath,
			globalClaims,
			globalRetirements,
		)
		if err != nil {
			return runResult{}, err
		}
	}
	nextGlobalClaims, globalRetirementCount, err := commitGlobalCarrierRetirements(
		ctx,
		paths,
		globalClaims,
		globalRetirements,
		retirementPlan,
		options,
	)
	result.GlobalCarrierClaims = nextGlobalClaims
	result.ActionCount += globalRetirementCount
	if err != nil {
		return result, err
	}
	removalInput := carrierRemovalInput{
		Paths:                  paths,
		StatePath:              stateResult.StatePath,
		SelectedRoot:           paths.ManifestRoot,
		Current:                stateResult.State,
		StatefileCodec:         options.physicalStateCodec,
		GlobalClaims:           nextGlobalClaims,
		Actions:                actions,
		RelationAuthorityPaths: relationObservations.AuthorityPaths(),
		ProjectRoot:            options.projectRoot,
		Adapter:                options.CarrierRemovalAdapter,
		Executor:               options.HostRouteExecutor,
		Observer:               options.CarrierRemovalObserver,
		BaselineObserver:       options.CarrierRemovalBaselineObserver,
		RemoveGlobalClaim: func(
			ctx context.Context,
			expected durablecarrier.GlobalCarrierClaims,
			claim durablecarrier.ManagedCarrierClaim,
		) (durablecarrier.GlobalCarrierClaims, error) {
			store, storeErr := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
			if storeErr != nil {
				return durablecarrier.GlobalCarrierClaims{}, storeErr
			}
			return store.RetireAllIfCurrent(
				ctx,
				expected,
				[]durablecarrier.ManagedCarrierClaim{claim},
			)
		},
		ValidateBeforeEffects:     options.validateBeforeEffects,
		ReserveStatefileAuthority: options.reserveStatefileAuthority,
		StatefileAuthority:        options.statefileAuthority,
		MarkExecutionAttempted:    options.markExecutionAttempted,
		NativeInvocations:         options.nativeInvocations,
	}
	var removalResult carrierRemovalResult
	if options.requireContinuation {
		removalResult, err = runScheduledCarrierRemovals(
			ctx,
			removalInput,
			options.preparedContinuation,
			options.currentContinuation,
		)
	} else {
		removalResult, err = runCarrierRemovals(ctx, removalInput)
	}
	result.State = removalResult.State
	result.GlobalCarrierClaims = removalResult.GlobalClaims
	result.HostRouteAttempts = removalResult.Attempts
	result.ActionCount += removalResult.ActionCount
	return result, err
}

func (result runResult) confirmedCarrierRetirements(
	actions []carrierabsence.Action,
	commitErr error,
) []durablecarrier.ManagedCarrierClaim {
	if result.StatePath == "" || len(actions) == 0 {
		return nil
	}

	active := result.State.ManagedCarrierClaims()
	global := result.GlobalCarrierClaims.Claims()
	pending := result.State.PendingCarrierRemovals()
	remaining := make(map[durablecarrier.CarrierFactKey][]durablecarrier.ManagedCarrierClaim, len(active)+len(global)+len(pending))
	for _, claim := range append(active, global...) {
		key := claim.FactKey()
		remaining[key] = append(remaining[key], claim)
	}
	for _, removal := range pending {
		claim := removal.Claim()
		key := claim.FactKey()
		remaining[key] = append(remaining[key], claim)
	}

	var retired []durablecarrier.ManagedCarrierClaim
	for _, action := range actions {
		claim := action.Claim()
		if !slices.ContainsFunc(remaining[claim.FactKey()], claim.ExactEqual) &&
			!globalCarrierMembershipUnconfirmed(commitErr, claim) {
			retired = append(retired, claim)
		}
	}
	return retired
}

func commitGlobalCarrierRetirements(
	ctx context.Context,
	paths daempaths.Paths,
	current durablecarrier.GlobalCarrierClaims,
	claims []durablecarrier.ManagedCarrierClaim,
	plan globalCarrierSettlementPlan,
	options runOptions,
) (durablecarrier.GlobalCarrierClaims, int, error) {
	registryPath := paths.CarrierClaimRegistryPath
	return executeGlobalCarrierBatchSettlement(
		ctx,
		plan,
		globalCarrierSettlementRetirement,
		registryPath,
		claims,
		current,
		guardedGlobalCarrierBatch(ctx, paths, claims, options, func() (durablecarrier.GlobalCarrierClaims, int, error) {
			successor, err := current.RetireClaims(claims)
			if err != nil {
				return current, 0, err
			}
			if err := ctx.Err(); err != nil {
				return current, 0, err
			}
			options.markAttempted()
			store, err := carrierclaimstore.New(registryPath)
			if err != nil {
				return current, 0, err
			}
			observed, persistErr := store.RetireAllIfCurrent(ctx, current, claims)
			next, persistErr := globalCarrierClaimsAfterPersistence(
				current,
				successor,
				observed,
				persistErr,
			)
			if persistErr != nil {
				return next, 0, fmt.Errorf("commit global carrier retirements: %w", persistErr)
			}
			return next, len(claims), nil
		}),
	)
}
