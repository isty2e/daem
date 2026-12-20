package projection

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// AggregateInput contains reproducible lock facts, ephemeral desired values,
// fresh codec evidence, and durable prior ownership. It performs no I/O.
type AggregateInput struct {
	Locked                 lock.LockedSection
	Expected               []lock.LockedSubjectContract
	Desired                []aggregate.SubjectContribution
	Constraints            []setting.Constraint
	Hooks                  setting.HookProposals
	States                 []durable.ManagedAggregateState
	Evidence               []observe.AggregateEvidence
	ObservationFailures    []observe.AggregateObservationFailure
	PreconditionEvidence   []observe.AggregatePreconditionEvidence
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	ManageUnmanagedMatches bool
	Settings               setting.Control
	Codecs                 aggregate.CodecCatalog
}

// BuildAggregateDecisions reconciles semantic projections by address, then
// batches every projection sharing one physical document and codec.
func BuildAggregateDecisions(input AggregateInput) ([]reconcile.AggregateDecision, error) {
	return buildAggregateDecisions(input, nil)
}

func buildAggregateDecisions(input AggregateInput, replacement *topologyprojection.AgentConfigKeySelection) ([]reconcile.AggregateDecision, error) {
	layout, err := input.Bind()
	if err != nil {
		return nil, err
	}
	facts := DocumentEvidence{Evidence: input.Evidence, Failures: input.ObservationFailures, Preconditions: input.PreconditionEvidence, Settings: input.Settings, Codecs: input.Codecs}
	return facts.assess(layout, input.ManageUnmanagedMatches, input.Hooks, replacement)
}

// Bind checks the complete contracts once, before any grouping or rendering.
func (input AggregateInput) Bind() (setting.Documents, error) {
	expected, blocked, err := input.expectedAggregateSubjects(input.SelectedTargets)
	if err != nil {
		return setting.Documents{}, err
	}
	desired, states := input.Settings.IndependentContributions(input.Desired, input.States)
	participants := setting.Participants{
		Expected: expected, Withheld: blocked, Desired: desired, States: states, Constraints: input.Constraints,
		SelectedTargets: input.SelectedTargets, SelectedProjections: input.SelectedProjections,
	}
	return participants.GroupDocuments()
}

func (input DocumentEvidence) Assess(layout setting.Documents, manage bool, hooks setting.HookProposals) ([]reconcile.AggregateDecision, error) {
	return input.assess(layout, manage, hooks, nil)
}

func (input DocumentEvidence) assess(layout setting.Documents, manage bool, hooks setting.HookProposals, replacement *topologyprojection.AgentConfigKeySelection) ([]reconcile.AggregateDecision, error) {
	documents := layout.Batches
	evidence, err := aggregateEvidenceIndex(input.Evidence)
	if err != nil {
		return nil, err
	}
	failures, err := aggregateObservationFailureIndex(input.Failures)
	if err != nil {
		return nil, err
	}
	preconditions, err := aggregatePreconditionEvidenceIndex(input.Preconditions)
	if err != nil {
		return nil, err
	}
	checks := input.Settings

	if err := validateAggregateObservationCoverage(documents, evidence, failures, preconditions); err != nil {
		return nil, err
	}
	addresses := layout.Addresses()
	compositionFailures := layout.CompositionFailures
	drafts := make([]aggregateDecision, 0, len(addresses))
	for _, address := range addresses {
		batch := documents[address]
		if detail := compositionFailures[address.DocumentAddress()]; detail != "" && address.CodecContractID().IsPiMCP() {
			decision := blockedAggregateDocument(batch.Groups, address.DocumentAddress(), address.CodecContractID(), reconcile.ReasonInvalidDesiredState, detail, nil)
			drafts = append(drafts, decision)
			continue
		}
		decision, err := prepareAggregateDocument(
			batch,
			evidence,
			failures,
			preconditions,
			manage,
			replacement,
			input.Codecs,
		)
		if err != nil {
			return nil, err
		}

		drafts = append(drafts, decision)
	}

	for i := range drafts {
		if err := drafts[i].settle(checks, hooks, layout.Selection()); err != nil {
			return nil, err
		}
	}
	return canonicalAggregateDecisions(drafts)
}
