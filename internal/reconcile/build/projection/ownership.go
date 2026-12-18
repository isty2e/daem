package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

type ownershipObservationKey struct {
	destination output.Destination
	footprint   output.Footprint
}

type ownershipChecks struct {
	owner     stateauthority.Authority
	global    map[ownershipObservationKey]observe.OwnershipObservation
	conflicts map[ownershipObservationKey]struct{}
	project   observe.ProjectClaims
}

func newOwnershipChecks(owner stateauthority.Authority, global []observe.OwnershipObservation, project observe.ProjectClaims) (ownershipChecks, error) {
	indexed, conflicts, err := ownershipObservations(global)
	if err != nil {
		return ownershipChecks{}, err
	}
	return ownershipChecks{owner: owner, global: indexed, conflicts: conflicts, project: project}, nil
}

// A lock or placement failure can prevent observation in the first place.
// A deferrable live conflict must never hide an unchecked placement.
func preventsProjectCheck(reason reconcile.ActionReason) bool {
	return reason.IsLockReadinessError() || reason == reconcile.ReasonDestinationConflict || reason == reconcile.ReasonMissingLiveObservation
}

func (checks ownershipChecks) projectBlock(document aggregate.DocumentAddress, footprint output.Footprint) (reconcile.ActionReason, string) {
	claims, observed := checks.project.Competing(document, footprint)
	if !observed || len(claims) != 0 && checks.owner.IsZero() {
		return reconcile.ReasonOwnershipObservationMissing, "project setting requires an ownership check at its physical destination"
	}
	for _, claim := range claims {
		if !claim.OwnedBy(checks.owner) || claim.State() == ownership.ClaimActive {
			return reconcile.ReasonOwnershipConflict, fmt.Sprintf("project setting overlaps a claim by manifest %q", claim.Owner().ManifestPath())
		}
	}
	if len(claims) != 0 {
		return reconcile.ReasonOwnershipReserved, fmt.Sprintf("project setting is reserved by interrupted operation %q", claims[0].OperationID())
	}
	return "", ""
}

func (checks ownershipChecks) projectFileBlock(input reconcile.ManagedPathDecisionInput) (reconcile.ActionReason, string) {
	if !aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		return "", ""
	}
	check := func(destination output.Destination, consumers []target.Target) (reconcile.ActionReason, string) {
		if len(consumers) != 1 {
			return reconcile.ReasonOwnershipObservationMissing, "project configuration file requires one target"
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], target.ScopeProject, destination)
		if err != nil {
			return reconcile.ReasonOwnershipObservationMissing, err.Error()
		}
		return checks.projectBlock(document, output.WholePathFootprint())
	}

	if previous := input.Previous; previous != nil && previous.Scope() == target.ScopeProject {
		reason, detail := check(previous.Destination(), previous.ConsumerTargets())
		if reason != "" || previous.Destination() == input.Destination &&
			(len(input.ConsumerTargets) == 0 || sameManagedPathConsumers(previous.ConsumerTargets(), input.ConsumerTargets)) {
			return reason, detail
		}
	}
	if input.Scope == target.ScopeProject {
		return check(input.Destination, input.ConsumerTargets)
	}
	return "", ""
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
