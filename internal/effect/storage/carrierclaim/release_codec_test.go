package carrierclaim

import (
	"bytes"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
)

func TestReleaseClaimsV28KeepsRecordedBytesAndFacts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("frozen POSIX path witness fixture")
	}
	owner, release := releaseV28Fixture(t)
	fixture, err := os.ReadFile("testdata/release-claims-v28.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded bytes.Buffer
	if err := json.Compact(&recorded, fixture); err != nil {
		t.Fatal(err)
	}

	wire, err := EncodeReleaseClaimsV28(release)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wire, recorded.Bytes()) {
		t.Fatalf("v28 carrier encoding changed:\ngot  %s\nwant %s", wire, recorded.Bytes())
	}

	decoded, err := DecodeReleaseClaimsV28(recorded.Bytes(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(decoded.Claims(), release.Claims(), durablecarrier.ManagedCarrierClaim.ExactEqual) {
		t.Fatal("v28 carrier decoding changed the selected claim facts")
	}
}

func releaseV28Fixture(t *testing.T) (stateauthority.Authority, durablecarrier.OwnRelease) {
	t.Helper()
	owner, err := stateauthority.New(pathtest.Exact("/fixture/.daem/state.json"), "/fixture/daem.toml")
	if err != nil {
		t.Fatal(err)
	}
	home, err := pathauthority.NewReference(pathtest.Exact("/other/codex"), "/selected/codex")
	if err != nil {
		t.Fatal(err)
	}
	var claims []durablecarrier.ManagedCarrierClaim
	for _, name := range []string{"legacy", "located"} {
		record := carrierfixture.CodexRecord(t, name)
		identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(record)
		if err != nil || !admitted {
			t.Fatalf("Codex fixture was not admitted: %v", err)
		}
		request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := durablecarrier.NewManagedCarrierClaim(owner, identity, request, durablecarrier.ClaimProvenanceInstalledObserved)
		if err != nil {
			t.Fatal(err)
		}
		if name == "located" {
			claim, err = claim.WithCodexHome(home)
			if err != nil {
				t.Fatal(err)
			}
		}
		claims = append(claims, claim)
	}
	release, err := durablecarrier.NewOwnRelease(owner, claims)
	if err != nil {
		t.Fatal(err)
	}
	return owner, release
}
