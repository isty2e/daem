package ownershiptest

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

// Unclaimed supplies empty-registry observations for pure projection fixtures.
func Unclaimed(evidence ...observe.AggregateEvidence) observe.ProjectClaims {
	var checks observe.ProjectClaims
	for _, item := range evidence {
		if item.Address().Scope() != target.ScopeProject {
			continue
		}
		for _, state := range item.Snapshot().States() {
			checkEmpty(&checks, item.Address(), state.Contract().Address().Footprint())
		}
	}
	return checks
}

// CheckUnclaimed supplies the same physical observation for a failed codec read.
func CheckUnclaimed(checks *observe.ProjectClaims, selected aggregate.Selection) {
	if selected.DocumentAddress().Scope() != target.ScopeProject {
		return
	}
	for _, contract := range selected.Contracts() {
		checkEmpty(checks, selected.DocumentAddress(), contract.Address().Footprint())
	}
}

func UnclaimedFile(selected target.Target, destination output.Destination) observe.ProjectClaims {
	document, err := aggregate.NewDocumentAddress(selected, target.ScopeProject, destination)
	if err != nil {
		panic(err)
	}
	var checks observe.ProjectClaims
	checkEmpty(&checks, document, output.WholePathFootprint())
	return checks
}

type fixtureLocation struct{}

func (fixtureLocation) Exact() (pathauthority.Exact, bool) {
	return pathtest.Exact("/fixture/settings"), true
}

func (fixtureLocation) Provisional() (pathauthority.Provisional, bool) {
	return pathauthority.Provisional{}, false
}

func checkEmpty(checks *observe.ProjectClaims, document aggregate.DocumentAddress, footprint output.Footprint) {
	if err := checks.Check(document, footprint, fixtureLocation{}, ownership.EmptyRegistry(), nil); err != nil {
		panic(err)
	}
}
