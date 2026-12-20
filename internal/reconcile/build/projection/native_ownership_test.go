package projection

import (
	"path/filepath"
	"testing"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/test/outputtest"
)

func TestOwnershipIndexUsesNativeIdentityAndAncestry(t *testing.T) {
	physical := pathtest.Exact(filepath.Join(t.TempDir(), "settings.json"))
	destination := outputtest.Parse(t, "@pi-agent/settings.json")
	document, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeGlobal, destination)
	if err != nil {
		t.Fatal(err)
	}
	row := func(facts *observe.ControlFacts, scope output.Footprint) error {
		_, err := ownershipobserve.Compare(facts, observe.DocumentUnit(document, scope), projectLocation{exact: physical}, ownership.EmptyRegistry())
		return err
	}
	scopes := []output.Footprint{
		outputtest.KeyFootprint(t, ""), outputtest.KeyFootprint(t, "a/b"),
		outputtest.KeyFootprint(t, "a", "b"), outputtest.KeyFootprint(t, "a~1b"),
		outputtest.KeyFootprint(t, "."), outputtest.KeyFootprint(t, "line\n\x00key"),
	}
	var facts observe.ControlFacts
	for _, scope := range scopes {
		if err := row(&facts, scope); err != nil {
			t.Fatal(err)
		}
	}
	assertPeers := func(scope output.Footprint, count int) {
		t.Helper()
		n := 0
		for _, overlap := range facts.Peers(observe.DocumentUnit(document, scope)) {
			if overlap != ownership.Confirmed {
				t.Fatal("exact peer was uncertain")
			}
			n++
		}
		if n != count {
			t.Fatalf("found %d overlaps, want %d", n, count)
		}
	}
	for _, scope := range scopes {
		assertPeers(scope, 0)
	}
	if err := row(&facts, scopes[1]); err == nil {
		t.Fatal("duplicate native scope was accepted")
	}
	if err := row(&facts, outputtest.KeyFootprint(t, "a/b", "child")); err != nil {
		t.Fatal(err)
	}
	assertPeers(scopes[1], 1)
	assertPeers(scopes[2], 0)
	if err := row(&facts, output.WholePathFootprint()); err != nil {
		t.Fatal(err)
	}
	assertPeers(scopes[0], 1)
}
