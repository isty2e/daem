package ownership

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/output"
)

func TestOwnOutputReleaseCombinesPathAndScopedDocumentReductions(t *testing.T) {
	root := t.TempDir()
	settings := filepath.Join(root, "settings.json")
	binding := testDocumentBinding(t, root, "owner", ".pi/settings.json", settings)
	owner := binding.Owner()
	selectedKey := documentTestClaim(t, settings, owner, "handoff")
	retainedKey := documentTestClaim(t, settings, owner, "retain")
	retained := testDocumentBinding(t, root, "other", ".pi/settings.json", settings)
	foreign := documentTestClaim(t, settings, retained.Owner(), "other")
	address := mustAddress(t, filepath.Join(root, "instruction.md"), "")
	path, err := NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	document := ownReleaseForTest(t, binding, []Claim{selectedKey, retainedKey}, []ManagedAddress{selectedKey.Address()}, false)
	release, err := NewOwnOutputRelease(owner, []Claim{path}, []OwnDocumentRelease{document})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := NewRegistry([]Claim{path, selectedKey, foreign, retainedKey}, binding, retained)
	if err != nil {
		t.Fatal(err)
	}
	if err := release.RequireBefore(pending); err != nil {
		t.Fatal(err)
	}
	want, err := NewRegistry([]Claim{retainedKey, foreign}, binding, retained)
	if err != nil {
		t.Fatal(err)
	}
	settled, changed, err := release.ApplyAfterCommit(pending)
	if err != nil || !changed || !settled.Equal(want) {
		t.Fatalf("release altered surviving path or document metadata: %v", err)
	}
	if retry, changed, err := release.ApplyAfterCommit(settled); err != nil || changed || !retry.Equal(want) {
		t.Fatalf("release retry did not preserve the successor: %v", err)
	}
}

func TestOwnOutputReleaseBatchesDisjointCandidatesUnderOneProtectionNamespace(t *testing.T) {
	root := t.TempDir()
	namespace := pathtest.DarwinCaseSensitive(root)
	owner := mustAuthority(t, filepath.Join(root, "state.json"), filepath.Join(root, "daem.toml"))
	makeDocument := func(directory, name string) (Claim, OwnDocumentRelease) {
		t.Helper()
		path := pathtest.DarwinCaseSensitive(filepath.Join(root, directory, "caf\u00e9.json"))
		missing, err := pathauthority.NewProvisional(path.Key(), path.Witness(), namespace.Key(), namespace.Witness())
		if err != nil {
			t.Fatal(err)
		}
		scope, err := NewDocumentScope(nil, []pathauthority.Provisional{missing})
		if err != nil {
			t.Fatal(err)
		}
		address, err := NewManagedAddressFromLegacy(path, "/selected")
		if err != nil {
			t.Fatal(err)
		}
		claim, err := NewActiveClaim(address, owner)
		if err != nil {
			t.Fatal(err)
		}
		destination, err := output.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		release, err := NewOwnDocumentRelease(OwnDocumentReleaseInput{
			Owner: owner, Scope: scope, BeforeClaims: []Claim{claim},
			RemovalAddresses: []ManagedAddress{address}, BindingDestination: destination,
		})
		if err != nil {
			t.Fatal(err)
		}
		return claim, release
	}
	first, firstRelease := makeDocument("first", ".pi/first.json")
	second, secondRelease := makeDocument("second", ".pi/second.json")
	_, aliasesFirst := makeDocument("first", ".pi/alias.json")
	address, err := NewManagedAddressFromLegacy(pathtest.DarwinCaseSensitive(filepath.Join(root, "instruction.md")), "")
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}

	release, err := NewOwnOutputRelease(owner, []Claim{ordinary}, []OwnDocumentRelease{firstRelease, secondRelease})
	if err != nil {
		t.Fatal("distinct candidate paths share a protection namespace, not one selected document:", err)
	}
	before, err := NewRegistry([]Claim{ordinary, first, second})
	if err != nil {
		t.Fatal(err)
	}
	after, changed, err := release.ApplyAfterCommit(before)
	if err != nil || !changed || !after.Equal(EmptyRegistry()) {
		t.Fatalf("batch did not settle all three independent claims: changed=%v err=%v", changed, err)
	}
	if _, err := NewOwnOutputRelease(owner, nil, []OwnDocumentRelease{firstRelease, aliasesFirst}); err == nil {
		t.Fatal("two logical destinations for the same provisional file were admitted")
	}
}
