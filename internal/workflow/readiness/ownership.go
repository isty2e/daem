package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

func loadOutputRegistry(ctx context.Context, paths daempaths.Paths) (ownership.Registry, error) {
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		return ownership.Registry{}, fmt.Errorf("open ownership registry: %w", err)
	}
	return store.Load(ctx)
}

func buildOwnershipObservations(
	ctx context.Context,
	paths daempaths.Paths,
	resolver liveDestinationResolver,
	managedPaths []ownershipobserve.ManagedPathInput,
	aggregateProjections []aggregate.ProjectionAddress,
	currentState durable.Snapshot,
	selection targetselection.Selection,
	releasing *ownership.OwnOutputRelease,
) (ownershipobserve.Result, ownership.Registry, error) {
	registry, err := loadOutputRegistry(ctx, paths)
	if err != nil {
		return ownershipobserve.Result{}, ownership.Registry{}, err
	}
	registry, err = remainingOwnership(registry, releasing)
	if err != nil {
		return ownershipobserve.Result{}, ownership.Registry{}, err
	}
	var recorded []aggregate.ProjectionAddress
	for _, state := range currentState.ManagedAggregates() {
		recorded = append(recorded, state.Contribution().Address())
	}
	result, err := ownershipobserve.Build(ownershipobserve.Input{
		Paths:              paths,
		Resolver:           ownershipobserve.DestinationResolver(resolver),
		ManagedPaths:       managedPaths,
		Aggregates:         aggregateProjections,
		StatePaths:         currentState.ManagedPaths(),
		RecordedAggregates: recorded,
		Selection:          selection,
		Registry:           registry,
	})
	if err != nil {
		return ownershipobserve.Result{}, ownership.Registry{}, err
	}
	return result, registry, nil
}

func remainingOwnership(registry ownership.Registry, releasing *ownership.OwnOutputRelease) (ownership.Registry, error) {
	if releasing == nil {
		return registry, nil
	}
	if err := releasing.RequireBefore(registry); err != nil {
		return ownership.Registry{}, err
	}
	after, _, err := releasing.ApplyAfterCommit(registry)
	return after, err
}

type liveDestinationResolver func(output.Destination) (string, error)
