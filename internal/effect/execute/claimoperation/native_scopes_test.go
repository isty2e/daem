package claimoperation

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

type futureEntry struct{ path pathauthority.Provisional }

func (entry futureEntry) Exact() (pathauthority.Exact, bool) {
	return pathauthority.Exact{}, false
}

func (entry futureEntry) Provisional() (pathauthority.Provisional, bool) {
	return entry.path, true
}

func TestOwnershipExecutionCarriesNativeScopesIntoAcquisition(t *testing.T) {
	root := t.TempDir()
	physical := filepath.Join(root, "Café.json")
	exact := pathtest.DarwinCaseSensitive(physical)
	provisional, err := pathauthority.NewProvisional(physical, exact.Witness(), root, pathtest.DarwinCaseSensitive(root).Witness())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(pathtest.Exact(filepath.Join(root, "state.json")), filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	destination := outputtest.Parse(t, "@pi-agent/settings.json")

	document, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeGlobal, destination)
	if err != nil {
		t.Fatal(err)
	}
	var facts observe.ControlFacts
	for _, scope := range []output.Footprint{
		output.WholePathFootprint(), outputtest.KeyFootprint(t, ""),
		outputtest.KeyFootprint(t, "a/b"), outputtest.KeyFootprint(t, "a", "b"),
		outputtest.KeyFootprint(t, "a~1b"), outputtest.KeyFootprint(t, "line\n\x00key"),
	} {
		future, err := ownership.NewPlacement(futureEntry{provisional}, scope)
		if err != nil {
			t.Fatal(err)
		}
		plan := claimState{}
		if err := plan.bind(destination, ownershipmutation.TransitionAcquire, observe.ClaimCheck{Placement: future}, owner, "operation-1"); err != nil {
			t.Fatal(err)
		}
		if len(plan.provisional) != 1 || len(plan.transitions) != 0 || !plan.provisional[0].Footprint().Equal(scope) {
			t.Fatal("future native scope changed or gained exact claim authority")
		}
		address, err := ownership.NewManagedAddress(exact, scope)
		if err != nil {
			t.Fatal(err)
		}
		unit := observe.DocumentUnit(document, scope)
		if err := facts.AddCheck(unit, observe.ClaimCheck{Placement: address.Placement()}); err != nil {
			t.Fatal(err)
		}
		check, ok := facts.CheckFor(unit)
		if !ok || facts.AddCheck(unit, check) == nil {
			t.Fatal("missing or duplicate claim check admitted")
		}
		plan = claimState{}
		if err := plan.bind(destination, ownershipmutation.TransitionAcquire, check, owner, "operation-1"); err != nil {
			t.Fatal(err)
		}
		if len(plan.transitions) != 1 || len(plan.provisional) != 0 || !plan.transitions[0].Address().Footprint().Equal(scope) {
			t.Fatal("visible acquisition changed native scope or retained provisional authority")
		}
	}

	child, err := ownership.NewManagedAddress(pathtest.DarwinCaseSensitive(filepath.Join(physical, "child")), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(child, owner)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := ownership.NewRegistry([]ownership.Claim{claim})
	if err != nil {
		t.Fatal(err)
	}
	future, err := ownership.NewPlacement(futureEntry{provisional}, output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	hits, err := registry.CompareClaims(future)
	if err != nil || len(hits.Possible) != 1 || len(hits.Confirmed) != 0 {
		t.Fatal("fixture requires an unresolved descendant", err)
	}
	var blocked claimState
	if err := blocked.bind(destination, ownershipmutation.TransitionAcquire, observe.ClaimCheck{Placement: future, Claims: hits}, owner, "operation-1"); err == nil || len(blocked.provisional) != 0 {
		t.Fatal("unresolved intersection became a pending acquisition")
	}
}
