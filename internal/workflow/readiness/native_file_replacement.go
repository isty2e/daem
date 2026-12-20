package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func assessNativeFileReplacement(ctx context.Context, input Input, before durable.Snapshot, source lockobserve.NativeSourceObservation, selection topologyprojection.FileReplacementSelection) (Assessment, error) {
	desired, whole, err := source.DesiredWholeState()
	if err != nil {
		return Assessment{}, err
	}
	if !whole || source.SourceContract().EntityID() != selection.Declaration() {
		return Assessment{}, fmt.Errorf("replacement requires the selected locked dedicated document")
	}
	if err := requireNativeSourcePermissions([]lockobserve.NativeSourceObservation{source}, input.Native.Documents, before); err != nil {
		return Assessment{}, err
	}
	alias, err := input.Native.wholeFileAlias(desired.Subject(), desired.Destination())
	if err != nil {
		return Assessment{}, err
	}
	for _, row := range before.ManagedAggregates() {
		if id, _, ok := topologyprojection.AgentConfigKeyIdentity(row.Subject()); ok && id == selection.Declaration() {
			return Assessment{}, fmt.Errorf("whole-document replacement cannot change key ownership")
		}
	}
	batch := input.Native.Documents.Evidence()
	claims, err := batch.Ownership(ctx)
	if err != nil {
		return Assessment{}, err
	}
	fragment, err := claims.Document(ctx, alias.Address())
	if err != nil {
		return Assessment{}, err
	}
	subjects := fragment.BeforeSubjects()
	if len(subjects) != 1 || subjects[0] != desired.Subject() {
		return Assessment{}, fmt.Errorf("replacement requires exclusive recorded ownership of the selected document")
	}
	for _, claim := range fragment.CurrentClaims() {
		if !claim.OwnedBy(input.Native.Owner) || claim.State() != ownership.ClaimActive || !claim.Address().Footprint().Equal(output.WholePathFootprint()) {
			return Assessment{}, fmt.Errorf("selected document overlaps another owned contribution")
		}
	}
	for _, binding := range fragment.CurrentBindings() {
		if !binding.Owner().Equal(input.Native.Owner) || binding.Destination() != desired.Destination() {
			return Assessment{}, fmt.Errorf("selected document has another stored participant")
		}
	}
	var observations ownershipobserve.Result
	if err := collectNativeOwnership(ctx, claims, alias.Address(), output.WholePathFootprint(), &observations); err != nil {
		return Assessment{}, err
	}
	live, err := nativeWholePathEvidence(ctx, desired.Subject(), alias.Address(), batch)
	if err != nil {
		return Assessment{}, err
	}
	supplies, err := input.SourceEpoch.Observations(ctx)
	if err != nil {
		return Assessment{}, err
	}
	expected, err := reconcileprojection.NewManagedPathExpectation(source.Projections()[0])
	if err != nil {
		return Assessment{}, err
	}
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, err
	}
	observed := supplies.ExactSupplies()
	paths, err := reconcileprojection.BuildSelectedFileReplacementDecisions(reconcileprojection.ManagedPathInput{
		Locked: input.Lockfile.Locked, Expectations: []reconcileprojection.ManagedPathExpectation{expected}, SelectedTargets: targets,
		States: before.ManagedPaths(), SupplyObservations: observed, Evidence: []observe.ManagedPathEvidence{live}, Settings: setting.NewControl(input.Native.Owner, observations.ControlFacts),
	}, selection)
	if err != nil {
		return Assessment{}, err
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context, ManagedPaths: paths})
	if err != nil {
		return Assessment{}, err
	}
	carriers, err := input.PersistenceEpoch.CarrierClaims()
	if err != nil {
		return Assessment{}, err
	}
	return Assessment{
		StatePath: input.Paths.StatefilePath, CurrentState: before, GlobalCarrierClaims: carriers,
		Reconciliation: result, ManagedPathEvidence: []observe.ManagedPathEvidence{live}, Owner: input.Native.Owner, OwnerReference: input.Native.OwnerReference, Ownership: observations.Observations, SelectedTargets: targets, NativeSources: []lockobserve.NativeSourceObservation{source}, ApprovalRegistry: ownershipobserve.ForApproval(input.Native.Registry),
	}.finishReplacement(ctx, input.Native, normalizedPathSources(input.Lockfile.Locked, input.SourceEpoch, observed))
}
