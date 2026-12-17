package apply

import (
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/topology"
)

type aggregateFingerprintFacts struct {
	Kind          reconcile.AggregateDecisionKind
	Reason        reconcile.ActionReason
	Detail        string
	Subjects      []topology.SubjectID
	Projections   []aggregateProjectionFingerprintFacts
	BeforeExists  bool
	AfterExists   bool
	Preconditions []aggregatePreconditionFingerprintFacts
}

type aggregatePreconditionFingerprintFacts struct {
	Kind          string
	Target        string
	Scope         string
	AggregateRoot string
}

type aggregateContractFingerprintFacts struct {
	PlacementID         string
	Target              string
	Scope               string
	AggregateRoot       string
	KeyPath             string
	MergeUnit           string
	Cardinality         string
	SiblingRetention    string
	SiblingPreservation string
	Equivalence         string
	CodecContractID     string
	ComparedFields      []string
}

type aggregateProjectionFingerprintFacts struct {
	Kind     reconcile.AggregateDecisionKind
	Reason   reconcile.ActionReason
	Detail   string
	Contract aggregateContractFingerprintFacts
	Before   aggregateProjectionStateFingerprintFacts
	After    aggregateProjectionStateFingerprintFacts
	Desired  []aggregateContributionFingerprintFacts
	Previous []aggregateContributionFingerprintFacts
	Subjects []aggregateSubjectFingerprintFacts
}

type aggregateSubjectFingerprintFacts struct {
	ChangingSubject string `json:",omitempty"`
	Subject         topology.SubjectID
	Kind            reconcile.AggregateDecisionKind
	Reason          reconcile.ActionReason
	Detail          string
	MutatesHost     bool
}

type aggregateProjectionStateFingerprintFacts struct {
	ParentPresent bool
	Present       bool
	CanonicalHash string
	BlockedBy     string `json:",omitempty"`
}

type aggregateContributionFingerprintFacts struct {
	Subject       topology.SubjectID
	CanonicalHash string
	Complete      bool     `json:",omitempty"`
	Inputs        []string `json:",omitempty"`
}

func aggregateFingerprintRows(decisions []reconcile.AggregateDecision) []aggregateFingerprintFacts {
	rows := make([]aggregateFingerprintFacts, 0, len(decisions))
	for _, decision := range decisions {
		before := decision.BeforeDocument()
		after := decision.Rendered().Document()
		row := aggregateFingerprintFacts{
			Kind: decision.Kind(), Reason: decision.Reason(), Detail: decision.Detail(), Subjects: decision.Subjects(),
			BeforeExists: before.Exists(),
			AfterExists:  after.Exists(),
		}
		inputs := decision.HookInputs()
		for _, projection := range decision.Projections() {
			projectionRow := aggregateProjectionFingerprintFacts{
				Kind: projection.Kind(), Reason: projection.Reason(), Detail: projection.Detail(),
				Contract: aggregateContractFingerprint(projection.Contract()),
				Before:   aggregateProjectionStateFingerprint(projection.Before()),
				After:    aggregateProjectionStateFingerprint(projection.Expected()),
			}
			if desired, present := projection.Desired(); present {
				projectionRow.Desired = aggregateContributionFingerprints(desired.Contributions(), inputs)
			}
			for _, state := range projection.PreviousStates() {
				projectionRow.Previous = append(projectionRow.Previous, contributionFingerprint(state.Subject(), state.Contribution(), state.HookInputs()))
			}
			for _, subject := range projection.SubjectDecisions() {
				var changing string
				if subject.Kind() != reconcile.AggregateNoOp {
					changing = subject.Subject().String()
				}
				projectionRow.Subjects = append(
					projectionRow.Subjects,
					aggregateSubjectFingerprintFacts{
						Subject: subject.Subject(), ChangingSubject: changing,
						Kind:        subject.Kind(),
						Reason:      subject.Reason(),
						Detail:      subject.Detail(),
						MutatesHost: subject.MutatesHost(),
					},
				)
			}
			sort.Slice(projectionRow.Previous, func(left int, right int) bool {
				return topology.CompareSubjectID(
					projectionRow.Previous[left].Subject,
					projectionRow.Previous[right].Subject,
				) < 0
			})
			sort.Slice(projectionRow.Subjects, func(left int, right int) bool {
				return topology.CompareSubjectID(
					projectionRow.Subjects[left].Subject,
					projectionRow.Subjects[right].Subject,
				) < 0
			})
			row.Projections = append(row.Projections, projectionRow)
		}
		for _, precondition := range decision.OperationPreconditions() {
			document := precondition.DocumentAddress()
			row.Preconditions = append(row.Preconditions, aggregatePreconditionFingerprintFacts{
				Kind: string(precondition.Kind()), Target: string(document.Target()),
				Scope: string(document.Scope()), AggregateRoot: document.AggregateRoot().String(),
			})
		}
		rows = append(rows, row)
	}
	return rows
}

func aggregateContractFingerprint(contract aggregate.ProjectionContract) aggregateContractFingerprintFacts {
	address := contract.Address()
	document := address.Document()
	return aggregateContractFingerprintFacts{
		PlacementID: address.PlacementID(), Target: string(document.Target()), Scope: string(document.Scope()),
		AggregateRoot: document.AggregateRoot().String(), KeyPath: address.KeyPath().String(), MergeUnit: string(address.MergeUnit()),
		Cardinality: string(contract.Cardinality()), SiblingRetention: string(contract.SiblingRetention()),
		SiblingPreservation: string(contract.SiblingPreservation()), Equivalence: string(contract.Equivalence()),
		CodecContractID: string(contract.CodecContractID()), ComparedFields: contract.ComparedFields(),
	}
}

func aggregateProjectionStateFingerprint(
	state aggregate.ProjectionState,
) aggregateProjectionStateFingerprintFacts {
	hash := ""
	if state.Present() {
		hash = string(artifact.HashFileContent([]byte(state.CanonicalProjection())))
	}
	ancestor, _ := state.BlockedBy()
	return aggregateProjectionStateFingerprintFacts{
		ParentPresent: state.ParentPresent(), Present: state.Present(), CanonicalHash: hash, BlockedBy: ancestor.String(),
	}
}

func contributionFingerprint(subject topology.SubjectID, contribution aggregate.ManagedContribution, inputs durable.HookInputs) aggregateContributionFingerprintFacts {
	row := aggregateContributionFingerprintFacts{Subject: subject, CanonicalHash: string(artifact.HashFileContent([]byte(contribution.CanonicalContribution()))), Complete: inputs.Complete()}
	for _, a := range inputs.Substitutions() {
		row.Inputs = append(row.Inputs, a.Subject.String(), a.Destination.String())
	}
	return row
}

func aggregateContributionFingerprints(values []aggregate.SubjectContribution, inputs map[topology.SubjectID]durable.HookInputs) []aggregateContributionFingerprintFacts {
	result := make([]aggregateContributionFingerprintFacts, 0, len(values))
	for _, item := range values {
		result = append(result, contributionFingerprint(item.SubjectID(), item.Contribution(), inputs[item.SubjectID()]))
	}
	return result
}
