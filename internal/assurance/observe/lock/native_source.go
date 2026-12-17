package lock

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
)

var ErrNativeSourceStale = errors.New("native source differs from its locked intent")

// NativeSourceStaleError identifies the selected declaration whose source no
// longer matches its locked intent without exposing source details.
type NativeSourceStaleError struct {
	DeclarationID entity.ID
	staleKeys     map[topology.SubjectID]struct{}
}

// AffectsKey reports whether this key failed its own check. A mismatch
// of the source itself invalidates all of its keys.
func (failure NativeSourceStaleError) AffectsKey(subject topology.SubjectID) bool {
	_, stale := failure.staleKeys[subject]
	return failure.staleKeys == nil || stale
}

func (failure NativeSourceStaleError) Error() string { return ErrNativeSourceStale.Error() }
func (failure NativeSourceStaleError) Unwrap() error { return ErrNativeSourceStale }

// NativeSourceObservation retains the locked source and verified projections.
// A working key source proves the required values, not the other source bytes.
type NativeSourceObservation struct {
	source      lock.LockedSubjectContract
	projections []lock.LockedSubjectContract
}

func (observation NativeSourceObservation) Validate() error {
	_, native := observation.source.AgentConfigPlacement()
	if _, supplied := observation.source.ExactSupply(); !supplied || !native {
		return fmt.Errorf("matched native source is required")
	}
	return nil
}

func (observation NativeSourceObservation) SourceContract() lock.LockedSubjectContract {
	return observation.source
}

func (observation NativeSourceObservation) Projections() []lock.LockedSubjectContract {
	return append([]lock.LockedSubjectContract(nil), observation.projections...)
}

// WholeProjection is the single output of a matched whole-file source.
func (observation NativeSourceObservation) WholeProjection() (lock.LockedSubjectContract, bool) {
	placement, present := observation.source.AgentConfigPlacement()
	if !present || placement.Ownership() != agentconfig.OwnershipDocument {
		return lock.LockedSubjectContract{}, false
	}
	return observation.projections[0], true
}

// DesiredWholeState projects matched intent, not observed ownership or freshness.
func (observation NativeSourceObservation) DesiredWholeState() (durable.ManagedPathState, bool, error) {
	if err := observation.Validate(); err != nil {
		return durable.ManagedPathState{}, false, err
	}
	contract, whole := observation.WholeProjection()
	if !whole {
		return durable.ManagedPathState{}, false, nil
	}
	identity, materialized := observation.source.MaterializedFileIdentity()
	if !materialized {
		return durable.ManagedPathState{}, true, fmt.Errorf("whole source requires its exact materialized projection")
	}
	spec, _ := contract.Realization()
	path, present := spec.ManagedPathProjection()
	mode, exact := path.ExactPermissionMode()
	if !present || !exact {
		return durable.ManagedPathState{}, true, fmt.Errorf("whole source requires its exact path and permissions")
	}
	state, err := durable.NewManagedPathState(contract.SubjectID(), path.ConsumerTargets(), path.Scope(), path.Destination(),
		identity.ContentHash(), path.ContentKind(), path.PermissionPolicy(), mode.FileMode())
	return state, true, err
}

// NativeSources verifies every required declaration. Only an explicit
// restriction can omit a selected source; a missing result is still an error.
func (epoch SourceEpoch) NativeSources(ctx context.Context, configs []agentconfig.Config, selection targetselection.Selection) ([]NativeSourceObservation, error) {
	var sources []NativeSourceObservation
	for _, config := range configs {
		if !selection.Includes(config.Target()) || !epoch.scope.includes(config.ID()) {
			continue
		}
		source, err := epoch.NativeSource(ctx, config)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, nil
}

// NativeSource rechecks the retained view for the exact selected declaration.
// Missing selection or a different source/mode is not an empty native fragment.
func (epoch SourceEpoch) NativeSource(ctx context.Context, resource agentconfig.Config) (NativeSourceObservation, error) {
	if ctx == nil {
		return NativeSourceObservation{}, fmt.Errorf("native source observation context is required")
	}
	if err := ctx.Err(); err != nil {
		return NativeSourceObservation{}, err
	}
	if err := resource.Validate(); err != nil {
		return NativeSourceObservation{}, err
	}
	if !epoch.initialized {
		return NativeSourceObservation{}, fmt.Errorf("native source epoch is required")
	}
	placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
		Target: resource.Target(), Scope: resource.Scope(), Path: resource.Path(),
		Ownership: resource.Ownership(), Syntax: resource.Syntax(),
	})
	if err != nil {
		return NativeSourceObservation{}, err
	}
	for _, candidate := range epoch.nativeDocuments {
		if candidate.resource.ID() != resource.ID() {
			continue
		}
		if candidate.resource.Source() != resource.Source() || candidate.placement != placement {
			return NativeSourceObservation{}, fmt.Errorf("native source request differs from the selected declaration")
		}
		matched, err := candidate.matches(ctx, epoch, epoch.scope)
		if err != nil {
			return NativeSourceObservation{}, err
		}
		if !matched {
			return NativeSourceObservation{}, NativeSourceStaleError{DeclarationID: resource.ID()}
		}

		projections := make([]lock.LockedSubjectContract, 0, len(candidate.keys))
		if placement.Ownership() == agentconfig.OwnershipKeys {
			for subject, contract := range candidate.keys {
				if epoch.scope.includesKey(subject) {
					projections = append(projections, contract)
				}
			}
			if epoch.scope.keys != nil && (len(projections) == 0 || len(projections) != len(epoch.scope.keys)) {
				return NativeSourceObservation{}, NativeSourceStaleError{DeclarationID: resource.ID()}
			}
			slices.SortFunc(projections, func(left, right lock.LockedSubjectContract) int {
				return topology.CompareSubjectID(left.SubjectID(), right.SubjectID())
			})
		} else {
			projection, err := lock.NewAgentConfigDocumentSubjectContract(resource.ID(), placement)
			if err != nil {
				return NativeSourceObservation{}, err
			}
			projections = append(projections, projection)
		}
		if err := ctx.Err(); err != nil {
			return NativeSourceObservation{}, err
		}
		return NativeSourceObservation{source: candidate.locked, projections: projections}, nil
	}
	return NativeSourceObservation{}, fmt.Errorf("native declaration has no selected source observation")
}
