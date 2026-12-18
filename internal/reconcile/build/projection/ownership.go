package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type ownershipObservationKey struct {
	destination output.Destination
	footprint   output.Footprint
}

type ownershipChecks struct {
	owner     stateauthority.Authority
	global    map[ownershipObservationKey]observe.OwnershipObservation
	conflicts map[ownershipObservationKey]struct{}
	control   setting.Control
}

func newOwnershipChecks(owner stateauthority.Authority, global []observe.OwnershipObservation, settings setting.Control) (ownershipChecks, error) {
	indexed, conflicts, err := ownershipObservations(global)
	if err != nil {
		return ownershipChecks{}, err
	}
	return ownershipChecks{owner: owner, global: indexed, conflicts: conflicts, control: settings}, nil
}

func (checks ownershipChecks) settingFileBlock(input reconcile.ManagedPathDecisionInput, transition bool) setting.Finding {
	if !aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		return setting.Finding{}
	}
	check := func(subject topology.SubjectID, scope target.Scope, destination output.Destination, consumers []target.Target) setting.Finding {
		if len(consumers) != 1 {
			return setting.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "project configuration file requires one target"}
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], scope, destination)
		if err != nil {
			return setting.Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: err.Error()}
		}
		return checks.control.Plan(subject, document, output.WholePathFootprint(), transition)
	}

	if previous := input.Previous; previous != nil {
		finding := check(previous.Subject(), previous.Scope(), previous.Destination(), previous.ConsumerTargets())
		if finding.Reason != "" || previous.Scope() == input.Scope && previous.Destination() == input.Destination &&
			(len(input.ConsumerTargets) == 0 || sameManagedPathConsumers(previous.ConsumerTargets(), input.ConsumerTargets)) {
			return finding
		}
	}
	return check(input.Subject, input.Scope, input.Destination, input.ConsumerTargets)
}

func ownershipObservations(
	observations []observe.OwnershipObservation,
) (map[ownershipObservationKey]observe.OwnershipObservation, map[ownershipObservationKey]struct{}, error) {
	indexed := make(map[ownershipObservationKey]observe.OwnershipObservation, len(observations))
	keys := make([]ownershipObservationKey, 0, len(observations))
	conflicts := make(map[ownershipObservationKey]struct{})
	for index, observation := range observations {
		if err := observation.Validate(); err != nil {
			return nil, nil, fmt.Errorf("ownership observation[%d]: %w", index, err)
		}
		key := ownershipObservationKey{
			destination: observation.Destination(), footprint: observation.Footprint(),
		}
		if _, exists := indexed[key]; exists {
			path, _ := observation.Footprint().Key()
			return nil, nil, fmt.Errorf(
				"duplicate ownership observation for %q %s footprint %q",
				observation.Destination(),
				observation.Footprint().Kind(),
				path.String(),
			)
		}
		for _, previousKey := range keys {
			previous := indexed[previousKey]
			if previous.Overlaps(observation) {
				conflicts[previousKey] = struct{}{}
				conflicts[key] = struct{}{}
			}
		}
		indexed[key] = observation
		keys = append(keys, key)
	}
	return indexed, conflicts, nil
}
