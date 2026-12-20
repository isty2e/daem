package nativeconfig

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// QualifyCaptureOwnership checks selected read facts, not a host mutation or
// complete same-document ownership transition. The caller retains the evidence.
// The result identifies an admitted key/recorded-whole narrowing handoff.
func QualifyCaptureOwnership(ctx context.Context, paths daempaths.Paths, input readiness.NativeAssessmentInput, config agentconfig.Config, placement configuration.Placement, selected []output.Footprint) (narrowingHandoff bool, err error) {
	if ctx == nil || input.Documents == nil || len(input.Documents.Evidence().Namespaces()) != 1 {
		return false, fmt.Errorf("capture requires one retained native document")
	}
	scope, err := input.Documents.Evidence().RegistryScope()
	if err != nil {
		return false, err
	}
	if err := scope.RequireProtectionClear(input.Registry.PendingProtections()); err != nil {
		return false, err
	}
	namespace := input.Documents.Evidence().Namespaces()[0].Observation()
	comparison, exact := namespace.Exact()
	binding, bound := input.Registry.DocumentBinding(input.Owner.Key(), placement.Destination())
	if !exact && bound {
		missing, _ := namespace.Provisional()
		if !missing.MatchesMissingExact(binding.PathAuthority()) {
			return false, fmt.Errorf("capture binding differs from missing native document")
		}
		comparison = binding.PathAuthority()
	}

	var expected []output.Footprint
	wholeBefore := false
	before := input.Documents.Evidence().BeforeState()
	for _, row := range before.ManagedPaths() {
		id, present := topologyprojection.EntityID(row.Subject())
		if !present || id != config.ID() || !aggregate.IsAgentConfigDocumentSubject(row.Subject()) {
			continue
		}
		if err := profile.ValidateAgentConfigDocumentOccupancy(row.Subject(), row.ConsumerTargets(), row.Scope(), row.Destination(), row.ContentKind(), row.PermissionPolicy(), row.FileMode()); err != nil {
			return false, err
		}
		if row.Destination() != placement.Destination() || row.Scope() != config.Scope() || row.ConsumerTargets()[0] != config.Target() {
			return false, fmt.Errorf("capture whole history differs from selected placement")
		}
		wholeBefore = true
		expected = append(expected, output.WholePathFootprint())
	}
	for _, row := range before.ManagedAggregates() {
		id, _, present := topologyprojection.AgentConfigKeyIdentity(row.Subject())
		contract := row.Contribution().Contract()
		if !present || id != config.ID() || contract.Address().Document().AggregateRoot() != placement.Destination() {
			continue
		}
		grammar, native := aggregate.AgentConfigSyntaxForCodec(contract.CodecContractID())
		if !native || grammar != string(placement.Grammar()) || contract.Address().Document().Target() != config.Target() || contract.Address().Document().Scope() != config.Scope() {
			return false, fmt.Errorf("capture key history differs from selected profile")
		}
		expected = append(expected, contract.Address().Footprint())
	}
	if len(expected) != 0 && (!bound || comparison.IsZero() || !binding.PathAuthority().Equal(comparison)) {
		return false, fmt.Errorf("capture history requires its current physical binding")
	}

	doc, err := aggregate.NewDocumentAddress(config.Target(), config.Scope(), placement.Destination())
	if err != nil {
		return false, err
	}
	declaration, err := aggregate.AgentConfigDocumentSubject(config.ID(), config.Target(), config.Scope())
	if err != nil {
		return false, err
	}

	// Capture may select keys inside a recorded whole file. Check the
	// requested footprints and the actual registrations that cover them.
	var units []observe.ControlUnit
	for _, footprint := range selected {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := profile.ValidateAgentConfigFootprint(placement, footprint); err != nil {
			return false, err
		}
		units = append(units, observe.DocumentUnit(doc, footprint))
	}
	expected = slices.DeleteFunc(expected, func(footprint output.Footprint) bool {
		return !slices.ContainsFunc(selected, footprint.Overlaps)
	})
	for _, footprint := range expected {
		units = append(units, observe.DocumentUnit(doc, footprint))
	}
	projection, err := input.Documents.Evidence().InspectOwnership(ctx)
	if err != nil {
		return false, err
	}
	observed, err := input.SelectedOwnership(ctx, paths, projection, units)
	if err != nil {
		return false, err
	}
	for _, footprint := range selected {
		check, ok := observed.ControlFacts.CheckFor(observe.DocumentUnit(doc, footprint))
		if !ok || len(check.Claims.Possible) != 0 {
			return false, fmt.Errorf("selected capture cannot rule out overlapping ownership")
		}
		for _, claim := range check.Claims.Confirmed {
			if claim.State() != ownership.ClaimActive || !claim.OwnedBy(input.Owner) || !claim.Address().PathAuthority().Equal(comparison) || !slices.Contains(expected, claim.Address().Footprint()) {
				return false, fmt.Errorf("selected capture overlaps reserved, foreign or unrelated ownership")
			}
		}
	}

	control := setting.NewControl(input.Owner, observed.ControlFacts)
	for _, footprint := range expected {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !observed.ControlFacts.History(doc, footprint).Registered() {
			return false, fmt.Errorf("%w: capture history differs from its selected active claims", ownership.ErrClaimMissing)
		}
		if finding := control.Inspect(declaration, doc, footprint); finding.Reason != "" {
			return false, fmt.Errorf("cannot capture managed setting: %s", finding.Detail)
		}
	}
	return wholeBefore && config.Ownership() == agentconfig.OwnershipKeys, nil
}
