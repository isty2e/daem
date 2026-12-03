package ownership

import (
	"errors"
	"io/fs"
	"testing"

	outputownership "github.com/isty2e/daem/internal/output/ownership"
)

func TestMissingStateRefusalChoosesPrimaryReason(t *testing.T) {
	t.Parallel()
	protection := &outputownership.ProtectionPendingError{}
	reservation := outputownership.ErrOwnerOutputsReserved

	for _, test := range []struct {
		name        string
		causes      []error
		reason      MissingStateReason
		hasReserved bool
	}{
		{name: "unverified registry", causes: []error{fs.ErrPermission}, reason: MissingStateRegistryUnverified},
		{name: "permission protection", causes: []error{protection}, reason: MissingStateProtectionPending},
		{name: "reserved outputs", causes: []error{reservation}, reason: MissingStateOutputsReserved, hasReserved: true},
		{name: "ambiguous owner", causes: []error{ErrAmbiguousStateOwner}, reason: MissingStateOwnerAmbiguous},
		{name: "settled outputs", causes: []error{ErrMissingStateWithOutputs}, reason: MissingStateOutputsRemain},
		{name: "protection and reservation", causes: []error{protection, reservation}, reason: MissingStateProtectionPending, hasReserved: true},
		{name: "reservation then protection", causes: []error{reservation, protection}, reason: MissingStateProtectionPending, hasReserved: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			refusal := &MissingStateRefusal{cause: errors.Join(test.causes...)}
			if got := refusal.Reason(); got != test.reason {
				t.Fatalf("reason = %v, want %v", got, test.reason)
			}
			if refusal.HasReservedClaims() != test.hasReserved {
				t.Fatalf("reserved claims = %t, want %t", refusal.HasReservedClaims(), test.hasReserved)
			}
			for _, cause := range test.causes {
				if !errors.Is(refusal, cause) {
					t.Fatalf("refusal lost cause %v: %v", cause, refusal)
				}
			}
		})
	}
}
