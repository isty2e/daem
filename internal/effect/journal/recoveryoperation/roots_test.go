package recoveryoperation

import (
	"context"
	"errors"
	"testing"

	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	"github.com/isty2e/daem/internal/output"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

func TestRecoveryRootsOwnOnlyTheirIndependentCaptures(t *testing.T) {
	profile, journal, borrowed := rootFixture(t)
	owned, err := profile.OpenRoots(t.Context(), journal)
	if err != nil {
		t.Fatal(err)
	}
	selection := owned.Selection()
	manifest, supplied := selection.Manifest()
	if !supplied || manifest.Root == nil || manifest.Root == borrowed {
		t.Fatal("disk recovery borrowed the containing operation's capture")
	}
	qualified, err := selection.Qualify(t.Context(), profile.Budget)
	if err != nil {
		t.Fatal(err)
	}
	grant, supplied := qualified.Manifest()
	reference, err := journal.ManifestRootReference()
	if err != nil || !supplied || grant.RootReference() != reference || reference.LocatorPolicy() != "selected-project-v1" {
		t.Fatal("recovery did not retain its recorded manifest locator", reference, err)
	}
	if err := owned.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Root.Authority(); err == nil {
		t.Fatal("recovery root remained live after its owner closed")
	}
	if _, err := borrowed.Authority(); err != nil {
		t.Fatal("recovery closed an independently supplied root", err)
	}
	if err := owned.Close(); err != nil {
		t.Fatal("repeated close failed", err)
	}
	closed, closedSupplied := owned.Selection().Manifest()
	absent, absentSupplied := (*OwnedRoots)(nil).Selection().Manifest()
	if closedSupplied || absentSupplied || closed.Root != nil || absent.Root != nil {
		t.Fatal("closed or absent root ownership supplied a selected root")
	}
}

func TestRecoveryRootFailureReturnsNoOwnedPrefix(t *testing.T) {
	profile, journal, _ := rootFixture(t)
	profile.Manifest = "relative-root"
	if owned, err := profile.OpenRoots(t.Context(), journal); err == nil || owned != nil {
		t.Fatal("noncanonical root supplied recovery custody", err)
	}
	profile, journal, _ = rootFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if owned, err := profile.OpenRoots(ctx, journal); !errors.Is(err, context.Canceled) || owned != nil {
		t.Fatal("cancelled root selection exposed an owned prefix", err)
	}
	if owned, err := profile.OpenRoots(nil, journal); err == nil || owned != nil {
		t.Fatal("missing context supplied recovery custody", err)
	}
	if owned, err := profile.OpenRoots(t.Context(), journalrecord.Native{}); err == nil || owned != nil {
		t.Fatal("uninitialized record supplied selected recovery roots", err)
	}
}

func rootFixture(t *testing.T) (Profile, journalrecord.Native, *rootedpath.CapturedRoot) {
	t.Helper()
	fixture := nativeJournalFixture(t)
	manifest, _ := fixture.roots.Manifest()
	pi := namespacetest.LegacyRoot(t, fixture.roots, output.RootPiAgent)
	return Profile{Manifest: manifest.SelectedPath, ManifestPath: fixture.journal.Owner().ManifestPath(), Budget: physicalwork.NewCaptureBudget(nil), ResolveRoot: func(output.RootReference) (string, error) { return pi.SelectedPath, nil }}, fixture.journal, manifest.Root
}
