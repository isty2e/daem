// Package ownership converts resolved outputs and the shared claim registry into planner observations.
package ownership

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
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
	ReportLocationFailures bool
	UnavailableHome        output.RootRole
	Paths                  daempaths.Paths
	Resolver               DestinationResolver
	ManagedPaths           []ManagedPathInput
	Aggregates             []aggregate.ProjectionAddress
	StatePaths             []durable.ManagedPathState
	RecordedAggregates     []aggregate.ProjectionAddress
	Selection              targetselection.Selection
	Registry               outputownership.Registry
}

// ManagedPathInput is the address-only boundary view required for ownership
// observation. It carries no content, state, or reconciliation policy.
type ManagedPathInput struct {
	Scope           target.Scope
	Destination     output.Destination
	ConsumerTargets []target.Target
}

// RegistryEvidence retains the generation used for comparison. Only the
// approval boundary projects it onto the operation's physical scope.
type RegistryEvidence struct {
	registry outputownership.Registry
}

func ForApproval(registry outputownership.Registry) RegistryEvidence {
	return RegistryEvidence{registry: registry}
}

func (e RegistryEvidence) Documents(scope outputownership.DocumentScope) (outputownership.DocumentRegistryView, error) {
	return e.registry.Documents(scope)
}

// Result separates global ownership evidence from project interference.
type Result struct {
	ApprovalRegistry RegistryEvidence
	Owner            stateauthority.Authority
	OwnerReference   pathauthority.Reference
	Observations     []observe.OwnershipObservation
	ControlFacts     observe.ControlFacts
	resolvedPaths    map[output.Destination]string
}

// ResolvedPath returns only the path used by this assessment’s ownership check.
func (r Result) ResolvedPath(destination output.Destination) (string, error) {
	path, ok := r.resolvedPaths[destination]
	if !ok {
		return "", fmt.Errorf("no ownership location for %q", destination)
	}
	return path, nil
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
	var settings observe.ControlFacts
	required := make(map[aggregate.ProjectionAddress]bool)
	for _, address := range input.RecordedAggregates {
		if address.Document().Scope() == target.ScopeGlobal {
			required[address] = true
		}
	}
	usesUnavailableHome := func(destination output.Destination) bool {
		return input.ReportLocationFailures && input.UnavailableHome != "" && destination.OrdinaryHome() == input.UnavailableHome
	}
	locations := make(map[aggregate.DocumentAddress]mutation.DirectoryEntryAuthorityObservation)
	settings.Entries = make(map[aggregate.DocumentAddress]observe.RoleEntry)
	addProjection := func(address aggregate.ProjectionAddress) error {
		document := address.Document()
		if !input.Selection.Includes(document.Target()) {
			return nil
		}
		if _, checked := settings.CheckFor(observe.DocumentUnit(document, address.Footprint())); checked {
			return nil
		}
		entry, attempted := settings.Entries[document]
		if !attempted {
			if usesUnavailableHome(document.AggregateRoot()) {
				settings.Entries[document] = observe.RoleEntry{}
				return nil
			}
			resolved, err := input.Resolver(document.AggregateRoot())
			if err != nil {
				if input.ReportLocationFailures && errors.Is(err, hostpath.ErrSelectedRoot) {
					settings.Entries[document] = observe.RoleEntry{}
					return nil
				}
				if document.Scope() == target.ScopeGlobal {
					return fmt.Errorf("resolve ownership destination %q: %w", document.AggregateRoot(), err)
				}
				return nil
			}
			location, err := mutation.ObserveDirectoryEntryAuthority(resolved)
			if err != nil {
				if !input.ReportLocationFailures && document.Scope() == target.ScopeGlobal {
					return fmt.Errorf("canonicalize ownership destination %q: %w", document.AggregateRoot(), err)
				}
				if input.ReportLocationFailures {
					settings.Entries[document] = observe.RoleEntry{Path: resolved}
				}
				return nil
			}
			locations[document] = location
			entry = observe.RoleEntry{Path: resolved, Key: location.NamespaceKey()}
			settings.Entries[document] = entry
		}
		if entry.Key == "" {
			return nil
		}
		location := locations[document]
		observed, err := ObserveSetting(&settings, observe.SettingLookup{Owner: owner, Registry: input.Registry, Document: document, Unit: address.Footprint(), Location: location, RegistrationRequired: required[address]})
		if err != nil {
			return err
		}
		if document.Scope() == target.ScopeGlobal {
			byKey[observationKey{document.AggregateRoot(), address.Footprint()}] = observed
		}
		return nil
	}

	resolvedPaths := make(map[output.Destination]string)
	addPath := func(scope target.Scope, destination output.Destination) error {
		if usesUnavailableHome(destination) {
			return nil
		}
		unit := observe.PathUnit(destination)
		if _, checked := settings.CheckFor(unit); checked {
			return nil
		}
		resolved, err := input.Resolver(destination)
		if err != nil {
			return fmt.Errorf("resolve ownership destination %q: %w", destination, err)
		}
		location, err := mutation.ObserveDirectoryEntryAuthority(resolved)
		if err != nil {
			return fmt.Errorf("canonicalize ownership destination %q: %w", destination, err)
		}
		resolvedPaths[destination] = resolved
		check, err := Compare(&settings, unit, location, input.Registry)
		if err != nil {
			return err
		}
		if scope == target.ScopeGlobal {
			observed, err := registrationObservation(destination, check)
			if err != nil {
				return err
			}
			byKey[observationKey{destination, unit.Footprint()}] = observed
		}
		return nil
	}

	for index, address := range input.Aggregates {
		if err := address.Validate(); err != nil {
			return Result{}, fmt.Errorf("aggregate projection[%d]: %w", index, err)
		}
		if err := addProjection(address); err != nil {
			return Result{}, err
		}
	}
	for _, address := range input.RecordedAggregates {
		if err := addProjection(address); err != nil {
			return Result{}, err
		}
	}
	for _, desired := range input.ManagedPaths {
		if !managedPathSelected(desired.ConsumerTargets, input.Selection) {
			continue
		}
		if err := addPath(desired.Scope, desired.Destination); err != nil {
			return Result{}, err
		}
	}
	for _, state := range input.StatePaths {
		if !state.IsHookAsset() && !managedPathSelected(state.ConsumerTargets(), input.Selection) {
			continue
		}
		if err := addPath(state.Scope(), state.Destination()); err != nil {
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
	return Result{ApprovalRegistry: ForApproval(input.Registry), Owner: owner, OwnerReference: statefileAuthority.Reference(), Observations: observations, ControlFacts: settings, resolvedPaths: resolvedPaths}, nil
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
