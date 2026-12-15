package projection

import (
	"fmt"
	"sort"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// AggregateInput contains reproducible lock facts, ephemeral desired values,
// fresh codec evidence, and durable prior ownership. It performs no I/O.
type AggregateInput struct {
	Locked                 lock.LockedSection
	Expected               []lock.LockedSubjectContract
	Desired                []aggregate.SubjectContribution
	Constraints            []AggregateSubjectConstraint
	RemovalNotices         []AggregateRemovalNotice
	States                 []durable.ManagedAggregateState
	Evidence               []observe.AggregateEvidence
	ObservationFailures    []observe.AggregateObservationFailure
	PreconditionEvidence   []observe.AggregatePreconditionEvidence
	SelectedTargets        reconcile.SelectedTargets
	SelectedProjections    reconcile.SelectedProjections
	ManageUnmanagedMatches bool
	Owner                  stateauthority.Authority
	Ownership              []observe.OwnershipObservation
	Codecs                 aggregate.CodecCatalog
}

// AggregateRemovalNotice carries operation-local post-removal evidence for one
// managed subject. It is diagnostic only and grants no mutation authority.
type AggregateRemovalNotice struct {
	subject topology.SubjectID
	detail  string
}

// NewAggregateRemovalNotice constructs one non-authoritative removal notice.
func NewAggregateRemovalNotice(
	subject topology.SubjectID,
	detail string,
) (AggregateRemovalNotice, error) {
	if err := subject.Validate(); err != nil {
		return AggregateRemovalNotice{}, fmt.Errorf("aggregate removal notice subject: %w", err)
	}
	if subject.Kind() != topology.SubjectProjection {
		return AggregateRemovalNotice{}, fmt.Errorf(
			"aggregate removal notice requires a projection subject",
		)
	}
	if strings.TrimSpace(detail) == "" || strings.TrimSpace(detail) != detail {
		return AggregateRemovalNotice{}, fmt.Errorf(
			"aggregate removal notice detail must be non-empty and trimmed",
		)
	}
	return AggregateRemovalNotice{subject: subject, detail: detail}, nil
}

func (notice AggregateRemovalNotice) Subject() topology.SubjectID { return notice.subject }
func (notice AggregateRemovalNotice) Detail() string              { return notice.detail }

// AggregateSubjectConstraint is one fresh external condition that blocks a
// subject without changing its locked projection or granting mutation authority
// to the condition's observer.
type AggregateSubjectConstraint struct {
	subject topology.SubjectID
	reason  reconcile.ActionReason
	detail  string
}

// NewAggregateSubjectConstraint constructs one normalized planning constraint.
func NewAggregateSubjectConstraint(
	subject topology.SubjectID,
	reason reconcile.ActionReason,
	detail string,
) (AggregateSubjectConstraint, error) {
	if err := subject.Validate(); err != nil {
		return AggregateSubjectConstraint{}, fmt.Errorf("aggregate constraint subject: %w", err)
	}
	if reason == "" {
		return AggregateSubjectConstraint{}, fmt.Errorf("aggregate constraint reason is required")
	}
	if detail == "" {
		return AggregateSubjectConstraint{}, fmt.Errorf("aggregate constraint detail is required")
	}
	return AggregateSubjectConstraint{subject: subject, reason: reason, detail: detail}, nil
}

func (constraint AggregateSubjectConstraint) Subject() topology.SubjectID {
	return constraint.subject
}

func (constraint AggregateSubjectConstraint) Reason() reconcile.ActionReason {
	return constraint.reason
}

func (constraint AggregateSubjectConstraint) Detail() string {
	return constraint.detail
}

type aggregateGroupInput struct {
	contract   aggregate.ProjectionContract
	desired    []aggregate.SubjectContribution
	previous   []durable.ManagedAggregateState
	relocating map[topology.SubjectID]struct{}
	blocked    map[topology.SubjectID]aggregateBlockedSubject
}

type aggregateBlockedSubject struct {
	item   aggregate.SubjectContribution
	reason reconcile.ActionReason
	detail string
}

// BuildAggregateDecisions reconciles semantic projections by address, then
// batches every projection sharing one physical document and codec.
func BuildAggregateDecisions(input AggregateInput) ([]reconcile.AggregateDecision, error) {
	return buildAggregateDecisions(input, nil)
}

func buildAggregateDecisions(input AggregateInput, replacement *topologyprojection.AgentConfigKeySelection) ([]reconcile.AggregateDecision, error) {
	selection := selectedTargetSet(input.SelectedTargets)
	expected, blocked, err := expectedAggregateSubjects(
		input.Locked,
		input.Expected,
		selection,
		input.SelectedProjections,
		input.Codecs,
	)
	if err != nil {
		return nil, err
	}
	desired, err := desiredAggregateSubjects(input.Desired, expected, selection, input.SelectedProjections)
	if err != nil {
		return nil, err
	}
	states, err := selectedAggregateStates(input.States, selection, input.SelectedProjections)
	if err != nil {
		return nil, err
	}
	blocked, err = applyAggregateSubjectConstraints(blocked, input.Constraints, expected, states)
	if err != nil {
		return nil, err
	}
	removalNotices, err := aggregateRemovalNoticeIndex(input.RemovalNotices)
	if err != nil {
		return nil, err
	}
	evidence, err := aggregateEvidenceIndex(input.Evidence)
	if err != nil {
		return nil, err
	}
	failures, err := aggregateObservationFailureIndex(input.ObservationFailures)
	if err != nil {
		return nil, err
	}
	preconditions, err := aggregatePreconditionEvidenceIndex(input.PreconditionEvidence)
	if err != nil {
		return nil, err
	}
	ownershipEvidence, ownershipConflicts, err := ownershipObservations(input.Ownership)
	if err != nil {
		return nil, err
	}

	groups := make(map[aggregate.ProjectionAddress]*aggregateGroupInput)
	for subject, contribution := range desired {
		group, err := aggregateGroup(groups, contribution.Contribution().Contract())
		if err != nil {
			return nil, fmt.Errorf("desired aggregate subject %q: %w", subject, err)
		}
		group.desired = append(group.desired, contribution)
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
		if group == nil || !input.SelectedProjections.Adopts(group.desired[0].SubjectID()) {
			continue
		}
		if _, hook := aggregate.HookPlacementForCodec(c.CodecContractID()); !hook {
			continue
		}
		item, err := aggregate.NewSubjectContribution(state.Subject(), c)
		if err != nil {
			return nil, err
		}
		group.previous = append(group.previous, state)
		group.desired = append(group.desired, item)
	}
	relocating := relocatingAggregateSubjects(input.Desired, input.States)
	for subject, state := range states {
		prior := state.Contribution().Contract()
		group := groups[prior.Address()]
		if group == nil || !aggregate.IsPiMCPSharedTransition(prior, group.contract) {
			group, err = aggregateGroup(groups, prior)
			if err != nil {
				return nil, fmt.Errorf("managed aggregate subject %q: %w", subject, err)
			}
		}
		group.previous = append(group.previous, state)
		if _, moving := relocating[subject]; moving {
			if group.relocating == nil {
				group.relocating = make(map[topology.SubjectID]struct{})
			}
			group.relocating[subject] = struct{}{}
		}
	}
	blockedBySubject := make(map[topology.SubjectID]aggregateBlockedSubject, len(blocked))
	for _, fact := range blocked {
		blockedBySubject[fact.item.SubjectID()] = fact
		group, groupErr := aggregateGroup(groups, fact.item.Contribution().Contract())
		if groupErr != nil {
			return nil, fmt.Errorf("blocked aggregate subject %q: %w", fact.item.SubjectID(), groupErr)
		}
		if group.blocked == nil {
			group.blocked = make(map[topology.SubjectID]aggregateBlockedSubject)
		}
		group.blocked[fact.item.SubjectID()] = fact
	}
	for _, group := range groups {
		for _, subject := range aggregateGroupSubjects(*group) {
			fact, subjectBlocked := blockedBySubject[subject]
			if !subjectBlocked {
				continue
			}
			if group.blocked == nil {
				group.blocked = make(map[topology.SubjectID]aggregateBlockedSubject)
			}
			if _, exact := group.blocked[subject]; exact {
				continue
			}
			item, itemErr := aggregateSubjectItem(*group, subject)
			if itemErr != nil {
				return nil, itemErr
			}
			reason := fact.reason
			detail := "aggregate subject is blocked in another projection: " + fact.detail
			if fact.reason.IsLockReadinessError() {
				reason = reconcile.ReasonAggregateLockBlocked
				detail = "aggregate subject is blocked by lock readiness in another projection"
			}
			group.blocked[subject] = aggregateBlockedSubject{
				item: item, reason: reason, detail: detail,
			}
		}
	}

	documents, err := aggregateDocumentGroups(groups)
	if err != nil {
		return nil, err
	}
	if err := validateAggregateObservationCoverage(documents, evidence, failures, preconditions); err != nil {
		return nil, err
	}
	addresses := make([]aggregate.DocumentCodecKey, 0, len(documents))
	for address := range documents {
		addresses = append(addresses, address)
	}
	sort.Slice(addresses, func(left int, right int) bool {
		return addresses[left].Compare(addresses[right]) < 0
	})
	drafts := make([]aggregateDecision, 0, len(addresses))
	for _, address := range addresses {
		decision, err := reconcileAggregateDocument(
			documents[address],
			evidence,
			failures,
			preconditions,
			input.ManageUnmanagedMatches,
			replacement,
			input.Owner,
			ownershipEvidence,
			ownershipConflicts,
			input.Codecs,
		)
		if err != nil {
			return nil, err
		}
		applyAggregateRemovalNotices(&decision, removalNotices)
		drafts = append(drafts, decision)
	}
	for subject, notice := range removalNotices {
		if !notice.matched {
			return nil, fmt.Errorf(
				"aggregate removal notice subject %q has no selected aggregate state",
				subject,
			)
		}
	}
	sort.SliceStable(drafts, func(left int, right int) bool {
		return aggregateDecisionKey(drafts[left]) < aggregateDecisionKey(drafts[right])
	})
	return canonicalAggregateDecisions(drafts)
}

type indexedAggregateRemovalNotice struct {
	detail  string
	matched bool
}

func aggregateRemovalNoticeIndex(
	notices []AggregateRemovalNotice,
) (map[topology.SubjectID]*indexedAggregateRemovalNotice, error) {
	result := make(
		map[topology.SubjectID]*indexedAggregateRemovalNotice,
		len(notices),
	)
	for index, notice := range notices {
		if err := notice.Subject().Validate(); err != nil {
			return nil, fmt.Errorf("aggregate removal notice[%d]: %w", index, err)
		}
		if strings.TrimSpace(notice.Detail()) == "" ||
			strings.TrimSpace(notice.Detail()) != notice.Detail() {
			return nil, fmt.Errorf(
				"aggregate removal notice[%d] detail is invalid",
				index,
			)
		}
		if _, duplicate := result[notice.Subject()]; duplicate {
			return nil, fmt.Errorf(
				"duplicate aggregate removal notice for subject %q",
				notice.Subject(),
			)
		}
		result[notice.Subject()] = &indexedAggregateRemovalNotice{
			detail: notice.Detail(),
		}
	}
	return result, nil
}

func applyAggregateRemovalNotices(
	decision *aggregateDecision,
	notices map[topology.SubjectID]*indexedAggregateRemovalNotice,
) {
	for projectionIndex := range decision.projections {
		projection := &decision.projections[projectionIndex]
		for deltaIndex := range projection.deltas {
			delta := &projection.deltas[deltaIndex]
			notice, present := notices[delta.subject]
			if !present {
				continue
			}
			notice.matched = true
			if delta.kind != reconcile.AggregateRemove {
				continue
			}
			if delta.detail == "" {
				delta.detail = notice.detail
			} else {
				delta.detail += "; " + notice.detail
			}
		}
	}
}

func applyAggregateSubjectConstraints(
	blocked []aggregateBlockedSubject,
	constraints []AggregateSubjectConstraint,
	expected map[topology.SubjectID]aggregate.SubjectContribution,
	states map[topology.SubjectID]durable.ManagedAggregateState,
) ([]aggregateBlockedSubject, error) {
	alreadyBlocked := make(map[topology.SubjectID]struct{}, len(blocked))
	for _, fact := range blocked {
		alreadyBlocked[fact.item.SubjectID()] = struct{}{}
	}
	seenConstraints := make(map[topology.SubjectID]struct{}, len(constraints))
	for index, constraint := range constraints {
		if err := constraint.Subject().Validate(); err != nil {
			return nil, fmt.Errorf("aggregate constraint[%d]: %w", index, err)
		}
		if constraint.Reason() == "" || constraint.Detail() == "" {
			return nil, fmt.Errorf("aggregate constraint[%d] is incomplete", index)
		}
		subject := constraint.Subject()
		if _, duplicate := seenConstraints[subject]; duplicate {
			return nil, fmt.Errorf("duplicate aggregate constraint for subject %q", subject)
		}
		seenConstraints[subject] = struct{}{}
		item, present := expected[subject]
		if !present {
			prior, selected := states[subject]
			if !selected {
				return nil, fmt.Errorf(
					"aggregate constraint subject %q has no selected expectation or prior state",
					subject,
				)
			}
			var err error
			item, err = aggregate.NewSubjectContribution(subject, prior.Contribution())
			if err != nil {
				return nil, err
			}
		}
		if _, blockedByLock := alreadyBlocked[subject]; blockedByLock {
			continue
		}
		blocked = append(blocked, aggregateBlockedSubject{
			item: item, reason: constraint.Reason(), detail: constraint.Detail(),
		})
		alreadyBlocked[subject] = struct{}{}
	}
	return blocked, nil
}

func aggregateGroup(
	groups map[aggregate.ProjectionAddress]*aggregateGroupInput,
	contract aggregate.ProjectionContract,
) (*aggregateGroupInput, error) {
	address := contract.Address()
	if group := groups[address]; group != nil {
		if !group.contract.Equal(contract) {
			return nil, fmt.Errorf("contributors at one projection address have different contracts")
		}
		return group, nil
	}
	group := &aggregateGroupInput{contract: contract}
	groups[address] = group
	return group, nil
}

func aggregateDocumentGroups(
	groups map[aggregate.ProjectionAddress]*aggregateGroupInput,
) (map[aggregate.DocumentCodecKey][]aggregateGroupInput, error) {
	documents := make(map[aggregate.DocumentCodecKey][]aggregateGroupInput)
	for _, group := range groups {
		address := group.contract.DocumentCodecKey()
		documents[address] = append(documents[address], *group)
	}
	for address, values := range documents {
		sort.Slice(values, func(left int, right int) bool {
			return aggregateAddressKey(values[left].contract.Address()) <
				aggregateAddressKey(values[right].contract.Address())
		})
		contracts := make([]aggregate.ProjectionContract, len(values))
		for index, group := range values {
			contracts[index] = group.contract
		}
		if _, err := aggregate.NewSelection(contracts); err != nil {
			return nil, fmt.Errorf("aggregate document %q: %w", address.DocumentAddress().AggregateRoot(), err)
		}
		documents[address] = values
	}
	return documents, nil
}
