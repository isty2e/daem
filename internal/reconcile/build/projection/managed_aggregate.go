package projection

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// DocumentBinding joins requested participants to their lock and prior records.
// Fresh observations are acquired only after Bind determines the read set.
type DocumentBinding struct {
	Locked              lock.LockedSection
	Expected            []lock.LockedSubjectContract
	Desired             []aggregate.SubjectContribution
	Constraints         []setting.Constraint
	States              []durable.ManagedAggregateState
	SelectedTargets     reconcile.SelectedTargets
	SelectedProjections reconcile.SelectedProjections
	Settings            setting.Control
	Codecs              aggregate.CodecCatalog
}

// Bind checks the complete contracts once, before any grouping or rendering.
func (input DocumentBinding) Bind() (setting.Documents, error) {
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
	drafts := make([]aggregateDecision, 0, len(addresses))
	for _, address := range addresses {
		batch := documents[address]
		if detail := layout.CompositionFailure(address); detail != "" {
			decision := blockedAggregateDocument(batch, batch.Blocked(reconcile.ReasonInvalidDesiredState, detail))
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
