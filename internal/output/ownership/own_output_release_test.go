package ownership

import (
	"path/filepath"
	"testing"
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
