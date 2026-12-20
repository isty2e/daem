package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute"
	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	"github.com/isty2e/daem/internal/effect/mutation"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/operationplan"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	projectionbuild "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type nativePlanInputs struct {
	state          effectpreparation.NativeApplyStatePreparation
	admission      nativeoperation.ForwardDocumentAdmission
	codecs         aggregate.CodecCatalog
	stateCodec     durable.SnapshotCodec
	statefileCodec statefile.PhysicalCodec
	stateDocuments []aggregate.DocumentAddress
	opaque         bool
	prefix         effectpreparation.NativeApplyStatePreparation
	suffix         []effectpreparation.AggregateEffect
	orders         []selecteddoc.SelectedDocumentEdit
}

func rejectUnsupportedCommandPlan(planned commandPlan) error {
	if planned.nativePlan != nil {
		return nil
	}
	if planned.assessment.UsesNativeDocuments() {
		return effectpreparation.ErrNativeOperationRequired
	}
	return execute.RejectUnsupportedActions(planned.assessment.Reconciliation)
}

func maximumCommandForwardValidationCount(current commandPlan, ordinary execute.ApplyInput) (int, error) {
	if current.nativePlan == nil {
		return execute.MaximumForwardEffectValidationCount(ordinary)
	}
	input, err := nativeApplyInputFor(current)
	if err != nil {
		return 0, err
	}
	return nativeoperation.MaximumNativeForwardEffectValidationCount(input)
}

func prepareCommandApplyEffectPlan(current commandPlan, ordinary execute.ApplyInput) (applyprogram.Plan, error) {
	if current.nativePlan == nil {
		return execute.PrepareApplyEffectPlan(ordinary)
	}
	input, err := nativePrefixApplyInputFor(current)
	if err != nil {
		return applyprogram.Plan{}, err
	}
	return nativeoperation.PrepareNativeApplyEffectPlan(input)
}

func checkDocumentProposal(assessment readiness.Assessment) (*nativeoperation.DocumentProposalConflict, error) {
	groups := assessment.Documents.Groups()
	if len(groups) == 0 {
		return nil, nil
	}
	return nativeoperation.CheckDocumentProposal(assessment.Reconciliation, groups)
}

func documentConflictDiagnostic(conflict *nativeoperation.DocumentProposalConflict) (findings.Diagnostic, error) {
	id, _, key := topologyprojection.AgentConfigKeyIdentity(conflict.Subject)
	if !key {
		var ok bool
		id, ok = topologyprojection.EntityID(conflict.Subject)
		if !ok {
			return findings.Diagnostic{}, fmt.Errorf("document proposal conflict has no configuration identity")
		}
	}
	detail := conflict.Cause.Error()
	next := "use separate paths or non-overlapping managed keys, or retire the previous management first"
	switch cause := conflict.Cause.(type) {
	case *nativeoperation.WholeDocumentConflict:
		reason := nativeDocumentConflictReason(cause.Kind)
		detail = reason.detail()
		next = reason.repairInstruction()
	case *nativeoperation.DocumentAdmissionError:
		if _, removing := cause.RemovedAgentConfig(); removing {
			next = "to keep the file, use unmanage with the recorded target and scope, then preview release for the same configuration"
		}
	}
	return findings.Diagnostic{
		Severity: findings.SeverityError, Code: string(reconcile.ReasonDestinationConflict),
		EntityID: id, Target: conflict.Document.Target(), Scope: conflict.Document.Scope(),
		Detail: detail, NextStep: next,
	}, nil
}

func documentSupportError(err error) error {
	var conflict *nativeoperation.WholeDocumentConflict
	if errors.As(err, &conflict) {
		return errors.Join(nativeSupportError{nativeDocumentConflictReason(conflict.Kind)}, err)
	}
	return err
}

type hostSettingsPlan struct {
	private     []relationobserve.AuthorityPath
	invocations map[setting.CarrierWrite]relationhost.NativeSettingsRewrites
}

// bindHostSettings joins the scheduled writes to this generation's protection
// and retains the same paths for the lease and exceptions for dispatch.
func bindHostSettings(ctx context.Context, planned commandPlan) (hostSettingsPlan, error) {
	assessment := planned.assessment
	native := assessment.UsesNativeDocuments()
	var documents nativeconfig.HostDocuments
	if native {
		documents = nativeconfig.ProtectedDocuments(assessment.Preservation, assessment.NativeApproval, assessment.NativeUnavailable)
	}
	writes := setting.CarrierWrites(assessment.ReservationReconciliation().Relations(), assessment.Reconciliation.CarrierAbsences())
	var bound hostSettingsPlan
	budget := planned.context.physicalBudget
	if native && (len(writes) != 0 || len(assessment.Sequences.Separate) != 0) {
		var err error
		budget, err = planned.context.PersistenceEpoch.PhysicalBudget()
		if err != nil {
			return hostSettingsPlan{}, err
		}
	}
	for _, write := range writes {
		if !native && write.Actuation != lock.ActuationDelegatedHostRoute {
			continue
		}
		profile, err := relationhost.NativeSettingsProfileFor(write.Identity.Carrier().Key(), write.Operation)
		if err != nil || profile.RequireActuation(write.Actuation) != nil {
			return hostSettingsPlan{}, nativeSupportError{nativeSupportRoutes}
		}
		if !native {
			paths, err := profile.ExclusionPaths(planned.context.Paths)
			if err != nil {
				return hostSettingsPlan{}, err
			}
			bound.private = append(bound.private, paths...)
			continue
		}
		binding, err := profile.Resolve(planned.context.Paths, budget)
		if err != nil {
			return hostSettingsPlan{}, err
		}
		if err := documents.CheckHost(ctx, binding, budget); err != nil {
			return hostSettingsPlan{}, namespaceError(err)
		}
		if write.Actuation == lock.ActuationDelegatedHostRoute {
			bound.private = append(bound.private, binding.PrivatePaths()...)
			rewrites, err := documents.BindRewrites(binding)
			if err != nil {
				return hostSettingsPlan{}, err
			}
			if bound.invocations == nil {
				bound.invocations = make(map[setting.CarrierWrite]relationhost.NativeSettingsRewrites)
			}
			bound.invocations[write] = rewrites
		}
	}
	if err := documents.RequireSeparate(ctx, assessment.Sequences.Separate, budget); err != nil {
		return hostSettingsPlan{}, namespaceError(err)
	}
	return bound, nil
}

func namespaceError(err error) error {
	switch {
	case errors.Is(err, nativeconfig.ErrWholeRewriteOverlap):
		return nativeSupportError{nativeSupportWholeRewrite}
	case errors.Is(err, nativeconfig.ErrOpaqueNamespaceOverlap):
		return nativeSupportError{nativeSupportNamespace}
	default:
		return err
	}
}

func admitNativeCommandPlan(ctx context.Context, planned *commandPlan) error {
	assessment := planned.assessment
	if assessment.UsesNativeDocuments() {
		if err := checkNativeCommandSupport(assessment); err != nil {
			return err
		}
	}
	host, err := bindHostSettings(ctx, *planned)
	if err != nil {
		return err
	}
	planned.hostSettings = host
	if !assessment.UsesNativeDocuments() {
		return nil
	}
	_, handoff := assessment.Reconciliation.CarrierHandoff()
	opaque := handoff || nativeDelegatesScheduled(assessment.Reconciliation.Delegates()) || len(host.invocations) != 0
	if opaque && len(assessment.NativeUnavailable) != 0 {
		return nativeSupportError{nativeSupportPreservation}
	}
	codecs, codec, physicalCodec, err := nativePersistenceCodecs(ctx)
	if err != nil {
		return err
	}
	physicalCodec, err = planned.context.PersistenceEpoch.PhysicalStateCodec(physicalCodec)
	if err != nil {
		return err
	}
	stateInput := effectpreparation.NativeApplyStateInput{
		ClaudeHookSettings: planned.context.Paths.ClaudeHookSettings,
		OrdinaryCodexHome:  assessment.OrdinaryCodexHome,
		Before:             assessment.CurrentState, ManagedPaths: assessment.Reconciliation.ManagedPaths(),
		Aggregates: assessment.Reconciliation.Aggregates(), StateCodec: codec,
		ConfirmedRelationActions: assessment.Reconciliation.Relations(),
		Narrowings:               assessment.Reconciliation.NativeNarrowings(),
		WholeSources:             assessment.WholeSources,
	}
	stateInput.SequenceEdits = assessment.Sequences.Writes
	state, err := effectpreparation.PrepareNativeApplyState(ctx, stateInput)
	if err != nil {
		return err
	}
	documents := assessment.Documents.Publication(state.StateChanged())
	if err := validateDocumentCoverage(ctx, assessment, state); err != nil {
		return err
	}
	if err := assessment.RequireNativeBaseline(documents); err != nil {
		return err
	}
	planned.nativePlan = &nativePlanInputs{state: state, codecs: codecs, stateCodec: codec, statefileCodec: physicalCodec, stateDocuments: documents, orders: assessment.Sequences.Checks}
	if opaque {
		if err := prepareNativeInvocationRemainder(ctx, planned); err != nil {
			return err
		}
	}
	return observeNativeAdmissionForPlan(ctx, planned)
}

func observeNativeAdmissionForPlan(ctx context.Context, planned *commandPlan) error {
	plan := planned.nativePlan
	assessment := planned.assessment
	phases := []effectpreparation.NativeApplyStatePreparation{plan.state}
	if plan.opaque {
		var err error
		phases, err = plan.state.AdmissionPhases(plan.prefix, plan.suffix, nativeDelegatesScheduled(assessment.Reconciliation.Delegates()))
		if err != nil {
			return err
		}
	}
	budget, err := planned.context.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return err
	}
	admission, err := nativeoperation.ObserveForwardDocumentPhases(ctx, planned.context.Paths, assessment.NativeApproval, destinationResolver(planned.context.Paths).Resolve, budget, phases...)
	if err != nil {
		return documentSupportError(err)
	}
	plan.admission = admission
	return nil
}

// prepareNativeInvocationRemainder retains the containing invocation phases on
// an actual baseline; preparing the prefix does not execute or reserve it again.
func prepareNativeInvocationRemainder(ctx context.Context, planned *commandPlan) error {
	if planned.nativePlan == nil {
		return fmt.Errorf("native invocation continuation requires its native plan")
	}
	positive, err := projectionbuild.BuildPositiveNativePrefix(ctx, planned.assessment.Reconciliation.Aggregates())
	if err != nil {
		return err
	}
	prefix, err := effectpreparation.PrepareNativeApplyState(ctx, effectpreparation.NativeApplyStateInput{
		ClaudeHookSettings: planned.context.Paths.ClaudeHookSettings,
		OrdinaryCodexHome:  planned.assessment.OrdinaryCodexHome,
		Before:             planned.assessment.CurrentState, Aggregates: positive,
		Narrowings: planned.nativePlan.state.PositiveNarrowings(), StateCodec: planned.nativePlan.stateCodec,
	})
	if err != nil {
		return err
	}
	remaining, err := projectionbuild.BuildNativeApplySuffix(ctx, planned.assessment.Reconciliation.Aggregates())
	if err != nil {
		return err
	}
	suffix, err := effectpreparation.AggregateEffectsForNativeOperation(remaining)
	if err != nil {
		return err
	}
	if err := planned.nativePlan.state.ValidateAggregatePhaseSplit(prefix, suffix); err != nil {
		return nativeSupportError{nativeSupportRoutes}
	}
	planned.nativePlan.opaque, planned.nativePlan.prefix, planned.nativePlan.suffix = true, prefix, suffix
	return nil
}

// validateDocumentCoverage can veto the prepared payload, never select new
// participants. Read failures allow only exact retention of the old records.
func validateDocumentCoverage(ctx context.Context, assessment readiness.Assessment, state effectpreparation.NativeApplyStatePreparation) error {
	if !state.StateChanged() {
		return ctx.Err()
	}
	indexes, err := journaldocument.IndexSnapshotsForClaims(ctx, state.BeforeState(), state.AfterState(), journaldocument.NativeClaims)
	if err != nil {
		return err
	}
	groups := assessment.Documents.Groups()
	if len(groups) != len(assessment.NativeApproval)+len(assessment.NativeUnavailable) {
		return fmt.Errorf("prepared document groups differ from assessment")
	}
	for i, group := range groups {
		var observed []aggregate.DocumentAddress
		if i < len(assessment.NativeApproval) {
			observed = assessment.NativeApproval[i].Aliases
		} else {
			observed = assessment.NativeUnavailable[i-len(assessment.NativeApproval)].Addresses()
		}
		if !slices.Equal(observed, group) {
			return fmt.Errorf("prepared document aliases differ from assessment")
		}
		actual, err := indexes.HasMembers(ctx, group)
		if err != nil {
			return err
		}
		if actual != assessment.Documents.HasMember(group[0]) {
			return fmt.Errorf("prepared document membership differs from assessment")
		}
	}
	for _, unavailable := range assessment.NativeUnavailable {
		same, err := indexes.UnchangedMembers(ctx, unavailable.Addresses())
		if err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("cannot change unavailable document members")
		}
	}
	return ctx.Err()
}

func nativeAuthorityRequestFor(current commandPlan, address aggregate.DocumentAddress) (mutation.PhysicalAuthorityRequest, error) {
	for _, evidence := range current.assessment.NativeApproval {
		if slices.Contains(evidence.Aliases, address) {
			return evidence.AuthorityRequest(address)
		}
	}
	return mutation.PhysicalAuthorityRequest{}, fmt.Errorf("native authority has no selected document alias")
}

func nativeApplyInputFor(current commandPlan) (nativeoperation.NativeApplyInput, error) {
	if current.nativePlan == nil || current.nativeOperation == nil {
		return nativeoperation.NativeApplyInput{}, effectpreparation.ErrNativeOperationRequired
	}
	input, live := current.nativeOperation.NativeInput()
	if !live || input.Documents == nil {
		return nativeoperation.NativeApplyInput{}, fmt.Errorf("native execution has no live retained document operation")
	}
	return nativeoperation.NativeApplyInput{
		ApplyInput: execute.ApplyInput{
			Paths: executePaths(current.context.Paths, current.assessment.StatePath), Resolver: destinationResolver(current.context.Paths).Resolve,
			OrdinaryCodexHome: current.assessment.OrdinaryCodexHome,
			CurrentState:      current.assessment.CurrentState, GlobalCarrierClaims: current.assessment.GlobalCarrierClaims,
			ManagedPathEvidence: current.assessment.ManagedPathEvidence,
			Owner:               current.assessment.Owner, ClaimChecks: current.assessment.OrdinaryClaimChecks(), ProjectRoot: current.projectRoot,
			OwnerReference: current.assessment.OwnerReference,
			Codecs:         current.nativePlan.codecs, StateCodec: current.nativePlan.stateCodec, StatefileCodec: current.nativePlan.statefileCodec, Filesystem: storagecommit.Adapter{}, OwnershipRegistryBinder: ownershipstore.BindRooted,
		},
		Preparation: current.nativePlan.state, Documents: *input.Documents, Registry: input.Registry, Budget: input.Budget,
		LocationInputs: current.context.Paths, RecoveryCodecs: nativePersistenceCodecs,
	}, nil
}

func nativePrefixApplyInputFor(current commandPlan) (nativeoperation.NativeApplyInput, error) {
	input, err := nativeApplyInputFor(current)
	if err == nil && current.nativePlan.opaque {
		input.Preparation = current.nativePlan.prefix
	}
	return input, err
}

type readinessAssessor func(context.Context, readiness.Input) (readiness.Assessment, *nativeconfig.AssessmentOperation, error)

func previewReadiness(ctx context.Context, input readiness.Input) (readiness.Assessment, *nativeconfig.AssessmentOperation, error) {
	assessment, err := nativeconfig.Assess(ctx, input)
	return assessment, nil, err
}

func retainedReadiness(ctx context.Context, input readiness.Input) (readiness.Assessment, *nativeconfig.AssessmentOperation, error) {
	operation, err := nativeconfig.AssessRetained(ctx, input)
	if err != nil {
		return readiness.Assessment{}, nil, err
	}
	return operation.Assessment(), operation, nil
}

func planReadinessAtPathsWithBarrierValidation(ctx context.Context, input CommandInput, operationContext reconcile.OperationContext, paths daempaths.Paths, barrier *recoverygate.EffectAuthority, validateBarrier func(context.Context) error) (commandPlan, error) {
	return planReadinessAtPathsWithAssessor(ctx, input, operationContext, paths, barrier, validateBarrier, previewReadiness)
}

func applyOperationFingerprint(planned commandPlan, operationContext reconcile.OperationContext) (mutation.OperationFingerprint, error) {
	if planned.context.nativeReplacement != nil {
		payload, err := nativeReplacementApprovalPayload(planned)
		if err != nil {
			return mutation.OperationFingerprint{}, err
		}
		return mutation.NewOperationFingerprint(payload), nil
	}
	if planned.nativePlan == nil {
		if planned.assessment.UsesNativeDocuments() {
			return mutation.OperationFingerprint{}, effectpreparation.ErrNativeOperationRequired
		}
		if err := execute.RequireOrdinarySnapshot(planned.assessment.CurrentState); err != nil {
			return mutation.OperationFingerprint{}, err
		}
	}
	identity, err := applyOperationIdentity(planned, operationContext)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	if planned.nativePlan == nil {
		return operationplan.ApplyOperationFingerprint(identity)
	}
	type sourceFacts struct {
		Subject     topology.SubjectID
		SourceID    string
		ResolvedRef string
		ContentHash string
		Target      string
		Scope       string
		Path        string
		Ownership   string
		Grammar     string
	}
	var sources []sourceFacts
	for _, observed := range planned.assessment.NativeSources {
		if err := observed.Validate(); err != nil {
			return mutation.OperationFingerprint{}, err
		}
		contract := observed.SourceContract()
		supply, _ := contract.ExactSupply()
		placement, _ := contract.AgentConfigPlacement()
		sources = append(sources, sourceFacts{
			Subject: contract.SubjectID(), SourceID: string(supply.SourceID()), ResolvedRef: string(supply.ResolvedRef()), ContentHash: string(supply.ContentHash()),
			Target: string(placement.Target()), Scope: string(placement.Scope()), Path: placement.NativePath(), Ownership: string(placement.Ownership()), Grammar: string(placement.Grammar()),
		})
	}
	before, err := planned.nativePlan.stateCodec.Encode(planned.assessment.CurrentState)
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	facts, err := json.Marshal(struct {
		Sources []sourceFacts
		Before  artifact.ContentHash
		Limits  configdocument.Limits
	}{sources, artifact.HashFileContent(before), nativeconfig.DocumentLimits()})
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return operationplan.NativeApplyOperationFingerprint(identity, facts)
}

func nativePersistenceCodecs(ctx context.Context) (aggregate.CodecCatalog, durable.SnapshotCodec, statefile.PhysicalCodec, error) {
	codecs, err := nativeconfig.Codecs(ctx)
	if err != nil {
		return aggregate.CodecCatalog{}, nil, statefile.PhysicalCodec{}, err
	}
	codec, err := statefile.NewNativeCodec(codecs.Contributions())
	if err != nil {
		return aggregate.CodecCatalog{}, nil, statefile.PhysicalCodec{}, err
	}
	physicalCodec, err := statefile.NewPhysicalCodec(codec)
	return codecs, codec, physicalCodec, err
}
