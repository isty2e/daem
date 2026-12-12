package carrierclaim

import (
	"os"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

func TestOwnReleaseRequiresOriginalRegistryAndPreservesUnrelatedReferences(t *testing.T) {
	ctx := t.Context()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(dir, "owner")
	first := testGlobalClaim(t, "alpha", "alpha@official", owner)
	second := testGlobalClaim(t, "beta", "beta@official", owner)
	foreign := testGlobalClaim(t, "alpha", "alpha@official", filepath.Join(dir, "foreign"))
	unavailable, err := pathauthority.NewReference(foreign.Owner().StatefileAuthority(), filepath.Join(dir, "lost", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := durablecarrier.NewOwnRelease(first.Owner(), []durablecarrier.ManagedCarrierClaim{second, first})
	if err != nil {
		t.Fatal(err)
	}
	before, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{first, second, foreign})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claims.json")
	image, err := NewRegistryImage(before, []pathauthority.Reference{observedCarrierReference(t, first.Owner().StatefileKey()), unavailable})
	if err != nil {
		t.Fatal(err)
	}
	content, err := MarshalImage(image)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	root, destination, err := rootedpath.CaptureDestinationNoFollow(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	work, err := physicalwork.NewBudget(0)
	if err != nil {
		t.Fatal(err)
	}
	original := observedCarrierReference(t, path).Identity()
	other := observedCarrierReference(t, filepath.Join(dir, "other.json")).Identity()
	if _, err := BindOwnReleaseStore(root, destination, other, work); err == nil {
		t.Fatal("the selected path matched a different recorded registry")
	}
	store, err := BindOwnReleaseStore(root, destination, original, work)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := store.LoadRecorded(ctx)
	if err != nil || release.RequireBefore(recorded) != nil {
		t.Fatal("unrelated owner location prevented an exact selected release", err)
	}
	want, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{foreign})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if next, err := store.ConvergeAfterCommit(ctx, release); err != nil || !next.Equal(want) {
			t.Fatalf("release or retry changed unrelated management: %v", err)
		}
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stillThere, references, err := DecodePersisted(written)
	if err != nil || !stillThere.Equal(want) || len(references) != 1 || !references[0].Equal(unavailable) {
		t.Fatalf("release lost the unrelated recorded location: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConvergeAfterCommit(ctx, release); err == nil {
		t.Fatal("a missing original registry was treated as already settled")
	}
}
