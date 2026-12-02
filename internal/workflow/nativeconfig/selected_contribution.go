package nativeconfig

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	nativehostpath "github.com/isty2e/daem/internal/output/hostpath/native"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
)

// ResolveSelectedContributionRoot selects one directory root. Claude Hook
// settings use installed state (or the historical literal-home selector),
// never a path supplied by a journal or a changed CLAUDE_CONFIG_DIR.
func ResolveSelectedContributionRoot(paths daempaths.Paths, installed durable.Snapshot, reference output.RootReference) (string, error) {
	locations, err := nativehostpath.CaptureLocationsForPaths(paths)
	if err != nil {
		return "", err
	}
	return resolveSelectedContributionRoot(paths, installed, reference, locations)
}

func resolveSelectedContributionRoot(paths daempaths.Paths, installed durable.Snapshot, reference output.RootReference, locations nativehostpath.Locations) (string, error) {
	if err := configuration.AdmitNativeAliasRootReference(reference); err != nil {
		return "", err
	}
	if reference.LocatorPolicy() == "claude-preferences-location-v1" {
		settings, err := InstalledClaudeHookSettings(paths, installed)
		if err != nil {
			return "", err
		}
		if settings.Path() != "" {
			return filepath.Dir(settings.Path()), nil
		}
	}
	location, err := locations.Resolve(reference)
	return location.Path(), err
}

// ObserveSelectedContributionDocuments reads only the selected physical
// documents. Other declared, locked or installed routes participate in
// metadata-only alias discovery regardless of the operator's target filter.
// The caller retains the returned roots through qualification and publication.
func ObserveSelectedContributionDocuments(ctx context.Context, input DocumentObservationInput, addresses []aggregate.DocumentAddress) (*DocumentObservation, error) {
	if ctx == nil || input.PersistenceEpoch == nil || len(addresses) == 0 {
		return nil, fmt.Errorf("selected contribution observation requires context, persistence and document addresses")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}
	candidates, err := selectedContributionAliasCandidates(input, before, addresses)
	if err != nil {
		return nil, err
	}
	paths := input.Paths
	settings, err := InstalledClaudeHookSettings(paths, before)
	if err != nil {
		return nil, err
	}
	paths.ClaudeHookSettings = settings.Path()
	operation := &DocumentObservation{}
	if _, err := observeDocumentAddresses(ctx, paths, input.PersistenceEpoch, slices.Clone(addresses), nil, false, false, operation, candidates); err != nil {
		return nil, errors.Join(err, operation.Close())
	}
	return operation, nil
}

type contributionAliasRoutes uint8

const (
	ordinaryContributionRoute contributionAliasRoutes = 1 << iota
	nativeContributionRoute
)

func selectedContributionAliasCandidates(input DocumentObservationInput, before durable.Snapshot, selected []aggregate.DocumentAddress) (map[aggregate.DocumentAddress]contributionAliasRoutes, error) {
	candidates := make(map[aggregate.DocumentAddress]contributionAliasRoutes)
	add := func(address aggregate.DocumentAddress, route contributionAliasRoutes) {
		if !slices.Contains(selected, address) {
			candidates[address] |= route
		}
	}
	addPlacement := func(consumer target.Target, scope target.Scope, destination output.Destination, route contributionAliasRoutes) error {
		address, err := aggregate.NewDocumentAddress(consumer, scope, destination)
		if err == nil {
			add(address, route)
		}
		return err
	}
	for _, config := range input.Environment.AgentConfigs() {
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax()})
		if err != nil {
			return nil, err
		}
		if err := addPlacement(placement.Target(), placement.Scope(), placement.Destination(), nativeContributionRoute); err != nil {
			return nil, err
		}
	}
	for _, value := range input.Environment.Hooks() {
		for _, consumer := range value.Targets() {
			if place, ok := aggregate.HookPlacementFor(consumer, value.Scope()); ok {
				if err := addPlacement(consumer, value.Scope(), place.AggregateRoot(), ordinaryContributionRoute); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, server := range input.Environment.MCPServers() {
		for _, binding := range server.Bindings() {
			if place, ok := aggregate.ImplementedMCPPlacement(binding.Target(), binding.Scope()); ok {
				if err := addPlacement(binding.Target(), binding.Scope(), place.ConfigPath(), ordinaryContributionRoute); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, contract := range input.Lockfile.Locked.Subjects() {
		if placement, ok := contract.AgentConfigPlacement(); ok {
			if err := addPlacement(placement.Target(), placement.Scope(), placement.Destination(), nativeContributionRoute); err != nil {
				return nil, err
			}
		}
		item, ok, err := contract.ManagedAggregateContribution()
		if err != nil {
			return nil, err
		}
		if ok {
			add(item.Contribution().Address().Document(), selectedContributionRoute(item.Contribution()))
		}
	}
	for _, state := range before.ManagedAggregates() {
		add(state.Contribution().Address().Document(), selectedContributionRoute(state.Contribution()))
	}
	for _, state := range before.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(state.Subject()) {
			continue
		}
		for _, consumer := range state.ConsumerTargets() {
			address, err := aggregate.NewDocumentAddress(consumer, state.Scope(), state.Destination())
			if err != nil {
				return nil, err
			}
			add(address, nativeContributionRoute)
		}
	}
	return candidates, nil
}

func selectedContributionRoute(contribution aggregate.ManagedContribution) contributionAliasRoutes {
	if _, native := aggregate.AgentConfigSyntaxForCodec(contribution.CodecContractID()); native {
		return nativeContributionRoute
	}
	return ordinaryContributionRoute
}
