package claimoperation

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/target"
)

// ForEffects binds ordinary global registrations to the assessed changes.
// Project effects still require interference checks at admission, but never
// create registry entries. Native documents have their own joint transition.
func ForEffects(
	paths []effectpreparation.ManagedPathEffect,
	aggregates []effectpreparation.AggregateEffect,
	owner stateauthority.Authority,
	checks observe.ClaimChecks,
	operationID string,
) (State, error) {
	var state claimState
	bind := func(unit observe.ControlUnit, kind ownershipmutation.TransitionKind) error {
		check, ok := checks.CheckFor(unit)
		if !ok {
			return fmt.Errorf("missing ownership check for %q", unit.Destination())
		}
		if err := state.bind(unit.Destination(), kind, check, owner, operationID); err != nil {
			return fmt.Errorf("%s ownership at %q: %w", kind, unit.Destination(), err)
		}
		return nil
	}
	for _, effect := range paths {
		previous, recorded := effect.PreviousState()
		moving := recorded && (previous.Scope() != effect.Scope() || previous.Destination() != effect.Destination())
		if moving && previous.Scope() == target.ScopeGlobal {
			if err := bind(observe.PathUnit(previous.Destination()), ownershipmutation.TransitionRelease); err != nil {
				return State{}, err
			}
		}
		if effect.Scope() == target.ScopeGlobal {
			kind := registrationChange(recorded && !moving, effect.DropsManagedState())
			if err := bind(observe.PathUnit(effect.Destination()), kind); err != nil {
				return State{}, err
			}
		}
	}
	for _, effect := range aggregates {
		document := effect.DocumentAddress()
		if document.Scope() != target.ScopeGlobal {
			continue
		}
		for _, projection := range effect.ProjectionEffects() {
			if len(projection.Subjects()) == 0 {
				continue
			}
			unit := observe.DocumentUnit(document, projection.Contract().Address().Footprint())
			kind := registrationChange(len(projection.PreviousStates()) != 0, projection.DropsManagement())
			if err := bind(unit, kind); err != nil {
				return State{}, err
			}
		}
	}
	return State{&state}, nil
}

func registrationChange(recorded, dropping bool) ownershipmutation.TransitionKind {
	switch {
	case dropping:
		return ownershipmutation.TransitionRelease
	case recorded:
		return ownershipmutation.TransitionRetain
	default:
		return ownershipmutation.TransitionAcquire
	}
}

func (state *claimState) bind(destination output.Destination, kind ownershipmutation.TransitionKind, check observe.ClaimCheck, owner stateauthority.Authority, operationID string) error {
	if len(check.Claims.Possible) != 0 {
		return fmt.Errorf("unresolved ownership intersection")
	}
	address, exact := check.Placement.ExactAddress()
	claims := check.Claims.Confirmed
	var transition ownershipmutation.ClaimTransition
	var err error
	switch kind {
	case ownershipmutation.TransitionAcquire:
		if len(claims) != 0 {
			return fmt.Errorf("new global output already has an ownership claim")
		}
		if !exact {
			missing, ok := check.Placement.Provisional()
			if !ok {
				return fmt.Errorf("new global output lacks physical authority")
			}
			intent, err := ownership.NewProvisionalAcquireIntent(destination, check.Placement.Unit(), missing, owner, operationID)
			if err != nil {
				return err
			}
			state.provisional = append(state.provisional, intent)
			return nil
		}
		transition, err = ownershipmutation.NewAcquireTransition(address, owner, operationID)
	case ownershipmutation.TransitionRelease, ownershipmutation.TransitionRetain:
		if !exact || len(claims) != 1 || !claims[0].Address().Equal(address) || !claims[0].OwnedBy(owner) || claims[0].State() != ownership.ClaimActive {
			return fmt.Errorf("existing global output requires its exact active ownership claim")
		}
		if kind == ownershipmutation.TransitionRelease {
			transition, err = ownershipmutation.NewReleaseTransition(claims[0])
		} else {
			transition, err = ownershipmutation.NewRetainTransition(claims[0])
		}
	default:
		return fmt.Errorf("unknown ownership change %q", kind)
	}
	if err != nil {
		return err
	}
	state.transitions = append(state.transitions, transition)
	return nil
}
