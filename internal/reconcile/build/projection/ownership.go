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
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type ownershipObservationKey struct {
	destination output.Destination
	footprint   output.Footprint
}

type ownershipChecks struct {
	owner     stateauthority.Authority
	global    map[ownershipObservationKey]observe.OwnershipObservation
	conflicts map[ownershipObservationKey]struct{}
	settings  observe.SettingClaims
}

func newOwnershipChecks(owner stateauthority.Authority, global []observe.OwnershipObservation, settings observe.SettingClaims) (ownershipChecks, error) {
	indexed, conflicts, err := ownershipObservations(global)
	if err != nil {
		return ownershipChecks{}, err
	}
	return ownershipChecks{owner: owner, global: indexed, conflicts: conflicts, settings: settings}, nil
}

// A lock or placement failure can prevent observation in the first place.
// A deferrable live conflict must never hide an unchecked placement.
func preventsProjectCheck(reason reconcile.ActionReason) bool {
	return reason.IsLockReadinessError() || reason == reconcile.ReasonDestinationConflict || reason == reconcile.ReasonMissingLiveObservation
}

// An overlapping unit can explain an inventory request or a blocked change.
// It never grants authority to perform the change.
func (checks ownershipChecks) configurationChange(subject topology.SubjectID, document aggregate.DocumentAddress, unit output.Footprint) (reconcile.ActionReason, string, bool) {
	covered := checks.settings.CoveredRequest(document, unit) == subject
	held := checks.settings.ConversionHeld(subject)
	prior := checks.settings.Configuration(document, unit)
	if !held && !covered && prior.IsZero() {
		return "", "", false
	}
	declaration := subject
	if id, _, key := topologyprojection.AgentConfigKeyIdentity(subject); key {
		declaration, _ = aggregate.AgentConfigDocumentSubject(id, document.Target(), document.Scope())
	} else if !aggregate.IsAgentConfigDocumentSubject(subject) {
		return "", "", false
	}
	different := !prior.IsZero() && prior != declaration
	if !held && !covered && !different {
		return "", "", false
	}

	reason, detail := checks.interference(document, unit, declaration)
	if reason != "" {
		return reason, detail, true
	}
	if different {
		return reconcile.ReasonOwnershipStateConflict, "configuration record belongs to another declaration", true
	}
	if held {
		if checks.settings.History(document, unit).InvalidBaseline {
			reason, detail := invalidMembership()
			return reason, detail, true
		}
		return reconcile.ReasonMissingLiveObservation, "changing ownership mode requires a readable document", true
	}
	return "", "", true
}

func (checks ownershipChecks) projectBlock(document aggregate.DocumentAddress, footprint output.Footprint) (reconcile.ActionReason, string) {
	return checks.interference(document, footprint, topology.SubjectID{})
}

func (checks ownershipChecks) interference(document aggregate.DocumentAddress, footprint output.Footprint, declaration topology.SubjectID) (reconcile.ActionReason, string) {
	claims, observed := checks.settings.Competing(document, footprint)
	if !observed || len(claims) != 0 && checks.owner.IsZero() {
		return reconcile.ReasonOwnershipObservationMissing, "setting requires an ownership check at its physical destination"
	}
	history := checks.settings.History(document, footprint)
	var reservation *ownership.Claim
	for _, claim := range claims {
		other := claim.Address().Footprint()
		if claim.OwnedBy(checks.owner) {
			if other == footprint && history.Registration == observe.ActiveRegistration && claim.State() == ownership.ClaimActive &&
				(declaration.IsZero() || checks.settings.Configuration(document, other) == declaration) {
				continue
			}
			if other != footprint && !declaration.IsZero() && checks.settings.Configuration(document, other) == declaration && !history.BindingConflict {
				continue
			}
			if claim.State() == ownership.ClaimReserved {
				if reservation == nil {
					reservation = &claim
				}
				continue
			}
		}
		return reconcile.ReasonOwnershipConflict, fmt.Sprintf("setting overlaps a claim by manifest %q", claim.Owner().ManifestPath())
	}
	if reservation != nil {
		return reconcile.ReasonOwnershipReserved, fmt.Sprintf("setting is reserved by interrupted operation %q", reservation.OperationID())
	}
	return registrationBlock(history)
}

func registrationBlock(history observe.SettingHistory) (reconcile.ActionReason, string) {
	if history.Registration == observe.ActiveRegistration && history.BindingConflict {
		return reconcile.ReasonOwnershipStateConflict, "registered setting does not match its document binding"
	}
	if history.Registration == observe.MissingRegistration {
		return reconcile.ReasonOwnershipClaimMissing, "managed setting has no active registration"
	}
	return "", ""
}

func invalidMembership() (reconcile.ActionReason, string) {
	return reconcile.ReasonOwnershipStateConflict, "document membership differs from its registered claims or bindings"
}

func (checks ownershipChecks) settingFileBlock(input reconcile.ManagedPathDecisionInput, transition bool) (reconcile.ActionReason, string) {
	if !aggregate.IsAgentConfigDocumentSubject(input.Subject) {
		return "", ""
	}
	check := func(subject topology.SubjectID, scope target.Scope, destination output.Destination, consumers []target.Target) (reconcile.ActionReason, string) {
		if len(consumers) != 1 {
			return reconcile.ReasonOwnershipObservationMissing, "project configuration file requires one target"
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], scope, destination)
		if err != nil {
			return reconcile.ReasonOwnershipObservationMissing, err.Error()
		}
		if reason, detail, handled := checks.configurationChange(subject, document, output.WholePathFootprint()); handled {
			return reason, detail
		}
		history := checks.settings.History(document, output.WholePathFootprint())
		if scope == target.ScopeProject || history.Registration != observe.NoSettingRecord {
			if reason, detail := checks.interference(document, output.WholePathFootprint(), topology.SubjectID{}); reason != "" {
				return reason, detail
			}
		}
		if transition && history.InvalidBaseline {
			return invalidMembership()
		}
		return "", ""
	}

	if previous := input.Previous; previous != nil {
		reason, detail := check(previous.Subject(), previous.Scope(), previous.Destination(), previous.ConsumerTargets())
		if reason != "" || previous.Scope() == input.Scope && previous.Destination() == input.Destination &&
			(len(input.ConsumerTargets) == 0 || sameManagedPathConsumers(previous.ConsumerTargets(), input.ConsumerTargets)) {
			return reason, detail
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
