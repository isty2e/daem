package recoveryoperation

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
)

func TestSkillCompensationRequiresExactActiveOwnGlobalClaim(t *testing.T) {
	root := t.TempDir()
	exact := func(path string) pathauthority.Exact {
		v, err := pathauthority.NewExact(filepath.Join(root, path), "exact-v1:")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ownerFor := func(name string) stateauthority.Authority {
		owner, err := stateauthority.New(exact(name), filepath.Join(root, name+".toml"))
		if err != nil {
			t.Fatal(err)
		}
		return owner
	}
	local, foreign := ownerFor("selected"), ownerFor("foreign")
	placement := exact("skills/format")
	whole := func(path pathauthority.Exact) ownership.ManagedAddress {
		addr, err := ownership.NewManagedAddress(path, output.WholePathFootprint())
		if err != nil {
			t.Fatal(err)
		}
		return addr
	}
	active := func(path pathauthority.Exact, owner stateauthority.Authority) ownership.Claim {
		claim, err := ownership.NewActiveClaim(whole(path), owner)
		if err != nil {
			t.Fatal(err)
		}
		return claim
	}
	reserved, err := ownership.NewReservedClaim(whole(placement), local, "20261202T000000.000000000Z-apply")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		claims []ownership.Claim
		permit bool
	}{
		{name: "no claim"},
		{name: "foreign active", claims: []ownership.Claim{active(placement, foreign)}},
		{name: "own reservation", claims: []ownership.Claim{reserved}},
		{name: "own ancestor claim", claims: []ownership.Claim{active(exact("skills"), local)}},
		{name: "own exact active", claims: []ownership.Claim{active(placement, local)}, permit: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reg, err := ownership.NewRegistry(test.claims)
			if err != nil {
				t.Fatal(err)
			}
			if err := requireActiveSelectedPathClaim(reg, local.Key(), placement); (err == nil) != test.permit {
				t.Fatalf("require exact active claim = %v, permit = %v", err, test.permit)
			}
		})
	}
}
