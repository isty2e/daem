package preparation

import (
	"fmt"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// AggregateEffectKind is the closed executable/state-only aggregate result.
type AggregateEffectKind string

const (
	AggregateEffectCreate  AggregateEffectKind = "create"
	AggregateEffectReplace AggregateEffectKind = "replace"
	AggregateEffectRemove  AggregateEffectKind = "remove"
	AggregateEffectRecord  AggregateEffectKind = "record"
)

// AggregateEffect is execution's validated view of one aggregate decision.
// It carries a candidate but no mutation authority.
type AggregateEffect struct {
	hookInputs         map[topology.SubjectID]durable.HookInputs
	kind               AggregateEffectKind
	documentAddress    aggregate.DocumentAddress
	codecContractID    aggregate.CodecContractID
	projections        []AggregateProjectionEffect
	before             aggregate.Document
	snapshot           aggregate.Snapshot
	codecPlan          aggregate.Plan
	rendered           aggregate.RenderedDocument
	evidence           observe.AggregateEvidence
	preconditions      []aggregate.OperationPrecondition
	nativeOperation    profile.NativeAggregateOperationContract
	hasNativeOperation bool
}

// AggregateProjectionEffect is execution's immutable semantic transition for
// one selected projection inside a document batch.
type AggregateProjectionEffect struct {
	kind     AggregateEffectKind
	contract aggregate.ProjectionContract
	subjects []AggregateSubjectEffect
	desired  *aggregate.ContributionSet
	previous []durable.ManagedAggregateState
	before   aggregate.ProjectionState
	expected aggregate.ProjectionState
}

// AggregateSubjectEffect is one state-mutating subject transition. No-op
// subjects never enter execution.
type AggregateSubjectEffect struct {
	kind          AggregateEffectKind
	subject       topology.SubjectID
	contract      aggregate.ProjectionContract
	retiresAbsent bool
}

// AggregateEffects admits ordinary executable and state-recording decisions.
func AggregateEffects(decisions []reconcile.AggregateDecision) ([]AggregateEffect, error) {
	for _, decision := range decisions {
		if _, native := aggregate.AgentConfigSyntaxForCodec(decision.CodecContractID()); native {
			return nil, ErrNativeOperationRequired
		}
	}
	return aggregateEffects(decisions)
}

// AggregateEffectsForNativeOperation converts actual effects with their static
// admission. No-op contracts remain with native state preparation, not Effects.
func AggregateEffectsForNativeOperation(decisions []reconcile.AggregateDecision) ([]AggregateEffect, error) {
	return aggregateEffects(decisions)
}

func aggregateEffects(decisions []reconcile.AggregateDecision) ([]AggregateEffect, error) {
	effects := make([]AggregateEffect, 0, len(decisions))
	for index, decision := range decisions {
		var kind AggregateEffectKind
		switch decision.Kind() {
		case reconcile.AggregateCreate:
			kind = AggregateEffectCreate
		case reconcile.AggregateReplace:
			kind = AggregateEffectReplace
		case reconcile.AggregateRemove:
			kind = AggregateEffectRemove
		case reconcile.AggregateRecord:
			kind = AggregateEffectRecord
		case reconcile.AggregateNoOp:
			continue
		case reconcile.AggregateBlocked:
			return nil, fmt.Errorf("aggregate decision[%d] is blocked: %s", index, decision.Reason())
		default:
			return nil, fmt.Errorf("aggregate decision[%d] has invalid kind %q", index, decision.Kind())
		}
		projections := make([]AggregateProjectionEffect, 0, len(decision.Projections()))
		for projectionIndex, projection := range decision.Projections() {
			effectProjection, err := aggregateProjectionEffect(projection)
			if err != nil {
				return nil, fmt.Errorf(
					"aggregate effect[%d] projection[%d]: %w",
					index,
					projectionIndex,
					err,
				)
			}
			projections = append(projections, effectProjection)
		}
		nativeOperation, hasNativeOperation := decision.NativeOperationContract()
		effect := AggregateEffect{
			hookInputs: decision.HookInputs(),
			kind:       kind, documentAddress: decision.DocumentAddress(),
			codecContractID: decision.CodecContractID(), projections: projections,
			before: decision.BeforeDocument(), snapshot: decision.BeforeSnapshot(), codecPlan: decision.CodecPlan(),
			rendered: decision.Rendered(), evidence: decision.Evidence(),
			preconditions:   decision.OperationPreconditions(),
			nativeOperation: nativeOperation, hasNativeOperation: hasNativeOperation,
		}
		if err := effect.Validate(); err != nil {
			return nil, fmt.Errorf("aggregate effect[%d]: %w", index, err)
		}
		effects = append(effects, effect)
	}
	return effects, nil
}

func aggregateProjectionEffect(
	projection reconcile.AggregateProjectionDecision,
) (AggregateProjectionEffect, error) {
	var kind AggregateEffectKind
	switch projection.Kind() {
	case reconcile.AggregateCreate:
		kind = AggregateEffectCreate
	case reconcile.AggregateReplace:
		kind = AggregateEffectReplace
	case reconcile.AggregateRemove:
		kind = AggregateEffectRemove
	case reconcile.AggregateRecord, reconcile.AggregateNoOp:
		kind = AggregateEffectRecord
	case reconcile.AggregateBlocked:
		return AggregateProjectionEffect{}, fmt.Errorf("projection is blocked: %s", projection.Reason())
	default:
		return AggregateProjectionEffect{}, fmt.Errorf("projection has invalid kind %q", projection.Kind())
	}
	subjects := make([]AggregateSubjectEffect, 0)
	for _, decision := range projection.SubjectDecisions() {
		if !decision.MutatesState() {
			continue
		}
		subjectKind, err := aggregateSubjectEffectKind(decision.Kind())
		if err != nil {
			return AggregateProjectionEffect{}, fmt.Errorf("subject %q: %w", decision.Subject(), err)
		}
		subjects = append(subjects, AggregateSubjectEffect{
			kind: subjectKind, subject: decision.Subject(), contract: decision.Contract(),
			retiresAbsent: decision.RetiresAbsentOutput(),
		})
	}
	effect := AggregateProjectionEffect{
		kind: kind, contract: projection.Contract(), subjects: subjects,
		previous: projection.PreviousStates(), before: projection.Before(), expected: projection.Expected(),
	}
	if desired, present := projection.Desired(); present {
		effect.desired = &desired
	}
	return effect, nil
}

func aggregateSubjectEffectKind(kind reconcile.AggregateDecisionKind) (AggregateEffectKind, error) {
	switch kind {
	case reconcile.AggregateCreate:
		return AggregateEffectCreate, nil
	case reconcile.AggregateReplace:
		return AggregateEffectReplace, nil
	case reconcile.AggregateRemove:
		return AggregateEffectRemove, nil
	case reconcile.AggregateRecord:
		return AggregateEffectRecord, nil
	default:
		return "", fmt.Errorf("subject decision kind %q is not executable", kind)
	}
}

func (effect AggregateEffect) Validate() error {
	if len(effect.projections) == 0 {
		return fmt.Errorf("aggregate effect requires at least one projection")
	}
	subjects := effect.SubjectEffects()
	if len(subjects) == 0 {
		return fmt.Errorf("aggregate effect requires at least one subject")
	}
	for index, subject := range subjects {
		if err := subject.subject.Validate(); err != nil {
			return fmt.Errorf("subject[%d]: %w", index, err)
		}
		if err := subject.contract.Validate(); err != nil {
			return fmt.Errorf("subject[%d] contract: %w", index, err)
		}
	}
	selection, err := effect.snapshot.Selection()
	if err != nil {
		return err
	}
	if selection.DocumentAddress() != effect.documentAddress ||
		selection.CodecContractID() != effect.codecContractID {
		return fmt.Errorf("aggregate effect selection differs from document identity")
	}
	if effect.evidence.Address() != effect.documentAddress ||
		!effect.evidence.Document().Equal(effect.before) ||
		!effect.evidence.Snapshot().Equal(effect.snapshot) {
		return fmt.Errorf("aggregate effect evidence differs from planned before state")
	}
	if _, native := aggregate.AgentConfigSyntaxForCodec(effect.codecContractID); native {
		if !effect.hasNativeOperation || len(effect.preconditions) != 0 {
			return fmt.Errorf("native aggregate effect requires its exact static operation contract")
		}
		if err := effect.nativeOperation.ValidateSelection(selection); err != nil {
			return err
		}
	} else {
		if effect.hasNativeOperation {
			return fmt.Errorf("ordinary aggregate effect carries a native operation contract")
		}
		expectedPreconditions, admitted, err := aggregate.OperationPreconditionsForSelection(selection)
		if err != nil {
			return err
		}
		if !admitted || len(expectedPreconditions) != len(effect.preconditions) {
			return fmt.Errorf("aggregate effect operation preconditions differ from codec profile")
		}
		for index := range expectedPreconditions {
			if expectedPreconditions[index] != effect.preconditions[index] {
				return fmt.Errorf("aggregate effect operation precondition[%d] differs from codec profile", index)
			}
		}
	}
	beforeStates := effect.snapshot.States()
	expectedStates := effect.rendered.Expected().States()
	if len(beforeStates) != len(effect.projections) || len(expectedStates) != len(effect.projections) {
		return fmt.Errorf("aggregate effect transition does not cover every projection")
	}
	for index, projection := range effect.projections {
		if err := projection.validate(beforeStates[index], expectedStates[index]); err != nil {
			return fmt.Errorf("projection[%d]: %w", index, err)
		}
	}
	if err := validateAggregateDocumentEffectTransition(
		effect.kind,
		effect.before,
		effect.rendered.Document(),
	); err != nil {
		return err
	}
	return nil
}

func (projection AggregateProjectionEffect) validate(
	before aggregate.ProjectionState,
	expected aggregate.ProjectionState,
) error {
	if err := projection.contract.Validate(); err != nil {
		return err
	}
	if !projection.before.Contract().Equal(projection.contract) ||
		!aggregateProjectionStatesEqual(projection.before, before) ||
		!projection.expected.Contract().Equal(projection.contract) ||
		!aggregateProjectionStatesEqual(projection.expected, expected) {
		return fmt.Errorf("aggregate projection effect differs from document snapshot")
	}
	_, hook := aggregate.HookPlacementForCodec(projection.contract.CodecContractID())
	if projection.desired != nil && !projection.contract.Equal(projection.desired.Contract()) {
		if !aggregate.IsPiMCPUpgrade(projection.contract, projection.desired.Contract()) ||
			projection.kind != AggregateEffectRecord || !before.SelectedValueEqual(expected) ||
			len(projection.previous) != 1 || !projection.previous[0].Contribution().Contract().Equal(projection.contract) ||
			len(projection.desired.Contributions()) != 1 || projection.desired.Contributions()[0].SubjectID() != projection.previous[0].Subject() {
			return fmt.Errorf("aggregate contract change must retain the recorded Pi MCP entry")
		}
	}
	remainder := hook && projection.kind == AggregateEffectReplace && projection.desired == nil && len(projection.previous) > 0
	if !remainder && !projection.RetiresAbsentProjection() && projection.expected.Present() != (projection.desired != nil) {
		return fmt.Errorf("aggregate projection desired presence differs from expected state")
	}
	if _, native := aggregate.AgentConfigSyntaxForCodec(projection.contract.CodecContractID()); native {
		for _, subject := range projection.subjects {
			if err := aggregate.ValidateSubjectContract(subject.subject, projection.contract); err != nil {
				return err
			}
			selected := false
			for _, state := range projection.previous {
				selected = selected || state.Subject() == subject.subject
			}
			if projection.desired != nil {
				for _, item := range projection.desired.Contributions() {
					selected = selected || item.SubjectID() == subject.subject
				}
			}
			if !selected {
				return fmt.Errorf("native effect subject has no desired or previous contribution")
			}
		}
	}
	if projection.RetiresAbsentProjection() {
		if len(projection.previous) == 0 || len(projection.subjects) != len(projection.previous) {
			return fmt.Errorf("absent aggregate retirement requires exact prior subject coverage")
		}
		remaining := make(map[topology.SubjectID]struct{}, len(projection.previous))
		for _, state := range projection.previous {
			remaining[state.Subject()] = struct{}{}
		}
		for _, subject := range projection.subjects {
			if _, present := remaining[subject.subject]; !present || subject.kind != AggregateEffectRemove {
				return fmt.Errorf("absent aggregate retirement requires one removal per prior subject")
			}
			delete(remaining, subject.subject)
		}
		if len(remaining) != 0 {
			return fmt.Errorf("absent aggregate retirement omits a prior subject")
		}
		return nil
	}
	if projection.kind != AggregateEffectRecord && len(projection.subjects) == 0 {
		return fmt.Errorf("mutating aggregate projection requires a subject transition")
	}
	return validateAggregateEffectTransition(
		projection.kind,
		projection.before.Present(),
		projection.expected.Present(),
	)
}

func validateAggregateEffectTransition(kind AggregateEffectKind, beforePresent bool, expectedPresent bool) error {
	valid := false
	switch kind {
	case AggregateEffectCreate:
		valid = !beforePresent && expectedPresent
	case AggregateEffectReplace, AggregateEffectRecord:
		valid = beforePresent && expectedPresent
	case AggregateEffectRemove:
		valid = beforePresent && !expectedPresent
	default:
		return fmt.Errorf("aggregate effect kind %q is unsupported", kind)
	}
	if !valid {
		return fmt.Errorf(
			"aggregate %s effect has invalid projection transition %t -> %t",
			kind,
			beforePresent,
			expectedPresent,
		)
	}
	return nil
}

func validateAggregateDocumentEffectTransition(
	kind AggregateEffectKind,
	before aggregate.Document,
	expected aggregate.Document,
) error {
	valid := false
	switch kind {
	case AggregateEffectCreate:
		valid = !before.Exists() && expected.Exists()
	case AggregateEffectReplace:
		valid = before.Exists() && expected.Exists()
	case AggregateEffectRemove:
		valid = before.Exists() && !expected.Exists()
	case AggregateEffectRecord:
		valid = before.Equal(expected)
	default:
		return fmt.Errorf("aggregate document effect kind %q is unsupported", kind)
	}
	if !valid {
		return fmt.Errorf(
			"aggregate document %s effect has invalid transition %t -> %t",
			kind,
			before.Exists(),
			expected.Exists(),
		)
	}
	return nil
}

func aggregateProjectionStatesEqual(left aggregate.ProjectionState, right aggregate.ProjectionState) bool {
	return left.Equal(right)
}

func (effect AggregateEffect) Kind() AggregateEffectKind { return effect.kind }
func (effect AggregateEffect) SubjectEffects() []AggregateSubjectEffect {
	result := make([]AggregateSubjectEffect, 0)
	for _, projection := range effect.projections {
		result = append(result, projection.subjects...)
	}
	return result
}

func (effect AggregateEffect) ProjectionEffects() []AggregateProjectionEffect {
	return cloneAggregateProjectionEffects(effect.projections)
}

func (effect AggregateEffect) DocumentAddress() aggregate.DocumentAddress {
	return effect.documentAddress
}

// BindingDocuments returns the effect's document followed by its read-only
// precondition documents.
func (effect AggregateEffect) BindingDocuments() []aggregate.DocumentAddress {
	documents := make([]aggregate.DocumentAddress, 1, 1+len(effect.preconditions))
	documents[0] = effect.documentAddress
	for _, precondition := range effect.preconditions {
		documents = append(documents, precondition.DocumentAddress())
	}
	return documents
}

func (effect AggregateEffect) CodecContractID() aggregate.CodecContractID {
	return effect.codecContractID
}

func (effect AggregateEffect) Target() target.Target {
	return effect.documentAddress.Target()
}

func (effect AggregateEffect) Scope() target.Scope {
	return effect.documentAddress.Scope()
}

func (effect AggregateEffect) Destination() output.Destination {
	return effect.documentAddress.AggregateRoot()
}
func (effect AggregateEffect) BeforeDocument() aggregate.Document { return effect.before }
func (effect AggregateEffect) BeforeSnapshot() aggregate.Snapshot { return effect.snapshot }
func (effect AggregateEffect) CodecPlan() aggregate.Plan          { return effect.codecPlan }
func (effect AggregateEffect) Rendered() aggregate.RenderedDocument {
	return effect.rendered
}

func (effect AggregateEffect) DesiredContributions() []aggregate.SubjectContribution {
	result := make([]aggregate.SubjectContribution, 0)
	for _, projection := range effect.projections {
		if projection.desired != nil {
			result = append(result, projection.desired.Contributions()...)
		}
	}
	return result
}

func (effect AggregateEffect) PreviousStates() []durable.ManagedAggregateState {
	result := make([]durable.ManagedAggregateState, 0)
	for _, projection := range effect.projections {
		result = append(result, projection.previous...)
	}
	return result
}
func (effect AggregateEffect) Evidence() observe.AggregateEvidence { return effect.evidence }
func (effect AggregateEffect) OperationPreconditions() []aggregate.OperationPrecondition {
	return append([]aggregate.OperationPrecondition(nil), effect.preconditions...)
}

func (effect AggregateEffect) NativeOperationContract() (profile.NativeAggregateOperationContract, bool) {
	return effect.nativeOperation, effect.hasNativeOperation
}

func (effect AggregateEffect) JournaledProjectionCount() int {
	count := 0
	for _, projection := range effect.projections {
		if projection.IsJournaled() {
			count++
		}
	}
	return count
}

func (subject AggregateSubjectEffect) Kind() AggregateEffectKind { return subject.kind }
func (subject AggregateSubjectEffect) Subject() topology.SubjectID {
	return subject.subject
}

func (subject AggregateSubjectEffect) Contract() aggregate.ProjectionContract {
	return subject.contract.Clone()
}

func (projection AggregateProjectionEffect) Kind() AggregateEffectKind { return projection.kind }

// DropsManagement also covers the last managed handler leaving a nonempty container.
func (projection AggregateProjectionEffect) DropsManagement() bool {
	return projection.desired == nil && len(projection.previous) > 0
}

func (projection AggregateProjectionEffect) Contract() aggregate.ProjectionContract {
	return projection.contract.Clone()
}

func (projection AggregateProjectionEffect) Subjects() []AggregateSubjectEffect {
	return append([]AggregateSubjectEffect(nil), projection.subjects...)
}

func (projection AggregateProjectionEffect) PreviousStates() []durable.ManagedAggregateState {
	return append([]durable.ManagedAggregateState(nil), projection.previous...)
}

func (projection AggregateProjectionEffect) MutatesHost() bool {
	return projection.kind == AggregateEffectCreate ||
		projection.kind == AggregateEffectReplace ||
		projection.kind == AggregateEffectRemove
}

// RetiresAbsentProjection releases all management of a missing selection or
// a Hooks container with no handlers, while preserving its observed value.
func (projection AggregateProjectionEffect) RetiresAbsentProjection() bool {
	return projection.kind == AggregateEffectRecord && projection.desired == nil &&
		(projection.before.Absent() || projection.before.EmptyHookContainer()) &&
		projection.before.SelectedValueEqual(projection.expected)
}

func (effect AggregateEffect) HasAbsentRetirements() bool {
	for _, projection := range effect.projections {
		if projection.RetiresAbsentProjection() {
			return true
		}
		for _, subject := range projection.subjects {
			if subject.retiresAbsent {
				return true
			}
		}
	}
	return false
}

func (projection AggregateProjectionEffect) IsJournaled() bool {
	return len(projection.subjects) != 0
}

func cloneAggregateProjectionEffects(values []AggregateProjectionEffect) []AggregateProjectionEffect {
	result := make([]AggregateProjectionEffect, len(values))
	for index, value := range values {
		result[index] = value
		result[index].contract = value.contract.Clone()
		result[index].subjects = append([]AggregateSubjectEffect(nil), value.subjects...)
		if value.desired != nil {
			copy, _ := aggregate.NewContributionSet(value.desired.Contributions())
			result[index].desired = &copy
		}
		result[index].previous = append([]durable.ManagedAggregateState(nil), value.previous...)
	}
	return result
}

func AggregateJournalMutations(effects []AggregateEffect) ([]journalrecord.ManagedAggregateMutation, error) {
	mutations := make([]journalrecord.ManagedAggregateMutation, 0, len(effects))
	for index, effect := range effects {
		for projectionIndex, projection := range effect.ProjectionEffects() {
			if !projection.IsJournaled() {
				continue
			}
			subjects := projection.Subjects()
			kind, err := aggregateJournalMutationKind(projection)
			if err != nil {
				return nil, fmt.Errorf(
					"aggregate effect[%d] projection[%d]: %w",
					index,
					projectionIndex,
					err,
				)
			}
			mutation, err := journalrecord.NewManagedAggregateMutation(
				kind,
				subjects[0].Subject(),
				projection.Contract(),
				effect.BeforeDocument(),
				effect.BeforeSnapshot(),
				effect.Rendered(),
				effect.Evidence().FileMode(),
			)
			if err != nil {
				return nil, fmt.Errorf(
					"aggregate effect[%d] projection[%d] journal mutation: %w",
					index,
					projectionIndex,
					err,
				)
			}
			mutations = append(mutations, mutation)
		}
	}
	return mutations, nil
}

func aggregateJournalMutationKind(projection AggregateProjectionEffect) (journalrecord.AggregateMutationKind, error) {
	if projection.RetiresAbsentProjection() {
		return journalrecord.AggregateMutationRetireAbsent, nil
	}
	kind := projection.Kind()
	switch kind {
	case AggregateEffectCreate:
		return journalrecord.AggregateMutationCreate, nil
	case AggregateEffectReplace:
		return journalrecord.AggregateMutationReplace, nil
	case AggregateEffectRemove:
		return journalrecord.AggregateMutationRemove, nil
	case AggregateEffectRecord:
		return journalrecord.AggregateMutationRecord, nil
	default:
		return "", fmt.Errorf("aggregate projection effect kind %q is not journalable", kind)
	}
}

func AggregateSubjectCount(effects []AggregateEffect) int {
	count := 0
	for _, effect := range effects {
		count += len(effect.SubjectEffects())
	}
	return count
}
