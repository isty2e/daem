package mcp

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

type aggregateProjectionObservation struct {
	state                      aggregate.ProjectionState
	observed                   bool
	failureReason              aggregate.CodecFailureReason
	readUnavailable            bool
	unsupportedAlternateConfig bool
}

type aggregateObservationIndex struct {
	evidence      map[aggregate.DocumentCodecKey]observe.AggregateEvidence
	failures      map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure
	preconditions map[aggregate.DocumentCodecKey]map[aggregate.OperationPrecondition]bool
}

func newAggregateObservationIndex(
	evidence []observe.AggregateEvidence,
	failures []observe.AggregateObservationFailure,
	preconditions []observe.AggregatePreconditionEvidence,
) (aggregateObservationIndex, error) {
	result := aggregateObservationIndex{
		evidence:      make(map[aggregate.DocumentCodecKey]observe.AggregateEvidence, len(evidence)),
		failures:      make(map[aggregate.DocumentCodecKey]observe.AggregateObservationFailure, len(failures)),
		preconditions: make(map[aggregate.DocumentCodecKey]map[aggregate.OperationPrecondition]bool),
	}
	for _, item := range evidence {
		address := item.DocumentCodecKey()
		if _, duplicate := result.evidence[address]; duplicate {
			return aggregateObservationIndex{}, fmt.Errorf("duplicate MCP aggregate evidence")
		}
		result.evidence[address] = item
	}
	for _, item := range failures {
		address := item.DocumentCodecKey()
		if _, duplicate := result.failures[address]; duplicate {
			return aggregateObservationIndex{}, fmt.Errorf("duplicate MCP aggregate failed observation")
		}
		if _, successful := result.evidence[address]; successful {
			return aggregateObservationIndex{}, fmt.Errorf("MCP aggregate has both evidence and failed observation")
		}
		result.failures[address] = item
	}
	for _, item := range preconditions {
		byContract := result.preconditions[item.Owner()]
		if byContract == nil {
			byContract = make(map[aggregate.OperationPrecondition]bool)
			result.preconditions[item.Owner()] = byContract
		}
		precondition := item.Precondition()
		if _, duplicate := byContract[precondition]; duplicate {
			return aggregateObservationIndex{}, fmt.Errorf("duplicate MCP aggregate precondition evidence")
		}
		byContract[precondition] = item.Satisfied()
	}
	return result, nil
}

// ObservationContract returns the physical selection that covers a locked entry.
// Retiring a legacy sibling keeps the old codec for the single file edit.
func ObservationContract(
	locked aggregate.ProjectionContract,
	retained map[aggregate.ProjectionAddress]aggregate.ProjectionContract,
) aggregate.ProjectionContract {
	if prior, ok := retained[locked.Address()]; ok && aggregate.IsPiMCPUpgrade(prior, locked) {
		return prior
	}
	return locked
}

func (index aggregateObservationIndex) lockedProjection(
	locked aggregate.ProjectionContract,
	retained map[aggregate.ProjectionAddress]aggregate.ProjectionContract, codecs aggregate.CodecCatalog,
) (aggregateProjectionObservation, error) {
	physical := ObservationContract(locked, retained)
	view, err := index.projection(physical)
	if err != nil || physical.Equal(locked) {
		return view, err
	}

	// Classify the locked fields on the same guarded image, even if decoding
	// the old selection failed on a different entry.
	key := physical.DocumentCodecKey()
	var document aggregate.Document
	if view.observed {
		document = index.evidence[key].Document()
	} else {
		var captured bool
		document, captured = index.failures[key].Document()
		if !captured {
			return view, nil
		}
	}

	codec, ok := codecs.Lookup(locked.CodecContractID())
	if !ok {
		return aggregateProjectionObservation{}, fmt.Errorf("MCP codec %q is not admitted", locked.CodecContractID())
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{locked})
	if err != nil {
		return aggregateProjectionObservation{}, err
	}
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		return aggregateProjectionObservation{failureReason: failure.Reason()}, nil
	}
	state, covered := snapshot.State(locked)
	if !covered {
		return aggregateProjectionObservation{}, fmt.Errorf("MCP upgrade observation does not cover locked projection")
	}
	return aggregateProjectionObservation{state: state, observed: true}, nil
}

func (index aggregateObservationIndex) projection(
	contract aggregate.ProjectionContract,
) (aggregateProjectionObservation, error) {
	address := contract.DocumentCodecKey()
	unsupportedAlternate, err := index.unsupportedAlternateConfig(contract)
	if err != nil {
		return aggregateProjectionObservation{}, err
	}
	if evidence, present := index.evidence[address]; present {
		if state, covered := evidence.Snapshot().State(contract); covered {
			return aggregateProjectionObservation{
				state:                      state,
				observed:                   true,
				unsupportedAlternateConfig: unsupportedAlternate,
			}, nil
		}
		return aggregateProjectionObservation{}, fmt.Errorf("successful evidence does not cover locked projection")
	}
	if failure, present := index.failures[address]; present {
		covered := false
		for _, selected := range failure.Selection().Contracts() {
			if selected.Equal(contract) {
				covered = true
				break
			}
		}
		if !covered {
			return aggregateProjectionObservation{}, fmt.Errorf("failed observation does not cover locked projection")
		}
		if failure.ReadUnavailable() {
			return aggregateProjectionObservation{readUnavailable: true}, nil
		}
		reason := failure.Reason()
		if !failure.Location().IsRoot() &&
			failure.Location() != contract.Address().KeyPath() {
			reason = aggregate.CodecFailureEquivalenceUndefined
		}
		return aggregateProjectionObservation{
			failureReason:              reason,
			unsupportedAlternateConfig: unsupportedAlternate,
		}, nil
	}
	return aggregateProjectionObservation{}, fmt.Errorf("fresh aggregate observation is required")
}

func (index aggregateObservationIndex) unsupportedAlternateConfig(
	contract aggregate.ProjectionContract,
) (bool, error) {
	expected, admitted, err := aggregate.OperationPreconditionsForContract(contract)
	if err != nil {
		return false, err
	}
	if !admitted {
		return false, fmt.Errorf("aggregate codec %q has no precondition profile", contract.CodecContractID())
	}
	observed := index.preconditions[contract.DocumentCodecKey()]
	if len(observed) != len(expected) {
		return false, fmt.Errorf("aggregate precondition evidence is incomplete")
	}
	for _, precondition := range expected {
		satisfied, present := observed[precondition]
		if !present {
			return false, fmt.Errorf("aggregate precondition evidence is incomplete")
		}
		if precondition.Kind() == aggregate.OperationPreconditionDocumentAbsent && !satisfied {
			return true, nil
		}
	}
	return false, nil
}
