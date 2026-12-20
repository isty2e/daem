package ownershiptest

import (
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
)

// Unclaimed supplies empty-registry observations for pure projection fixtures.
func Unclaimed(evidence ...observe.AggregateEvidence) setting.Control {
	return ProjectSettings(evidence, nil)
}

func ProjectSettings(evidence []observe.AggregateEvidence, failures []observe.AggregateObservationFailure) setting.Control {
	var checks observe.ControlFacts
	for _, item := range evidence {
		if item.Address().Scope() != target.ScopeProject {
			continue
		}
		for _, state := range item.Snapshot().States() {
			checkEmpty(&checks, item.Address(), state.Contract().Address().Footprint())
		}
	}
	for _, failure := range failures {
		selected := failure.Selection()
		if selected.DocumentAddress().Scope() != target.ScopeProject {
			continue
		}
		for _, contract := range selected.Contracts() {
			checkEmpty(&checks, selected.DocumentAddress(), contract.Address().Footprint())
		}
	}
	return setting.NewControl(stateauthority.Authority{}, checks)
}

func UnclaimedFile(selected target.Target, destination output.Destination) setting.Control {
	document, err := aggregate.NewDocumentAddress(selected, target.ScopeProject, destination)
	if err != nil {
		panic(err)
	}
	var checks observe.ControlFacts
	checkEmpty(&checks, document, output.WholePathFootprint())
	return setting.NewControl(stateauthority.Authority{}, checks)
}

type fixtureLocation struct{ path pathauthority.Exact }

func (l fixtureLocation) Exact() (pathauthority.Exact, bool) {
	return l.path, true
}

func (fixtureLocation) Provisional() (pathauthority.Provisional, bool) {
	return pathauthority.Provisional{}, false
}

func checkEmpty(checks *observe.ControlFacts, document aggregate.DocumentAddress, footprint output.Footprint) {
	unit := observe.DocumentUnit(document, footprint)
	if _, ok := checks.CheckFor(unit); !ok {
		addCheck(checks, unit, pathtest.Exact(filepath.Join("/fixture", document.AggregateRoot().RelativePath())), ownership.EmptyRegistry())
	}
}

func addCheck(checks *observe.ControlFacts, unit observe.ControlUnit, exact pathauthority.Exact, registry ownership.Registry) {
	placement, err := ownership.NewPlacement(fixtureLocation{exact}, unit.Footprint())
	if err != nil {
		panic(err)
	}
	claims, err := registry.CompareClaims(placement)
	if err != nil {
		panic(err)
	}
	if err := checks.AddCheck(unit, observe.ClaimCheck{Placement: placement, Claims: claims}); err != nil {
		panic(err)
	}
}

// Paths supplies explicit checked-empty project locations alongside any
// global observations specified by the fixture.
func Paths(owner stateauthority.Authority, global []observe.OwnershipObservation, entries ...observe.ManagedPathEvidence) setting.Control {
	var checks observe.ControlFacts
	for _, entry := range entries {
		dest := entry.Destination()
		unit := observe.PathUnit(dest)
		if _, ok := checks.CheckFor(unit); !ok && dest.RootRole() == output.RootProject {
			addCheck(&checks, unit, pathtest.Exact(filepath.Join("/fixture", dest.RelativePath())), ownership.EmptyRegistry())
		}
	}
	for _, observation := range global {
		address, ok := observation.ExactAddress()
		if !ok {
			panic("expected an exact fixture address")
		}
		registry := ownership.EmptyRegistry()
		if claim, present := observation.Claim().Get(); present {
			var err error
			registry, err = ownership.NewRegistry([]ownership.Claim{claim})
			if err != nil {
				panic(err)
			}
		}
		addCheck(&checks, observe.PathUnit(observation.Destination()), address.PathAuthority(), registry)
		checks.BlockPlacement(observation.Destination(), observation.PlacementFailure())
	}
	return setting.NewControl(owner, checks)
}

func UnclaimedPaths(entries ...observe.ManagedPathEvidence) setting.Control {
	return Paths(stateauthority.Authority{}, nil, entries...)
}
