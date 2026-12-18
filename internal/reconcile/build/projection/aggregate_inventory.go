package projection

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// InventorySupply distinguishes concrete requests from unexpanded commands.
// A concrete request competes for a live match even without matching supply.
// An unexpanded hook identifies only a placement.
type InventorySupply uint8

const (
	InventoryUnconfirmed InventorySupply = iota
	InventorySupplied
	InventoryUnexpanded
)

type AggregateInventory struct {
	views    map[aggregate.DocumentCodecKey]aggregate.Selection
	recorded map[aggregate.ProjectionAddress]aggregate.ContributionSet
	requests []aggregate.ContributionSet
	supply   map[topology.SubjectID]InventorySupply
}

type InventoryEvidence struct {
	Evidence      []observe.AggregateEvidence
	Failures      []observe.AggregateObservationFailure
	Preconditions []observe.AggregatePreconditionEvidence
	Owner         stateauthority.Authority
	Ownership     []observe.OwnershipObservation
	SettingClaims observe.SettingClaims
	Codecs        aggregate.CodecCatalog
}

// AggregateFinding is a confirmed unowned match or an ownership blocker.
type AggregateFinding struct {
	Subject  topology.SubjectID
	Contract aggregate.ProjectionContract
	Reason   reconcile.ActionReason
	Detail   string
}

// NewAggregateInventory groups each role independently. A subject may have
// moved, or request a different handler under the same name.
func NewAggregateInventory(
	desired []aggregate.SubjectContribution,
	states []durable.ManagedAggregateState,
	supply map[topology.SubjectID]InventorySupply,
) (AggregateInventory, error) {
	prior := make([]aggregate.SubjectContribution, 0, len(states))
	for _, row := range states {
		item, err := aggregate.NewSubjectContribution(row.Subject(), row.Contribution())
		if err != nil {
			return AggregateInventory{}, err
		}
		prior = append(prior, item)
	}
	records, err := aggregate.PartitionContributionSets(prior)
	if err != nil {
		return AggregateInventory{}, err
	}
	requests, err := aggregate.PartitionContributionSets(desired)
	if err != nil {
		return AggregateInventory{}, err
	}

	inventory := AggregateInventory{
		views:    make(map[aggregate.DocumentCodecKey]aggregate.Selection),
		recorded: make(map[aggregate.ProjectionAddress]aggregate.ContributionSet, len(records)),
		requests: requests,
		supply:   maps.Clone(supply),
	}

	contracts := make(map[aggregate.DocumentCodecKey][]aggregate.ProjectionContract)
	for _, record := range records {
		inventory.recorded[record.Address()] = record
		key := record.Contract().DocumentCodecKey()
		contracts[key] = append(contracts[key], record.Contract())
	}
	for _, request := range requests {
		contract := request.Contract()
		if prior, ok := inventory.recorded[request.Address()]; ok {
			if prior.Contract().Equal(contract) {
				continue
			}
			if !aggregate.IsPiMCPUpgrade(prior.Contract(), contract) {
				return AggregateInventory{}, fmt.Errorf("aggregate document contains contract drift at %q", request.Address().KeyPath().String())
			}
		}
		key := contract.DocumentCodecKey()
		contracts[key] = append(contracts[key], contract)
	}
	for key, values := range contracts {
		view, err := aggregate.NewSelection(values)
		if err != nil {
			return AggregateInventory{}, err
		}
		inventory.views[key] = view
	}
	return inventory, nil
}

func (inventory AggregateInventory) Selections() []aggregate.Selection {
	keys := slices.SortedFunc(maps.Keys(inventory.views), aggregate.DocumentCodecKey.Compare)
	result := make([]aggregate.Selection, 0, len(keys))
	for _, key := range keys {
		result = append(result, inventory.views[key])
	}
	return result
}

// One address can have both a recorded and a requested codec view.
type inventoryViewKey struct {
	address aggregate.ProjectionAddress
	codec   aggregate.CodecContractID
}

func (inventory AggregateInventory) liveProjections(input InventoryEvidence) (map[inventoryViewKey]aggregate.ProjectionState, error) {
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
	if err := validateAggregateObservationCoverage(inventory.views, evidence, failures, preconditions); err != nil {
		return nil, err
	}

	live := make(map[inventoryViewKey]aggregate.ProjectionState)
	for key, selection := range inventory.views {
		if failure, failed := failures[key]; failed {
			if err := validateAggregateSelection(failure.Selection(), selection); err != nil {
				return nil, err
			}
			continue
		}
		view, observed := evidence[key]
		if !observed {
			continue
		}
		if err := validateAggregateEvidenceSelection(view, selection); err != nil {
			return nil, err
		}
		if _, native := aggregate.AgentConfigSyntaxForCodec(key.CodecContractID()); !native {
			_, reason, _, err := reconcileAggregatePreconditions(selection, preconditions[key])
			if err != nil {
				return nil, err
			}
			if reason != "" {
				continue
			}
		} else if len(preconditions[key]) != 0 {
			return nil, fmt.Errorf("native requirements are not fixed aggregate precondition evidence")
		}

		for _, state := range view.Snapshot().States() {
			live[inventoryViewKey{state.Contract().Address(), key.CodecContractID()}] = state
		}
	}
	return live, nil
}

func (inventory AggregateInventory) Classify(input InventoryEvidence) ([]AggregateFinding, error) {
	live, err := inventory.liveProjections(input)
	if err != nil {
		return nil, err
	}
	checks, err := newOwnershipChecks(input.Owner, input.Ownership, input.SettingClaims)
	if err != nil {
		return nil, err
	}

	var findings []AggregateFinding
	blocked := func(set aggregate.ContributionSet) bool {
		_, managed := inventory.recorded[set.Address()]
		reason, detail := aggregateOwnershipBlock(set.Contract(), managed, checks)
		if reason == "" {
			return false
		}
		for _, item := range set.Contributions() {
			findings = append(findings, AggregateFinding{item.SubjectID(), set.Contract(), reason, detail})
		}
		return true
	}

	for _, record := range inventory.recorded {
		blocked(record)
	}
	for _, request := range inventory.requests {
		address := request.Address()
		if items := request.Contributions(); len(items) == 1 {
			subject := items[0].SubjectID()
			if reason, detail, handled := checks.configurationChange(subject, address.Document(), address.Footprint()); handled {
				if reason != "" {
					findings = append(findings, AggregateFinding{subject, request.Contract(), reason, detail})
				}
				continue
			}
		}
		if blocked(request) {
			continue
		}
		state, observed := live[inventoryViewKey{request.Address(), request.Contract().CodecContractID()}]
		if !observed || !state.Present() {
			continue
		}
		matches, err := inventory.unowned(request, state, input.Codecs)
		if err != nil {
			return nil, err
		}
		findings = append(findings, matches...)
	}
	return findings, nil
}

func (inventory AggregateInventory) unowned(
	request aggregate.ContributionSet,
	state aggregate.ProjectionState,
	codecs aggregate.CodecCatalog,
) ([]AggregateFinding, error) {
	recorded, managed := inventory.recorded[request.Address()]
	id := request.Contract().CodecContractID()
	if _, hook := aggregate.HookPlacementForCodec(id); managed && !hook {
		return nil, nil
	}

	items := request.Contributions()
	concrete := slices.DeleteFunc(items, func(item aggregate.SubjectContribution) bool {
		return inventory.supply[item.SubjectID()] == InventoryUnexpanded
	})
	if len(concrete) == 0 {
		return nil, nil
	}
	var err error
	if len(concrete) != len(items) {
		request, err = aggregate.NewContributionSet(concrete)
		if err != nil {
			return nil, err
		}
	}

	codec, ok := codecs.Lookup(id)
	if !ok {
		return nil, fmt.Errorf("aggregate codec %q is not admitted", id)
	}
	var occupancy aggregate.ContributionOccupancySet
	if managed {
		hooks, ok := codec.(interface {
			ClassifyUnmanagedHooks(aggregate.ProjectionState, aggregate.ContributionSet, aggregate.ContributionSet) (aggregate.ContributionOccupancySet, error)
		})
		if !ok {
			return nil, fmt.Errorf("hook codec %q lacks handler attribution", id)
		}
		occupancy, err = hooks.ClassifyUnmanagedHooks(state, request, recorded)
	} else {
		occupancy, err = codec.ClassifyContributionOccupancy(state, request)
	}
	if err != nil {
		return nil, err
	}

	var findings []AggregateFinding
	for _, item := range concrete {
		subject := item.SubjectID()
		if fact, _ := occupancy.State(subject); fact == aggregate.ContributionPresent && inventory.supply[subject] == InventorySupplied {
			findings = append(findings, AggregateFinding{
				Subject: subject, Contract: request.Contract(),
				Reason: reconcile.ReasonUnmanagedOutputExists, Detail: unmanagedAggregateDetail,
			})
		}
	}
	return findings, nil
}
