// Package ownership converts resolved outputs and the shared claim registry into planner observations.
package ownership

import (
	"fmt"
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output"
	outputownership "github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

// DestinationResolver resolves one output destination to its current physical path.
type DestinationResolver func(output.Destination) (string, error)

// Input contains normalized output/state facts and one already-loaded registry snapshot.
type Input struct {
	Paths           daempaths.Paths
	Resolver        DestinationResolver
	ManagedPaths    []ManagedPathInput
	Aggregates      []aggregate.ProjectionAddress
	StatePaths      []durable.ManagedPathState
	StateAggregates []durable.ManagedAggregateState
	Selection       targetselection.Selection
	Registry        outputownership.Registry
}

// ManagedPathInput is the address-only boundary view required for ownership
// observation. It carries no content, state, or reconciliation policy.
type ManagedPathInput struct {
	Scope           target.Scope
	Destination     output.Destination
	ConsumerTargets []target.Target
}

// Result separates global ownership evidence from project interference.
type Result struct {
	Owner          stateauthority.Authority
	OwnerReference pathauthority.Reference
	Observations   []observe.OwnershipObservation
	SettingClaims  observe.SettingClaims
}

// Build resolves selected placements without mutating the registry.
func Build(input Input) (Result, error) {
	if input.Resolver == nil {
		return Result{}, fmt.Errorf("ownership observation destination resolver is required")
	}
	statefileAuthority, err := mutation.ObservePersistedDirectoryEntryAuthority(input.Paths.StatefilePath)
	if err != nil {
		return Result{}, fmt.Errorf("canonicalize state authority: %w", err)
	}
	owner, err := stateauthority.New(statefileAuthority.Exact(), input.Paths.ManifestPath)
	if err != nil {
		return Result{}, fmt.Errorf("construct state authority: %w", err)
	}
	if err := validateRegistryStateAuthority(input.Registry, owner); err != nil {
		return Result{}, err
	}

	byKey := make(map[observationKey]observe.OwnershipObservation)
	var settings observe.SettingClaims
	required := make(map[aggregate.ProjectionAddress]bool)
	for _, state := range input.StateAggregates {
		address := state.Contribution().Address()
		if address.Document().Scope() == target.ScopeGlobal {
			required[address] = true
		}
	}
	addProjection := func(address aggregate.ProjectionAddress) error {
		document := address.Document()
		if !input.Selection.Includes(document.Target()) {
			return nil
		}
		if _, checked := settings.Competing(document, address.Footprint()); checked {
			return nil
		}
		// An unresolved placement has no observation. Keep other subjects inspectable.
		resolved, err := input.Resolver(document.AggregateRoot())
		if err != nil {
			if document.Scope() == target.ScopeGlobal {
				return fmt.Errorf("resolve ownership destination %q: %w", document.AggregateRoot(), err)
			}
			return nil
		}
		location, err := mutation.ObserveDirectoryEntryAuthority(resolved)
		if err != nil {
			if document.Scope() == target.ScopeGlobal {
				return fmt.Errorf("canonicalize ownership destination %q: %w", document.AggregateRoot(), err)
			}
			return nil
		}
		observed, err := ObserveSetting(&settings, observe.SettingLookup{Owner: owner, Registry: input.Registry, Document: document, Unit: address.Footprint(), Location: location, RegistrationRequired: required[address]})
		if err != nil {
			return err
		}
		if document.Scope() == target.ScopeGlobal {
			byKey[observationKey{document.AggregateRoot(), address.Footprint()}] = observed
		}
		return nil
	}

	for _, desired := range input.ManagedPaths {
		if desired.Scope != target.ScopeGlobal || !managedPathSelected(desired.ConsumerTargets, input.Selection) {
			continue
		}
		if err := addObservation(byKey, &settings, input.Resolver, input.Registry, desired.Destination, output.WholePathFootprint()); err != nil {
			return Result{}, err
		}
	}
	for index, address := range input.Aggregates {
		if err := address.Validate(); err != nil {
			return Result{}, fmt.Errorf("aggregate projection[%d]: %w", index, err)
		}
		if err := addProjection(address); err != nil {
			return Result{}, err
		}
	}
	for _, state := range input.StatePaths {
		if state.Scope() != target.ScopeGlobal ||
			!state.IsHookAsset() && !managedPathSelected(state.ConsumerTargets(), input.Selection) {
			continue
		}
		if err := addObservation(
			byKey, &settings,
			input.Resolver,
			input.Registry,
			state.Destination(),
			output.WholePathFootprint(),
		); err != nil {
			return Result{}, err
		}
	}
	for _, state := range input.StateAggregates {
		if err := addProjection(state.Contribution().Address()); err != nil {
			return Result{}, err
		}
	}

	keys := make([]observationKey, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left int, right int) bool {
		if keys[left].destination != keys[right].destination {
			return keys[left].destination.String() < keys[right].destination.String()
		}
		return output.CompareFootprints(keys[left].footprint, keys[right].footprint) < 0
	})
	observations := make([]observe.OwnershipObservation, 0, len(keys))
	for _, key := range keys {
		observations = append(observations, byKey[key])
	}
	return Result{Owner: owner, OwnerReference: statefileAuthority.Reference(), Observations: observations, SettingClaims: settings}, nil
}

func validateRegistryStateAuthority(
	registry outputownership.Registry,
	owner stateauthority.Authority,
) error {
	for index, claim := range registry.Claims() {
		if claim.Owner().ManifestPath() != owner.ManifestPath() {
			continue
		}
		if !claim.Owner().Equal(owner) {
			return fmt.Errorf(
				"ownership registry claim[%d] for selected manifest has state authority %q with semantics %q, want %q with semantics %q",
				index,
				claim.Owner().StatefileKey(),
				claim.Owner().StatefileAuthority().Witness(),
				owner.StatefileKey(),
				owner.StatefileAuthority().Witness(),
			)
		}
	}
	return nil
}

func managedPathSelected(consumers []target.Target, selection targetselection.Selection) bool {
	return slices.ContainsFunc(consumers, selection.Includes)
}

type observationKey struct {
	destination output.Destination
	footprint   output.Footprint
}

func addObservation(
	byKey map[observationKey]observe.OwnershipObservation,
	settings *observe.SettingClaims,
	resolver DestinationResolver,
	registry outputownership.Registry,
	destination output.Destination,
	footprint output.Footprint,
) error {
	key := observationKey{destination: destination, footprint: footprint}
	if _, exists := byKey[key]; exists {
		return nil
	}
	resolved, err := resolver(destination)
	if err != nil {
		return fmt.Errorf("resolve ownership destination %q: %w", destination, err)
	}
	authority, err := mutation.ObserveDirectoryEntryAuthority(resolved)
	if err != nil {
		return fmt.Errorf("canonicalize ownership destination %q: %w", destination, err)
	}
	if err := settings.NoteGlobal(destination, footprint, authority); err != nil {
		return err
	}
	if provisional, ok := authority.Provisional(); ok {
		claimValue := outputownership.NoClaim()
		if claim, present := registry.ProvisionalAncestorConflict(provisional); present {
			claimValue, _ = outputownership.PresentClaim(claim)
		}
		observation, err := observe.NewProvisionalOwnershipObservation(
			destination,
			footprint,
			provisional,
			claimValue,
		)
		if err != nil {
			return fmt.Errorf("construct provisional ownership observation for %q: %w", destination, err)
		}
		byKey[key] = observation
		return nil
	}
	exact, ok := authority.Exact()
	if !ok {
		return fmt.Errorf("canonicalize ownership destination %q: authority observation is empty", destination)
	}
	address, err := outputownership.NewManagedAddress(exact, footprint)
	if err != nil {
		return fmt.Errorf("construct ownership address for %q: %w", destination, err)
	}
	claimValue := outputownership.NoClaim()
	if claim, present := registry.Conflict(address); present {
		claimValue, _ = outputownership.PresentClaim(claim)
	}
	observation, err := observe.NewExactOwnershipObservation(
		destination,
		footprint,
		address,
		claimValue,
	)
	if err != nil {
		return fmt.Errorf("construct exact ownership observation for %q: %w", destination, err)
	}
	byKey[key] = observation
	return nil
}
