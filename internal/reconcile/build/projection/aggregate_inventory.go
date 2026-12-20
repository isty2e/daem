package projection

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
)

type AggregateInventory struct {
	views    map[aggregate.DocumentCodecKey]aggregate.Selection
	subjects setting.Inventory
}

type DocumentEvidence struct {
	Evidence      []observe.AggregateEvidence
	Failures      []observe.AggregateObservationFailure
	Preconditions []observe.AggregatePreconditionEvidence
	Settings      setting.Control
	Codecs        aggregate.CodecCatalog
}

// NewAggregateInventory groups each role independently. A subject may have
// moved, or request a different handler under the same name.
func NewAggregateInventory(
	desired []aggregate.SubjectContribution,
	states []durable.ManagedAggregateState,
	supply map[topology.SubjectID]setting.InventorySupply,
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
		views: make(map[aggregate.DocumentCodecKey]aggregate.Selection),
		subjects: setting.Inventory{
			Recorded: make(map[aggregate.ProjectionAddress]aggregate.ContributionSet, len(records)),
			Requests: requests,
			Supply:   maps.Clone(supply),
		},
	}

	contracts := make(map[aggregate.DocumentCodecKey][]aggregate.ProjectionContract)
	for _, record := range records {
		inventory.subjects.Recorded[record.Address()] = record
		key := record.Contract().DocumentCodecKey()
		contracts[key] = append(contracts[key], record.Contract())
	}
	for _, request := range requests {
		contract := request.Contract()
		if prior, ok := inventory.subjects.Recorded[request.Address()]; ok {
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

func (inventory AggregateInventory) liveProjections(input DocumentEvidence) (map[inventoryViewKey]aggregate.ProjectionState, error) {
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

func (inventory AggregateInventory) Classify(input DocumentEvidence) ([]setting.AggregateFinding, error) {
	live, err := inventory.liveProjections(input)
	if err != nil {
		return nil, err
	}

	findings, probes, err := input.Settings.InspectInventory(inventory.subjects)
	if err != nil {
		return nil, err
	}
	for _, probe := range probes {
		request := probe.Candidates
		id := request.Contract().CodecContractID()
		state, observed := live[inventoryViewKey{request.Address(), id}]
		if !observed || !state.Present() {
			continue
		}
		codec, ok := input.Codecs.Lookup(id)
		if !ok {
			return nil, fmt.Errorf("aggregate codec %q is not admitted", id)
		}
		var occupancy aggregate.ContributionOccupancySet
		if probe.Recorded != nil {
			hooks, ok := codec.(interface {
				ClassifyUnmanagedHooks(aggregate.ProjectionState, aggregate.ContributionSet, aggregate.ContributionSet) (aggregate.ContributionOccupancySet, error)
			})
			if !ok {
				return nil, fmt.Errorf("hook codec %q lacks handler attribution", id)
			}
			occupancy, err = hooks.ClassifyUnmanagedHooks(state, request, *probe.Recorded)
		} else {
			occupancy, err = codec.ClassifyContributionOccupancy(state, request)
		}
		if err != nil {
			return nil, err
		}

		matches, err := inventory.subjects.Matches(probe, occupancy)
		if err != nil {
			return nil, err
		}
		findings = append(findings, matches...)
	}
	return findings, nil
}
