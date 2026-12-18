package ownershiptest

import (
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
	var checks observe.SettingClaims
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
	var checks observe.SettingClaims
	checkEmpty(&checks, document, output.WholePathFootprint())
	return setting.NewControl(stateauthority.Authority{}, checks)
}

type fixtureLocation struct{}

func (fixtureLocation) Exact() (pathauthority.Exact, bool) {
	return pathtest.Exact("/fixture/settings"), true
}

func (fixtureLocation) Provisional() (pathauthority.Provisional, bool) {
	return pathauthority.Provisional{}, false
}

func checkEmpty(checks *observe.SettingClaims, document aggregate.DocumentAddress, footprint output.Footprint) {
	if err := checks.Check(document, footprint, fixtureLocation{}, ownership.EmptyRegistry()); err != nil {
		panic(err)
	}
}
