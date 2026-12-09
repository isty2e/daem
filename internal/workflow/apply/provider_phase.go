package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type providerPhaseExecution struct {
	state                         durable.Snapshot
	claims                        durablecarrier.GlobalCarrierClaims
	attempts                      []durableattempt.HostRouteAttempt
	leases                        *mutation.LeaseSet
	authorityEvidence             applyAuthorityEvidence
	firstEffectRevisions          mutation.RevisionSet
	currentContinuation           applyContinuationPlan
	narrowedSchedule              *applyForwardEffectSchedule
	approvedReport                *CommandResult
	rebound                       bool
	uncompensatedEffectsAttempted bool
}

func providerInstallActions(
	prerequisites []readiness.MCPProviderPrerequisite,
) ([]reconcile.RelationAction, error) {
	result := make([]reconcile.RelationAction, 0, len(prerequisites))
	seen := make(map[string]struct{}, len(prerequisites))
	for _, prerequisite := range prerequisites {
		action, present, err := prerequisite.InstallAction()
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		key := action.Subject().String() + "\x00" + action.RouteRequest().RouteID()
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, action)
	}
	return result, nil
}

func prepareMCPProviderPrerequisiteActions(
	current commandPlan,
	preflight recoveryProvenancePreflight,
) ([]reconcile.RelationAction, error) {
	actions, err := providerInstallActions(current.assessment.ReservationMCPProviders())
	if err != nil {
		return nil, fmt.Errorf("resolve MCP provider prerequisite actions: %w", err)
	}
	if len(actions) == 0 {
		return actions, nil
	}
	if err := preflightRecoveryJournalProjectRoot(current, preflight); err != nil {
		return nil, fmt.Errorf("preflight MCP provider recovery authority: %w", err)
	}
	return actions, nil
}

func requireCurrentMCPProviders(
	prerequisites []readiness.MCPProviderPrerequisite,
) error {
	for _, prerequisite := range prerequisites {
		if prerequisite.State() == readiness.MCPProviderCurrent {
			continue
		}
		observation := prerequisite.Observation()
		return fmt.Errorf(
			"MCP provider %q is not current after prerequisite execution: state=%s reason=%s",
			observation.Contribution().SubjectID(),
			prerequisite.State(),
			prerequisite.Reason(),
		)
	}
	return nil
}

// providerStableFingerprint captures every disclosed operation fact that a
// provider prerequisite is not authorized to change. Carrier relation,
// provider-version, attempt-history, adoption, and global-claim facts are
// intentionally excluded because the prerequisite phase owns those changes.
func providerStableIdentity(
	planned commandPlan,
	operationContext reconcile.OperationContext,
) (operationplan.ProviderStableIdentityInput, error) {
	projectRoot, err := projectRootFingerprint(planned)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	targets := planned.context.Selection.Targets()
	targetValues := make([]string, 0, len(targets))
	for _, selected := range targets {
		targetValues = append(targetValues, string(selected))
	}
	managedPaths, err := marshalProviderStableFingerprintProjection(
		managedPathFingerprintRows(planned.assessment.Reconciliation.ManagedPaths()),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	aggregates, err := marshalProviderStableFingerprintProjection(
		aggregateFingerprintRows(planned.assessment.Reconciliation.Aggregates()),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	relationActions, err := marshalProviderStableFingerprintProjection(
		relationFingerprintRows(nonProviderRelationActions(planned)),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	carrierAbsences, err := marshalProviderStableFingerprintProjection(
		carrierAbsenceFingerprintRows(nonProviderCarrierAbsences(planned)),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	delegateActions, err := marshalProviderStableFingerprintProjection(
		delegateFingerprintRows(planned.result.Reconciliation.Delegates()),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	owner, err := marshalProviderStableFingerprintProjection(ownershipOwnerFingerprintFacts{
		StatefileAuthority: pathAuthorityFingerprintFactsFor(
			planned.assessment.Owner.StatefileAuthority(),
		),
		ManifestPath: planned.assessment.Owner.ManifestPath(),
	})
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	ownership, err := marshalProviderStableFingerprintProjection(
		ownershipFingerprintFacts(planned.assessment.Ownership),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	diagnostics, err := marshalProviderStableFingerprintProjection(
		diagnosticFingerprintRows(planned.result.Diagnostics),
	)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	projectRootJSON, err := marshalProviderStableFingerprintProjection(projectRoot)
	if err != nil {
		return operationplan.ProviderStableIdentityInput{}, err
	}
	return operationplan.ProviderStableIdentityInput{
		ManifestPath:     planned.result.ManifestPath,
		LockfilePath:     planned.result.LockfilePath,
		LockfileExplicit: planned.result.LockfileExplicit,
		StatePath:        planned.assessment.StatePath,
		Targets:          targetValues,
		ManageUnmanaged:  planned.context.ManageUnmanagedMatches,
		DelegateMode:     string(operationContext),
		ManagedPaths:     managedPaths,
		Aggregates:       aggregates,
		RelationActions:  relationActions,
		CarrierAbsences:  carrierAbsences,
		DelegateActions:  delegateActions,
		Owner:            owner,
		Ownership:        ownership,
		Diagnostics:      diagnostics,
		ProjectRoot:      projectRootJSON,
	}, nil
}

func providerStableFingerprint(planned commandPlan, purpose reconcile.OperationContext) (mutation.OperationFingerprint, error) {
	identity, err := providerStableIdentity(planned, purpose)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return operationplan.ProviderStableOperationFingerprint(identity)
}

func marshalProviderStableFingerprintProjection[T any](value T) (json.RawMessage, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("fingerprint post-provider apply plan: %w", err)
	}
	return json.RawMessage(payload), nil
}

func nonProviderRelationActions(planned commandPlan) []reconcile.RelationAction {
	providerCarriers := providerCarrierSubjects(planned)
	result := make([]reconcile.RelationAction, 0)
	for _, action := range planned.assessment.ReservationReconciliation().Relations() {
		if _, provider := providerCarriers[action.CarrierIdentity().CarrierSubject().String()]; provider {
			continue
		}
		result = append(result, action)
	}
	return result
}

func postProviderPlanningState(
	current durable.Snapshot,
	providerActions []reconcile.RelationAction,
) (durable.Snapshot, error) {
	// Scheduled invocations own their pending completion. This projection only
	// plans the later phases; observed claims and durable settlement stay in execution.
	for _, action := range providerActions {
		if !action.InvokesHostRoute() {
			continue
		}
		pending, matched := effectpreparation.MatchPendingCarrierInstall(current, action)
		if !matched {
			continue
		}
		next, _, err := current.WithoutPendingCarrierInstall(pending)
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("derive post-provider pending state: %w", err)
		}
		current = next
	}
	return current, nil
}

func finalRelationActions(
	planned commandPlan,
	current durable.Snapshot,
) ([]reconcile.RelationAction, error) {
	converged, _, err := effectpreparation.ConvergeCommittedGlobalCarrierInstalls(
		current,
		planned.assessment.GlobalCarrierClaims,
		planned.assessment.ReservationReconciliation().Relations(),
	)
	if err != nil {
		return nil, fmt.Errorf("derive final relation state: %w", err)
	}
	providerCarriers := providerCarrierSubjects(planned)
	result := make([]reconcile.RelationAction, 0)
	for _, action := range planned.assessment.ReservationReconciliation().Relations() {
		if isGlobalCarrierPromotionCandidate(current, action) {
			// Ordinary core consumes committed-claim completions. Native plans
			// keep them as explicit final registry and statefile work.
			if planned.nativePlan != nil || isGlobalCarrierPromotionCandidate(converged, action) {
				result = append(result, action)
			}
			continue
		}
		if _, provider := providerCarriers[action.CarrierIdentity().CarrierSubject().String()]; !provider {
			result = append(result, action)
		}
	}
	return result, nil
}

func nonProviderCarrierAbsences(planned commandPlan) []carrierabsence.Action {
	providerCarriers := providerCarrierSubjects(planned)
	result := make([]carrierabsence.Action, 0)
	for _, action := range planned.assessment.Reconciliation.CarrierAbsences() {
		carrier := action.Claim().Identity().CarrierSubject().String()
		if _, provider := providerCarriers[carrier]; provider {
			continue
		}
		result = append(result, action)
	}
	return result
}

func providerCarrierSubjects(planned commandPlan) map[string]struct{} {
	result := make(map[string]struct{}, len(planned.assessment.MCPProviders))
	for _, prerequisite := range planned.assessment.MCPProviders {
		result[prerequisite.Observation().Carrier().CarrierSubject().String()] = struct{}{}
	}
	maps.Copy(result, planned.settledProviderCarriers)
	return result
}

func requireSettledMCPProviderRelations(planned commandPlan) error {
	unsettled := providerCarrierSubjects(planned)
	for _, action := range planned.assessment.Reconciliation.Relations() {
		carrier := action.CarrierIdentity().CarrierSubject().String()
		if _, provider := unsettled[carrier]; !provider {
			continue
		}
		if action.Kind() != reconcile.ActionNoOp {
			return fmt.Errorf(
				"MCP provider relation %q is not settled after prerequisite execution: kind=%s reason=%s",
				action.Subject(),
				action.Kind(),
				action.Reason(),
			)
		}
		delete(unsettled, carrier)
	}
	for _, prerequisite := range planned.assessment.MCPProviders {
		carrier := prerequisite.Observation().Carrier().CarrierSubject().String()
		if _, missing := unsettled[carrier]; missing {
			return fmt.Errorf(
				"MCP provider relation %q is absent after prerequisite execution",
				prerequisite.Observation().Carrier().RelationSubject(),
			)
		}
	}
	if len(unsettled) != 0 {
		return fmt.Errorf("MCP provider relations %q are absent after prerequisite execution", slices.Sorted(maps.Keys(unsettled)))
	}
	return nil
}

func delegateFingerprintRows(
	actions []reconcile.DelegateAction,
) []delegateFingerprintFacts {
	rows := make([]delegateFingerprintFacts, 0, len(actions))
	for _, action := range actions {
		rows = append(rows, delegateFingerprintFacts{
			Subject:      action.Subject(),
			Target:       string(action.Target()),
			Scope:        string(action.Scope()),
			Plan:         delegatePlanFingerprint(action.Plan()),
			Status:       action.Disposition(),
			Outcome:      action.PolicyOutcome(),
			Risks:        action.Risks(),
			Dependencies: action.Dependencies(),
		})
	}
	return rows
}

func runMCPProviderPrerequisitePhase(
	ctx context.Context,
	current *commandPlan,
	providerActions []reconcile.RelationAction,
	reserved applyStateDirEffectPlan,
	currentInput CommandInput,
	execution preparedExecution,
	visibleAuthority applyAuthorityEvidence,
	effectPaths daempaths.Paths,
	store mutation.Store,
	leases *mutation.LeaseSet,
	firstEffectRevisions mutation.RevisionSet,
	executionGuard applyExecutionGuard,
	options runOptions,
	resolveConflicts ConflictAuthorizer,
	planWasDisclosed bool,
) (providerPhaseExecution, error) {
	result := providerPhaseExecution{
		state:                current.assessment.CurrentState,
		claims:               current.assessment.GlobalCarrierClaims,
		leases:               leases,
		firstEffectRevisions: firstEffectRevisions,
	}
	if current.assessment.Reconciliation.IsProspective() {
		return result, errProspectiveCarrierHandoff
	}
	if len(providerActions) == 0 {
		return result, requireCurrentMCPProviders(current.assessment.MCPProviders)
	}
	if options.validateRecoveryBarrier == nil {
		return result, fmt.Errorf("post-provider recovery barrier validation is required")
	}
	if options.nativeInvocations != nil && options.afterNativeProviders == nil {
		return result, fmt.Errorf("native provider execution requires its retained continuation")
	}
	stableBefore, err := providerStableFingerprint(*current, execution.operationContext)
	if err != nil {
		return result, err
	}
	providerState := current.assessment.CurrentState
	providerClaims := current.assessment.GlobalCarrierClaims
	providerOptions := options
	providerOptions.markExecutionAttempted = func() {
		result.uncompensatedEffectsAttempted = true
		options.markAttempted()
	}
	for _, action := range providerActions {
		nextState, nextClaims, attempts, routeErr := runHostRoutesAndPersistAttemptRecords(
			ctx,
			effectPaths,
			current.context.Lockfile,
			current.assessment.StatePath,
			providerState,
			current.assessment.Owner,
			providerClaims,
			[]reconcile.RelationAction{action},
			providerOptions,
		)
		providerState = nextState
		providerClaims = nextClaims
		result.state, result.claims = nextState, nextClaims
		result.attempts = append(result.attempts, attempts...)
		if routeErr != nil {
			return result, routeErr
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if options.afterNativeProviders != nil {
		// Native invocation layouts borrow this held set through the remaining work.
		result.currentContinuation, err = options.afterNativeProviders(ctx, providerState, providerClaims, stableBefore)
		return result, err
	}
	if err := leases.Release(); err != nil {
		return result, fmt.Errorf("release pre-provider mutation leases: %w", err)
	}
	result.rebound = true

	remainder, err := requalifySettledProviderRemainder(ctx, providerRemainderBasis{
		approved: *current, authority: visibleAuthority, reserved: reserved, actions: providerActions,
		state: providerState, claims: providerClaims, stable: stableBefore, purpose: execution.operationContext,
	}, currentInput, store, executionGuard, options.validateRecoveryBarrier, resolveConflicts, planWasDisclosed)
	if err != nil {
		result.approvedReport = remainder.approvedReport
		return result, err
	}
	*current = remainder.plan
	result.currentContinuation = remainder.schedule.continuation
	result.leases = remainder.leases
	result.authorityEvidence = remainder.authority
	result.firstEffectRevisions = remainder.revisions
	if len(current.result.DeferredOutputs) > len(currentInput.deferredOutputs) {
		result.narrowedSchedule = &remainder.schedule
	}
	return result, nil
}

func providerPhaseStale(disclosed bool, message string, cause error) error {
	if cause == nil {
		cause = errors.New(message)
	} else {
		cause = fmt.Errorf("%s: %w", message, cause)
	}
	return staleApplyError(disclosed, cause)
}

func validatePostProviderPlan(planned commandPlan) error {
	if err := rejectLocalSourceMutationOverlap(planned); err != nil {
		return err
	}
	if err := rejectUnsupportedCommandPlan(planned); err != nil {
		return err
	}
	if err := rejectBlockedRelationActions(planned.assessment.Reconciliation); err != nil {
		return err
	}
	if err := requireSettledMCPProviderRelations(planned); err != nil {
		return err
	}
	if err := rejectBlockedCarrierAdoptions(planned.assessment.Reconciliation); err != nil {
		return err
	}
	return rejectBlockedCarrierAbsences(
		planned.assessment.Reconciliation.CarrierAbsences(),
	)
}
