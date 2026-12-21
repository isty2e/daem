package invocation

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/protection"
	"github.com/isty2e/daem/internal/effect/protection/namespace"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
)

type invocationQualification struct {
	work      physicalwork.InvocationWorkReservation
	authority mutation.PreparedExclusiveRequests
	registry  ownershipstore.PreparedProtectionStore
	owners    map[stateauthority.Authority]mutation.DirectoryEntryObservationPlan
	documents map[string]invocationDocument
}

type invocationDocument struct {
	bindings []invocationBinding
	layout   rootedpath.PathLayout
}

type invocationBinding struct {
	owner       stateauthority.Authority
	observation mutation.DirectoryEntryObservationPlan
}

func (qualification *invocationQualification) CaptureDocument(ctx context.Context, document ownership.ProtectedDocument, allocation rootedpath.PhysicalTraversalBudget) (*rootedpath.CapturedRoot, rootedpath.Destination, error) {
	budget, supported := allocation.(mutation.PhysicalObservationBudget)
	if !supported {
		return nil, rootedpath.Destination{}, fmt.Errorf("prepared qualification requires complete physical allocation")
	}
	target, present := qualification.documents[document.PathAuthority().Key()]
	if !present || len(target.bindings) != len(document.Bindings()) {
		return nil, rootedpath.Destination{}, fmt.Errorf("protected document was not prepared")
	}
	for index, binding := range document.Bindings() {
		observed, err := target.bindings[index].observation.ObserveBounded(ctx, budget)
		if err != nil {
			return nil, rootedpath.Destination{}, protection.Refusal(protection.DocumentNamespaceUnqualified, err)
		}
		if err := namespace.RequireObservation(observed, document.PathAuthority()); err != nil {
			return nil, rootedpath.Destination{}, err
		}
		owner, err := qualification.owners[binding.Owner()].ObserveBounded(ctx, budget)
		if err != nil {
			return nil, rootedpath.Destination{}, protection.Refusal(protection.ResolutionContextUnqualified, err)
		}
		exact, present := owner.Exact()
		if !present || !exact.Equal(binding.Owner().StatefileAuthority()) {
			return nil, rootedpath.Destination{}, protection.Refusal(protection.ResolutionContextUnqualified, fmt.Errorf("protected document cohort authority changed"))
		}
	}
	return target.layout.CaptureDestinationBounded(physicalwork.MaximumPhysicalPathDepth, budget)
}
