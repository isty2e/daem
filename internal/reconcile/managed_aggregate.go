package reconcile

import (
	"fmt"
	"maps"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

// AggregateDecisionKind is the closed reconciliation result for one physical
// aggregate document batch.
type AggregateDecisionKind string

const (
	AggregateCreate  AggregateDecisionKind = "create"
	AggregateReplace AggregateDecisionKind = "replace"
	AggregateRemove  AggregateDecisionKind = "remove"
	AggregateRecord  AggregateDecisionKind = "record"
	AggregateNoOp    AggregateDecisionKind = "noop"
	AggregateBlocked AggregateDecisionKind = "blocked"
)

// AggregateSubjectDecisionInput contains one logical contribution transition
// inside an enclosing projection decision.
type AggregateSubjectDecisionInput struct {
	Subject       topology.SubjectID
	Contract      aggregate.ProjectionContract
	Previous      *aggregate.ManagedContribution
	Occupancy     aggregate.ContributionOccupancyState
	Kind          AggregateDecisionKind
	Reason        ActionReason
	Detail        string
	LiveFailure   *observe.AggregateObservationFailure
	MutatesHost   bool
	RetiresAbsent bool
	HookInputs    *durable.HookInputs
}

// AggregateProjectionDecisionInput contains one complete semantic projection
// transition inside a physical document decision.
type AggregateProjectionDecisionInput struct {
	Kind               AggregateDecisionKind
	Reason             ActionReason
	Detail             string
	Contract           aggregate.ProjectionContract
	Desired            *aggregate.ContributionSet
	Previous           []durable.ManagedAggregateState
	ManagedBaseline    string
	HasManagedBaseline bool
	Before             aggregate.ProjectionState
	Expected           aggregate.ProjectionState
	Subjects           []AggregateSubjectDecisionInput
}

// AggregateDecisionInput contains every canonical fact for one physical
// aggregate document decision.
type AggregateDecisionInput struct {
	Kind            AggregateDecisionKind
	Reason          ActionReason
	Detail          string
	DocumentAddress aggregate.DocumentAddress
	CodecContractID aggregate.CodecContractID
	Projections     []AggregateProjectionDecisionInput
	Document        aggregate.Document
	Snapshot        aggregate.Snapshot
	CodecPlan       aggregate.Plan
	Rendered        aggregate.RenderedDocument
	Evidence        observe.AggregateEvidence
	Preconditions   []aggregate.OperationPrecondition
	NativeOperation *profile.NativeAggregateOperationContract
}

// AggregateDecision owns one codec plan over one physical document. Candidate
// bytes are non-authoritative until Effect revalidates and commits them.
type AggregateDecision struct {
	hookInputs         map[topology.SubjectID]durable.HookInputs
	kind               AggregateDecisionKind
	reason             ActionReason
	detail             string
	documentAddress    aggregate.DocumentAddress
	codecContractID    aggregate.CodecContractID
	projections        []AggregateProjectionDecision
	document           aggregate.Document
	snapshot           aggregate.Snapshot
	codecPlan          aggregate.Plan
	rendered           aggregate.RenderedDocument
	evidence           observe.AggregateEvidence
	preconditions      []aggregate.OperationPrecondition
	nativeOperation    profile.NativeAggregateOperationContract
	hasNativeOperation bool
}

// AggregateProjectionDecision owns one semantic projection transition inside
// an enclosing physical document decision.
type AggregateProjectionDecision struct {
	serverName         aggregate.MCPName
	kind               AggregateDecisionKind
	reason             ActionReason
	detail             string
	contract           aggregate.ProjectionContract
	desired            *aggregate.ContributionSet
	previous           []durable.ManagedAggregateState
	managedBaseline    string
	hasManagedBaseline bool
	before             aggregate.ProjectionState
	expected           aggregate.ProjectionState
	deltas             []aggregateSubjectDelta
}

// aggregateSubjectDelta separates one logical contribution transition from
// the enclosing physical aggregate write.
type aggregateSubjectDelta struct {
	subject       topology.SubjectID
	contract      aggregate.ProjectionContract
	previous      aggregate.ManagedContribution
	hasPrevious   bool
	occupancy     aggregate.ContributionOccupancyState
	kind          AggregateDecisionKind
	reason        ActionReason
	detail        string
	liveConflict  bool
	mutatesHost   bool
	retiresAbsent bool
	upgradesPiMCP bool
}

func (decision AggregateDecision) HookInputs() map[topology.SubjectID]durable.HookInputs {
	return maps.Clone(decision.hookInputs)
}

// NewAggregateDecision constructs and validates one immutable physical
// aggregate decision from a builder-owned draft.
func NewAggregateDecision(input AggregateDecisionInput) (AggregateDecision, error) {
	var hooks map[topology.SubjectID]durable.HookInputs
	projections := make([]AggregateProjectionDecision, 0, len(input.Projections))
	for projectionIndex, projectionInput := range input.Projections {
		projection, err := newAggregateProjectionDecision(projectionInput)
		if err != nil {
			return AggregateDecision{}, fmt.Errorf("projection[%d]: %w", projectionIndex, err)
		}
		if domain := input.CodecContractID.MCPNameDomain(); domain != aggregate.NoNameDomain && len(projection.deltas) == 1 {
			if spelling, ok := topologymcp.ServerID(projection.deltas[0].subject); ok {
				projection.serverName = domain.Name(spelling)
			}
		}
		projections = append(projections, projection)
		for _, delta := range projectionInput.Subjects {
			if delta.HookInputs == nil || input.Kind == AggregateBlocked {
				continue
			}
			if _, hook := aggregate.HookPlacementForCodec(input.CodecContractID); !hook {
				return AggregateDecision{}, fmt.Errorf("only hook decisions can settle script inputs")
			}
			if hooks == nil {
				hooks = make(map[topology.SubjectID]durable.HookInputs)
			}
			hooks[delta.Subject] = *delta.HookInputs
		}
	}
	decision := AggregateDecision{
		hookInputs:      hooks,
		kind:            input.Kind,
		reason:          input.Reason,
		detail:          input.Detail,
		documentAddress: input.DocumentAddress,
		codecContractID: input.CodecContractID,
		projections:     projections,
		document:        input.Document,
		snapshot:        input.Snapshot,
		codecPlan:       input.CodecPlan,
		rendered:        input.Rendered,
		evidence:        input.Evidence,
		preconditions:   append([]aggregate.OperationPrecondition(nil), input.Preconditions...),
	}
	if input.NativeOperation != nil {
		decision.nativeOperation = *input.NativeOperation
		decision.hasNativeOperation = true
	}
	if err := validateActionReason(input.Reason); err != nil {
		return AggregateDecision{}, fmt.Errorf("aggregate decision: %w", err)
	}
	if err := validateAggregateDecision(decision); err != nil {
		return AggregateDecision{}, err
	}
	return decision, nil
}

func newAggregateProjectionDecision(input AggregateProjectionDecisionInput) (AggregateProjectionDecision, error) {
	if err := validateAggregateDecisionKind(input.Kind); err != nil {
		return AggregateProjectionDecision{}, err
	}
	if err := validateActionReason(input.Reason); err != nil {
		return AggregateProjectionDecision{}, err
	}
	_, native := aggregate.AgentConfigSyntaxForCodec(input.Contract.CodecContractID())
	absentKey := native && input.Kind == AggregateRecord &&
		input.Before.Absent() && input.Expected.Absent()

	deltas := make([]aggregateSubjectDelta, 0, len(input.Subjects))
	seenSubjects := make(map[topology.SubjectID]struct{}, len(input.Subjects))
	for subjectIndex, subjectInput := range input.Subjects {
		if err := subjectInput.Subject.Validate(); err != nil {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d]: %w", subjectIndex, err)
		}
		if subjectInput.Subject.Kind() != topology.SubjectProjection {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d] %q is not a projection", subjectIndex, subjectInput.Subject)
		}
		if _, duplicate := seenSubjects[subjectInput.Subject]; duplicate {
			return AggregateProjectionDecision{}, fmt.Errorf("duplicate subject %q", subjectInput.Subject)
		}
		seenSubjects[subjectInput.Subject] = struct{}{}
		if !subjectInput.Contract.Equal(input.Contract) {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d] contract differs from projection contract", subjectIndex)
		}
		if err := validateAggregateDecisionKind(subjectInput.Kind); err != nil {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d]: %w", subjectIndex, err)
		}
		if err := validateActionReason(subjectInput.Reason); err != nil {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d]: %w", subjectIndex, err)
		}
		liveConflict := false
		if failure := subjectInput.LiveFailure; failure != nil {
			if subjectInput.Kind != AggregateBlocked || failure.DocumentCodecKey() != input.Contract.DocumentCodecKey() {
				return AggregateProjectionDecision{}, fmt.Errorf("subject[%d] observation failure must block this document", subjectIndex)
			}
			liveConflict = ordinaryObservationConflict(*failure)
		}
		if subjectInput.Occupancy != "" {
			if err := subjectInput.Occupancy.Validate(); err != nil {
				return AggregateProjectionDecision{}, fmt.Errorf("subject[%d]: %w", subjectIndex, err)
			}
		}
		if subjectInput.MutatesHost &&
			subjectInput.Kind != AggregateCreate &&
			subjectInput.Kind != AggregateReplace &&
			subjectInput.Kind != AggregateRemove {
			return AggregateProjectionDecision{}, fmt.Errorf(
				"subject[%d] variant %q cannot carry host mutation",
				subjectIndex,
				subjectInput.Kind,
			)
		}
		previous := aggregate.ManagedContribution{}
		hasPrevious := subjectInput.Previous != nil
		if hasPrevious {
			previous = *subjectInput.Previous
			if err := previous.Validate(); err != nil {
				return AggregateProjectionDecision{}, fmt.Errorf("subject[%d] previous contribution: %w", subjectIndex, err)
			}
		}
		if subjectInput.RetiresAbsent && (subjectInput.Kind != AggregateRemove || subjectInput.MutatesHost || !hasPrevious) {
			return AggregateProjectionDecision{}, fmt.Errorf("subject[%d] absent retirement requires prior management and does not write", subjectIndex)
		}
		deltas = append(deltas, aggregateSubjectDelta{
			subject:      subjectInput.Subject,
			contract:     subjectInput.Contract,
			previous:     previous,
			hasPrevious:  hasPrevious,
			occupancy:    subjectInput.Occupancy,
			kind:         subjectInput.Kind,
			reason:       subjectInput.Reason,
			detail:       subjectInput.Detail,
			liveConflict: liveConflict,
			upgradesPiMCP: subjectInput.Kind == AggregateRecord && hasPrevious && input.Desired != nil &&
				aggregate.IsPiMCPUpgrade(previous.Contract(), input.Desired.Contract()),
			mutatesHost:   subjectInput.MutatesHost,
			retiresAbsent: subjectInput.RetiresAbsent || absentKey && subjectInput.Kind == AggregateRemove,
		})
	}
	desired := input.Desired
	if desired != nil {
		copy, err := aggregate.NewContributionSet(desired.Contributions())
		if err != nil {
			return AggregateProjectionDecision{}, fmt.Errorf("desired contributions: %w", err)
		}
		desired = &copy
	}
	return AggregateProjectionDecision{
		kind:               input.Kind,
		reason:             input.Reason,
		detail:             input.Detail,
		contract:           input.Contract,
		desired:            desired,
		previous:           append([]durable.ManagedAggregateState(nil), input.Previous...),
		managedBaseline:    input.ManagedBaseline,
		hasManagedBaseline: input.HasManagedBaseline,
		before:             input.Before,
		expected:           input.Expected,
		deltas:             deltas,
	}, nil
}
