package setting

import (
	"fmt"
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/topology"
)

// Participants keeps the proposed contributions separate from their expected
// membership. A failed lock check does not remove a requested key or handler.
type Participants struct {
	Expected            map[topology.SubjectID]aggregate.SubjectContribution
	Withheld            []Withheld
	Desired             []aggregate.SubjectContribution
	States              []durable.ManagedAggregateState
	Constraints         []Constraint
	SelectedTargets     reconcile.SelectedTargets
	SelectedProjections reconcile.SelectedProjections
}

type Documents struct {
	participants        Participants
	Batches             map[aggregate.DocumentCodecKey]Batch
	RetainedPiMCP       map[aggregate.ProjectionAddress]aggregate.ProjectionContract
	compositionFailures map[aggregate.DocumentAddress]string
}

func (d Documents) CompositionFailure(key aggregate.DocumentCodecKey) string {
	if !key.CodecContractID().IsPiMCP() {
		return ""
	}
	return d.compositionFailures[key.DocumentAddress()]
}

// GroupDocuments retains unselected baselines needed for composition and move
// checks, without substituting an unselected recipe for an installed value.
func (input Participants) GroupDocuments() (Documents, error) {
	expected := input.Expected
	blocked := slices.Clone(input.Withheld)
	selection := input.SelectedTargets
	desired, err := desiredAggregateSubjects(input.Desired, expected, selection, input.SelectedProjections)
	if err != nil {
		return Documents{}, err
	}
	states, err := selectedAggregateStates(input.States, selection, input.SelectedProjections)
	if err != nil {
		return Documents{}, err
	}
	blocked, err = applyConstraints(blocked, input.Constraints, expected, states)
	if err != nil {
		return Documents{}, err
	}

	retained := PiMCPRetentions(input.Desired, input.States, input.SelectedProjections)
	physical := func(contract aggregate.ProjectionContract) aggregate.ProjectionContract {
		if prior, ok := retained[contract.Address()]; ok && aggregate.IsPiMCPUpgrade(prior, contract) {
			return prior
		}
		return contract
	}
	groups := make(map[aggregate.ProjectionAddress]*Group)
	for subject, contribution := range desired {
		group, err := aggregateGroup(groups, physical(contribution.Contribution().Contract()))
		if err != nil {
			return Documents{}, fmt.Errorf("desired aggregate subject %q: %w", subject, err)
		}
		group.Desired = append(group.Desired, contribution)
	}
	// A handler is independently selectable, but its container claim and
	// ordering also depend on recorded siblings. Carry their exact baselines
	// through the merge, never their unselected recipes.
	for _, state := range input.States {
		if input.SelectedProjections.Includes(state.Subject()) {
			continue
		}
		c := state.Contribution()
		group := groups[c.Address()]
		if group == nil || !input.SelectedProjections.Adopts(group.Desired[0].SubjectID()) {
			continue
		}
		if _, hook := aggregate.HookPlacementForCodec(c.CodecContractID()); !hook {
			continue
		}
		item, err := aggregate.NewSubjectContribution(state.Subject(), c)
		if err != nil {
			return Documents{}, err
		}
		group.Previous = append(group.Previous, state)
		group.Desired = append(group.Desired, item)
	}
	relocating := relocatingAggregateSubjects(input.Desired, input.States)
	for subject, state := range states {
		prior := state.Contribution().Contract()
		group := groups[prior.Address()]
		if group == nil || !aggregate.IsPiMCPUpgrade(prior, group.Contract) {
			group, err = aggregateGroup(groups, prior)
			if err != nil {
				return Documents{}, fmt.Errorf("managed aggregate subject %q: %w", subject, err)
			}
		}
		group.Previous = append(group.Previous, state)
		if _, moving := relocating[subject]; moving {
			if group.Relocating == nil {
				group.Relocating = make(map[topology.SubjectID]struct{})
			}
			group.Relocating[subject] = struct{}{}
		}
	}
	keys := NewKeys()
	for _, state := range input.States {
		keys.Record(state.Subject(), state.Contribution().Address().Document())
	}
	for subject, item := range expected {
		keys.Request(subject, item.Contribution().Address().Document())
	}
	conflicts := keys.Conflicts()

	blockedBySubject := make(map[topology.SubjectID]Withheld, len(blocked))
	for _, fact := range blocked {
		blockedBySubject[fact.Item.SubjectID()] = fact
		group, groupErr := aggregateGroup(groups, physical(fact.Item.Contribution().Contract()))
		if groupErr != nil {
			return Documents{}, fmt.Errorf("blocked aggregate subject %q: %w", fact.Item.SubjectID(), groupErr)
		}
		if group.Blocked == nil {
			group.Blocked = make(map[topology.SubjectID]Withheld)
		}
		group.Blocked[fact.Item.SubjectID()] = fact
	}
	for _, group := range groups {
		for _, subject := range aggregateGroupSubjects(*group) {
			fact, subjectBlocked := blockedBySubject[subject]
			conflict := conflicts[subject]
			if !subjectBlocked && conflict == 0 {
				continue
			}
			if group.Blocked == nil {
				group.Blocked = make(map[topology.SubjectID]Withheld)
			}
			if _, exact := group.Blocked[subject]; exact {
				continue
			}
			item, itemErr := aggregateSubjectItem(*group, subject)
			if itemErr != nil {
				return Documents{}, itemErr
			}
			if !subjectBlocked {
				detail := "cannot exchange an atomic key and its descendant in one apply; settle the previous key separately"
				if conflict == Move {
					detail = "cannot move a managed key between files in one apply; settle the previous key separately"
				}
				group.Blocked[subject] = Withheld{Item: item, Reason: reconcile.ReasonDestinationConflict, Detail: detail}
				continue
			}
			reason := fact.Reason
			detail := "aggregate subject is blocked in another projection: " + fact.Detail
			if fact.Reason.IsLockReadinessError() {
				reason = reconcile.ReasonAggregateLockBlocked
				detail = "aggregate subject is blocked by lock readiness in another projection"
			}
			group.Blocked[subject] = Withheld{
				Item: item, Reason: reason, Detail: detail,
			}
		}
	}

	documents, err := aggregateDocumentGroups(groups)
	if err != nil {
		return Documents{}, err
	}

	return Documents{participants: input, Batches: documents, RetainedPiMCP: retained, compositionFailures: piMCPCompositionFailures(groups)}, nil
}

func aggregateGroup(
	groups map[aggregate.ProjectionAddress]*Group,
	contract aggregate.ProjectionContract,
) (*Group, error) {
	address := contract.Address()
	if group := groups[address]; group != nil {
		if !group.Contract.Equal(contract) {
			return nil, fmt.Errorf("contributors at one projection address have different contracts")
		}
		return group, nil
	}
	group := &Group{Contract: contract}
	groups[address] = group
	return group, nil
}

func aggregateDocumentGroups(
	groups map[aggregate.ProjectionAddress]*Group,
) (map[aggregate.DocumentCodecKey]Batch, error) {
	documents := make(map[aggregate.DocumentCodecKey][]Group)
	for _, group := range groups {
		address := group.Contract.DocumentCodecKey()
		documents[address] = append(documents[address], *group)
	}
	batches := make(map[aggregate.DocumentCodecKey]Batch, len(documents))
	for address, values := range documents {
		sort.Slice(values, func(left int, right int) bool {
			return aggregateAddressKey(values[left].Contract.Address()) <
				aggregateAddressKey(values[right].Contract.Address())
		})
		batch, err := batchFor(values)
		if err != nil {
			return nil, fmt.Errorf("aggregate document %q: %w", address.DocumentAddress().AggregateRoot(), err)
		}
		batches[address] = batch
	}
	return batches, nil
}

func aggregateAddressKey(address aggregate.ProjectionAddress) string {
	document := address.Document()
	return string(document.Target()) + "\x00" + string(document.Scope()) + "\x00" + document.AggregateRoot().String() + "\x00" + address.PlacementID() + "\x00" + string(address.MergeUnit()) + "\x00" + address.KeyPath().String()
}

func aggregateGroupSubjects(group Group) []topology.SubjectID {
	seen := make(map[topology.SubjectID]struct{}, len(group.Desired)+len(group.Previous)+len(group.Blocked))
	for _, item := range group.Desired {
		seen[item.SubjectID()] = struct{}{}
	}
	for _, state := range group.Previous {
		seen[state.Subject()] = struct{}{}
	}
	for subject := range group.Blocked {
		seen[subject] = struct{}{}
	}
	result := make([]topology.SubjectID, 0, len(seen))
	for subject := range seen {
		result = append(result, subject)
	}
	sort.Slice(result, func(left int, right int) bool { return topology.CompareSubjectID(result[left], result[right]) < 0 })
	return result
}

func aggregateSubjectItem(
	group Group,
	subject topology.SubjectID,
) (aggregate.SubjectContribution, error) {
	for _, item := range group.Desired {
		if item.SubjectID() == subject {
			return item, nil
		}
	}
	for _, state := range group.Previous {
		if state.Subject() != subject {
			continue
		}
		return aggregate.NewSubjectContribution(subject, state.Contribution())
	}
	if fact, present := group.Blocked[subject]; present {
		return fact.Item, nil
	}
	return aggregate.SubjectContribution{}, fmt.Errorf("aggregate group has no contribution for subject %q", subject)
}

func (group Group) InitialProjection(desired *aggregate.ContributionSet, current aggregate.ProjectionState) Projection {
	projection := Projection{AggregateProjectionDecisionInput: reconcile.AggregateProjectionDecisionInput{
		Contract: group.Contract, Desired: desired,
		Previous: append([]durable.ManagedAggregateState(nil), group.Previous...), Before: current,
	}}
	if len(group.Previous) > 0 && group.Previous[0].Contribution().CodecContractID().IsPiMCP() {
		projection.RemovalNotice = reconcile.PiMCPRemovalNotice
	}
	if len(group.Blocked) != 0 {
		failures := make(map[topology.SubjectID]control.Finding, len(group.Blocked))
		for subject, block := range group.Blocked {
			failures[subject] = control.Finding{Reason: block.Reason, Detail: block.Detail}
		}
		return projection.refuseSubjects(aggregateGroupSubjects(group), failures)
	}
	// Validate the rendered declarations even when the host file cannot be read.
	if _, hook := aggregate.HookPlacementForCodec(group.Contract.CodecContractID()); hook &&
		len(group.Desired) > 1 && !commandhook.DistinctHandlers(group.Desired) &&
		(len(group.Previous) == 0 || ownershipChanged(projection)) {
		return Block(projection, reconcile.ReasonInvalidDesiredState,
			"hooks in the same file must differ in event, matcher, command or handler options")
	}
	return projection
}
