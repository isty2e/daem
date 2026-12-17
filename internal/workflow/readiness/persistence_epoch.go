package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	carrierclaimstore "github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// PersistenceEpoch binds the canonical state and shared carrier claims observed
// for one readiness decision. The zero value is intentionally not an epoch.
type PersistenceEpoch struct {
	releasing           *ownership.OwnOutputRelease
	currentState        durable.Snapshot
	physicalStateCodec  statefile.PhysicalCodec
	missingState        statefile.MissingState
	globalCarrierClaims durablecarrier.GlobalCarrierClaims
	owner               stateauthority.Authority
	physicalBudget      *physicalwork.Budget
	initialized         bool
}

// RemainingOwnership applies the same projected handoff as Snapshot before
// qualifying native document membership against the registry.
func (epoch PersistenceEpoch) RemainingOwnership(registry ownership.Registry) (ownership.Registry, error) {
	return remainingOwnership(registry, epoch.releasing)
}

// ObserveDocuments qualifies the ordinary writer's comparison view, including
// sibling claims that survive a planned release in the same file.
func (epoch PersistenceEpoch) ObserveDocuments(ctx context.Context, paths daempaths.Paths, scope ownership.DocumentScope) (ownership.DocumentRegistryView, error) {
	registry, err := loadOutputRegistry(ctx, paths)
	if err != nil {
		return ownership.DocumentRegistryView{}, err
	}
	registry, err = epoch.RemainingOwnership(registry)
	if err != nil {
		return ownership.DocumentRegistryView{}, err
	}
	if err := scope.RequireWritable(registry); err != nil {
		return ownership.DocumentRegistryView{}, err
	}
	return registry.Documents(scope)
}

// NewPersistenceEpochWithBudget retains the allocation used by the selected
// state reader; it does not admit removals or replenish that allocation.
func NewPersistenceEpochWithBudget(currentState durable.Snapshot, globalCarrierClaims durablecarrier.GlobalCarrierClaims, budget *physicalwork.Budget) PersistenceEpoch {
	epoch := NewPersistenceEpoch(currentState, globalCarrierClaims)
	epoch.physicalBudget = budget
	return epoch
}

// NewPersistenceEpochWithPhysicalState retains the physical selection from the
// same State read as the canonical facts, without rereading or replenishing work.
func NewPersistenceEpochWithPhysicalState(state statefile.PhysicalState, claims durablecarrier.GlobalCarrierClaims, owner stateauthority.Authority, budget *physicalwork.Budget) PersistenceEpoch {
	epoch := NewPersistenceEpochWithBudget(state.Snapshot(), claims, budget)
	epoch.owner = owner
	epoch.physicalStateCodec = state.Codec()
	epoch.missingState, _ = state.Missing()
	return epoch
}

func (epoch PersistenceEpoch) MissingState() statefile.MissingState { return epoch.missingState }

func (epoch PersistenceEpoch) PhysicalStateCodec(template statefile.PhysicalCodec) (statefile.PhysicalCodec, error) {
	if !epoch.initialized {
		return statefile.PhysicalCodec{}, fmt.Errorf("readiness persistence epoch is not initialized")
	}
	return template.ForObservedState(epoch.physicalStateCodec)
}

func (epoch PersistenceEpoch) Snapshot() (durable.Snapshot, error) {
	state, _, err := epoch.facts()
	return state, err
}

func (epoch PersistenceEpoch) CarrierClaims() (durablecarrier.GlobalCarrierClaims, error) {
	_, claims, err := epoch.facts()
	return claims, err
}

// OwnedGlobalCarrierClaims is the working scope; CarrierClaims keeps the full
// registry for shared effects.
func (epoch PersistenceEpoch) OwnedGlobalCarrierClaims() []durablecarrier.ManagedCarrierClaim {
	return epoch.globalCarrierClaims.ClaimsForOwner(epoch.owner)
}

func (epoch PersistenceEpoch) PhysicalBudget() (*physicalwork.Budget, error) {
	if !epoch.initialized || epoch.physicalBudget == nil {
		return nil, fmt.Errorf("selected persistence epoch requires its original physical allocation")
	}
	return epoch.physicalBudget, epoch.physicalBudget.RequireCapturePending()
}

// NewPersistenceEpoch binds already-loaded canonical persistence facts.
func NewPersistenceEpoch(
	currentState durable.Snapshot,
	globalCarrierClaims durablecarrier.GlobalCarrierClaims,
) PersistenceEpoch {
	return PersistenceEpoch{
		currentState:        currentState,
		physicalStateCodec:  statefile.DefaultPhysicalCodec(),
		globalCarrierClaims: globalCarrierClaims,
		initialized:         true,
	}
}

func loadPersistenceEpoch(
	ctx context.Context,
	paths daempaths.Paths,
) (PersistenceEpoch, error) {
	state, err := statefile.LoadOptionalPhysical(ctx, paths.StatefilePath)
	if err != nil {
		return PersistenceEpoch{}, err
	}
	carrierClaimsStore, err := carrierclaimstore.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return PersistenceEpoch{}, err
	}
	globalCarrierClaims, owner, err := carrierClaimsStore.LoadForSelectedAuthority(
		ctx,
		paths.StatefilePath,
		paths.ManifestPath,
	)
	if err != nil {
		return PersistenceEpoch{}, err
	}
	return NewPersistenceEpochWithPhysicalState(state, globalCarrierClaims, owner, nil), nil
}

func (epoch PersistenceEpoch) facts() (
	durable.Snapshot,
	durablecarrier.GlobalCarrierClaims,
	error,
) {
	if !epoch.initialized {
		return durable.Snapshot{}, durablecarrier.GlobalCarrierClaims{}, fmt.Errorf(
			"readiness persistence epoch is not initialized",
		)
	}
	return epoch.currentState, epoch.globalCarrierClaims, nil
}
