package record

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output/ownership"
)

func TestManagementReleaseRoundTripPreservesOnlyRealBindingProvenance(t *testing.T) {
	fixture := documentClaimsForTest(t)
	current, err := stateauthority.New(fixture.owner.StatefileAuthority(), filepath.Join(t.TempDir(), "relocated.toml"))
	if err != nil {
		t.Fatal(err)
	}
	claim := documentActiveClaim(t, fixture, documentKeyFootprint(t, "selected"))
	scope, err := ownership.NewDocumentScope([]pathauthority.Exact{fixture.exact}, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := captureRecordTestRoot(t, t.TempDir()).Authority()
	if err != nil {
		t.Fatal(err)
	}
	parent, err := root.Provenance()
	if err != nil {
		t.Fatal(err)
	}
	for _, present := range []bool{false, true} {
		name := "without binding"
		if present {
			name = "with binding"
		}
		t.Run(name, func(t *testing.T) {
			binding := ownership.NoDocumentBinding()
			if present {
				binding = membershipBindingValue(t, fixture)
			}
			document, err := ownership.NewOwnDocumentRelease(ownership.OwnDocumentReleaseInput{
				Owner: fixture.owner, Scope: scope, BeforeClaims: []ownership.Claim{claim}, RemovalAddresses: []ownership.ManagedAddress{claim.Address()},
				BindingDestination: fixture.alias.AggregateRoot(), BindingBefore: binding, RetainBinding: present,
			})
			if err != nil {
				t.Fatal(err)
			}
			selected, err := ownership.NewOwnOutputRelease(fixture.owner, nil, []ownership.OwnDocumentRelease{document})
			if err != nil {
				t.Fatal(err)
			}
			release, err := NewManagementRelease(ManagementReleaseInput{
				OperationID: "relocated-manifest-release", Owner: current,
				Storage: StateStorage{Parent: parent},
				Outputs: &ReleaseOutputs{Registry: mustObservedPathAuthority(t, filepath.Join(t.TempDir(), "registry.json")), Selected: selected},
			})
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeManagementRelease(release.Encode())
			if err != nil {
				t.Fatal("the writer's record could not be read:", err)
			}
			outputs, ok := decoded.Outputs()
			if !ok {
				t.Fatal("the decoded release lost its output reduction")
			}
			actual := outputs.Selected.Documents()[0]
			if !actual.BindingBefore().Equal(binding) || !actual.BindingAfter().Equal(binding) ||
				len(actual.RemovedClaims()) != 1 || !actual.RemovedClaims()[0].Equal(claim) {
				t.Fatal("the record changed old claim or binding provenance")
			}
		})
	}
}
