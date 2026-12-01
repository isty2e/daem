package carrierclaim

import (
	"encoding/json"
	"path/filepath"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
)

func TestCodexHomeDoesNotAttachLegacyClaimsOnRegistryRewrite(t *testing.T) {
	root := t.TempDir()
	makeClaim := func(name string) (durablecarrier.ManagedCarrierClaim, pathauthority.Reference) {
		t.Helper()
		record := carrierfixture.CodexRecord(t, name)
		identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(record)
		if err != nil || !admitted {
			t.Fatalf("Codex fixture was not admitted: %v", err)
		}
		request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
		if err != nil {
			t.Fatal(err)
		}
		statefile := filepath.Join(root, name, "state.json")
		owner, err := stateauthority.New(pathtest.Exact(statefile), filepath.Join(root, name, "daem.toml"))
		if err != nil {
			t.Fatal(err)
		}
		reference, err := pathauthority.NewReference(owner.StatefileAuthority(), statefile)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := durablecarrier.NewManagedCarrierClaim(owner, identity, request, durablecarrier.ClaimProvenanceInstalledObserved)
		if err != nil {
			t.Fatal(err)
		}
		return claim, reference
	}
	legacy, legacyOwner := makeClaim("older")
	newClaim, newOwner := makeClaim("newer")
	homePath := filepath.Join(root, "selected-home")
	home, err := pathauthority.NewReference(pathtest.Exact(homePath), homePath)
	if err != nil {
		t.Fatal(err)
	}
	located, err := newClaim.WithCodexHome(home)
	if err != nil {
		t.Fatal(err)
	}
	if located.SameAcquisition(newClaim) {
		t.Fatal("located and unlocated claims compared equal for acquisition")
	}
	if _, err := testGlobalClaim(t, "claude", "claude@official", root).WithCodexHome(home); err == nil {
		t.Fatal("attached a Codex home to a different host's claim")
	}

	old, err := durablecarrier.NewGlobalCarrierClaims([]durablecarrier.ManagedCarrierClaim{legacy})
	if err != nil {
		t.Fatal(err)
	}
	oldFile, err := Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := DecodePersisted(oldFile)
	if err != nil || !decoded.Equal(old) {
		t.Fatalf("legacy registry could not be read: %v", err)
	}
	mixed, changed, err := decoded.WithClaim(located)
	if err != nil || !changed {
		t.Fatalf("could not add a located claim for another owner: %v", err)
	}
	plain, err := Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	image, err := NewRegistryImage(mixed, []pathauthority.Reference{legacyOwner, newOwner})
	if err != nil {
		t.Fatal(err)
	}
	withOwners, err := MarshalImage(image)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		content    []byte
		ownerCount int
		version    string
		older      string
	}{
		{"default", plain, 0, "4", "2"},
		{"owner-located", withOwners, 2, "5", "3"},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry, refs, err := DecodePersisted(test.content)
			if err != nil || !registry.Equal(mixed) || len(refs) != test.ownerCount {
				t.Fatalf("rewrite lost bound or legacy facts, or conflated owner and home locators: %v", err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(test.content, &fields); err != nil {
				t.Fatal(err)
			}
			if string(fields["version"]) != test.version {
				t.Fatalf("version=%s want %s", fields["version"], test.version)
			}
			fields["version"] = json.RawMessage(test.older)
			downgrade, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := DecodePersisted(downgrade); err == nil {
				t.Fatal("older carrier envelope admitted a Codex home")
			}
		})
	}
}
