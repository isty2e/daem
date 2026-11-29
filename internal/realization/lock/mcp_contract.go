package lock

import (
	"fmt"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/delegate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

type mcpProjectionDependencyPolicy string

const (
	mcpProjectionRejectNonLauncherDependencies mcpProjectionDependencyPolicy = "reject-non-launcher-dependencies"
	mcpProjectionAllowCredentialDependencies   mcpProjectionDependencyPolicy = "allow-credential-dependencies"
)

type mcpProjectionLockSpec struct {
	Placement                aggregate.MCPPlacement
	Label                    string
	LauncherDependencyPolicy mcpProjectionDependencyPolicy
	ReplayExclusions         []ReplayExclusion
	WritePreconditions       []string
	RemovePreconditions      []string
	ProviderRequired         bool
}

// MCPProjectionSubjectInput carries facts already selected by Desired,
// Topology, the target profile, and the aggregate codec boundary.
type MCPProjectionSubjectInput struct {
	Graph                topology.Graph
	EntityID             entity.ID
	PlacementID          aggregate.MCPPlacementID
	CodecContractID      aggregate.CodecContractID
	ServerID             string
	RequestedOnAbsent    desiredmcp.OnAbsent
	LauncherCommand      string
	LauncherArgs         []string
	CanonicalProjection  string
	DelegatePlan         *delegate.DelegatePlan
	CredentialReferences []string
	ProviderContribution *extensiontopology.ContributionReference
}

// MCPPlacementRequiresProviderContribution reports whether one admitted MCP
// placement must be bound to an explicit provider contribution.
func MCPPlacementRequiresProviderContribution(placementID aggregate.MCPPlacementID) (bool, error) {
	spec, ok := mcpProjectionLockSpecFor(placementID)
	if !ok {
		return false, fmt.Errorf("unsupported MCP placement %q", placementID)
	}
	return spec.ProviderRequired, nil
}

// MCPEnvironmentSources returns the stable host environment names required by
// an MCP projection. Values are never part of this locked facet.
func (contract LockedSubjectContract) MCPEnvironmentSources() []string {
	return append([]string(nil), contract.mcpEnvironmentSources...)
}

// MCPProviderContribution returns the exact selected provider contribution
// foreign key when this MCP projection is provider-mediated.
func (contract LockedSubjectContract) MCPProviderContribution() (
	extensiontopology.ContributionReference,
	bool,
) {
	if contract.mcpProviderContribution == nil {
		return extensiontopology.ContributionReference{}, false
	}
	return *contract.mcpProviderContribution, true
}

func optionalMCPProviderContributionEqual(
	left *extensiontopology.ContributionReference,
	right *extensiontopology.ContributionReference,
) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

// NewMCPProjectionSubjectContract constructs one standalone MCP aggregate subject.
func NewMCPProjectionSubjectContract(input MCPProjectionSubjectInput) (LockedSubjectContract, error) {
	if err := input.EntityID.Validate(); err != nil {
		return LockedSubjectContract{}, fmt.Errorf("MCP projection entity: %w", err)
	}
	if input.EntityID.Kind() != entity.KindMCPServer || input.EntityID.Name() != input.ServerID {
		return LockedSubjectContract{}, fmt.Errorf(
			"MCP projection entity %q does not match server %q",
			input.EntityID,
			input.ServerID,
		)
	}
	spec, ok := mcpProjectionLockSpecForCodec(input.PlacementID, input.CodecContractID)
	if !ok {
		return LockedSubjectContract{}, fmt.Errorf("unsupported MCP placement %q", input.PlacementID)
	}
	requestedOnAbsent, err := desiredmcp.ParseOnAbsent(string(input.RequestedOnAbsent))
	if err != nil {
		return LockedSubjectContract{}, err
	}
	if requestedOnAbsent != desiredmcp.OnAbsentRemoveBinding {
		return LockedSubjectContract{}, fmt.Errorf(
			"%s binding %q must use remove-binding absence with managed-binding precondition",
			spec.label(),
			input.ServerID,
		)
	}
	placement, err := spec.placement()
	if err != nil {
		return LockedSubjectContract{}, err
	}
	projectionSubject, err := spec.projectionSubject(input.Graph, placement, input.EntityID)
	if err != nil {
		return LockedSubjectContract{}, err
	}
	if err := spec.validateLauncherDependency(input.Graph, projectionSubject, input.LauncherCommand); err != nil {
		return LockedSubjectContract{}, err
	}
	if err := spec.validateCredentialDependencies(input.Graph, projectionSubject, input.CredentialReferences); err != nil {
		return LockedSubjectContract{}, err
	}
	if err := spec.validateProviderContribution(
		input.Graph,
		projectionSubject,
		input.ProviderContribution,
	); err != nil {
		return LockedSubjectContract{}, err
	}
	if err := validateMCPDelegatePlanCorrelation(
		input.DelegatePlan,
		input.LauncherCommand,
		input.LauncherArgs,
		input.CredentialReferences,
	); err != nil {
		return LockedSubjectContract{}, err
	}
	realization, err := mcpAggregateRealization(
		placement,
		input.ServerID,
		input.CanonicalProjection,
	)
	if err != nil {
		return LockedSubjectContract{}, err
	}
	replay, err := spec.replayCoverage()
	if err != nil {
		return LockedSubjectContract{}, err
	}
	contracts, err := spec.operationContracts(placement)
	if err != nil {
		return LockedSubjectContract{}, err
	}
	return NewLockedSubjectContract(LockedSubjectContractInput{
		EntityID:                input.EntityID,
		SubjectID:               projectionSubject,
		Realization:             &realization,
		DelegatePlan:            input.DelegatePlan,
		MCPEnvironmentSources:   input.CredentialReferences,
		MCPProviderContribution: input.ProviderContribution,
		Ownership:               OwnershipManifest,
		OnAbsent:                OnAbsentRemoveBinding,
		Replay:                  replay,
		OperationContracts:      contracts,
	})
}

func (spec mcpProjectionLockSpec) validateProviderContribution(
	graph topology.Graph,
	projection topology.SubjectID,
	reference *extensiontopology.ContributionReference,
) error {
	if reference == nil {
		if spec.ProviderRequired {
			return fmt.Errorf("%s requires an explicit provider contribution", spec.label())
		}
		return nil
	}
	if !spec.ProviderRequired {
		return fmt.Errorf("%s does not admit a provider contribution", spec.label())
	}
	if err := reference.Validate(); err != nil {
		return fmt.Errorf("%s provider contribution: %w", spec.label(), err)
	}
	if reference.Kind() != "mcp-client" || reference.Key() != "default" {
		return fmt.Errorf(
			"%s provider contribution must be mcp-client/default",
			spec.label(),
		)
	}
	if !graph.Contains(reference.SubjectID()) ||
		!graph.Contains(reference.ProviderSubjectID()) {
		return fmt.Errorf(
			"%s provider contribution %q or provider %q is missing",
			spec.label(),
			reference.SubjectID(),
			reference.ProviderSubjectID(),
		)
	}
	provider, ok := graph.ProviderOf(reference.SubjectID())
	if !ok || provider != reference.ProviderSubjectID() {
		return fmt.Errorf(
			"%s contribution %q is not provided by %q",
			spec.label(),
			reference.SubjectID(),
			reference.ProviderSubjectID(),
		)
	}
	if slices.Contains(graph.BoundTargetsOf(reference.SubjectID()), projection) {
		return nil
	}
	return fmt.Errorf(
		"%s contribution %q is not bound to projection %q",
		spec.label(),
		reference.SubjectID(),
		projection,
	)
}

func validateMCPDelegatePlanCorrelation(
	plan *delegate.DelegatePlan,
	command string,
	args []string,
	credentialReferences []string,
) error {
	if plan == nil {
		return nil
	}
	if err := plan.Validate(); err != nil {
		return fmt.Errorf("MCP delegate plan: %w", err)
	}
	if err := validateStringSet(credentialReferences, "MCP credential reference"); err != nil {
		return err
	}
	planCommand := plan.Command()
	if planCommand.Executable() != command {
		return fmt.Errorf("MCP delegate command %q does not match launcher command %q", planCommand.Executable(), command)
	}
	if !slices.Equal(planCommand.Args(), args) {
		return fmt.Errorf("MCP delegate args do not match launcher args")
	}
	if !slices.Equal(plan.Env().SourceNames(), normalizeStrings(credentialReferences)) {
		return fmt.Errorf("MCP delegate env refs do not match credential references")
	}
	return nil
}

func mcpProjectionLockSpecFor(id aggregate.MCPPlacementID) (mcpProjectionLockSpec, bool) {
	for _, spec := range []mcpProjectionLockSpec{
		claudeProjectMCPProjectionSpec,
		claudeGlobalMCPProjectionSpec,
		antigravityGlobalMCPProjectionSpec,
		openCodeProjectMCPProjectionSpec,
		openCodeGlobalMCPProjectionSpec,
		codexProjectMCPProjectionSpec,
		codexGlobalMCPProjectionSpec,
		piProjectMCPProjectionSpec,
		piGlobalMCPProjectionSpec,
	} {
		if spec.Placement.ID() == id {
			return spec, true
		}
	}
	return mcpProjectionLockSpec{}, false
}

func mcpProjectionLockSpecForCodec(id aggregate.MCPPlacementID, codec aggregate.CodecContractID) (mcpProjectionLockSpec, bool) {
	spec, ok := mcpProjectionLockSpecFor(id)
	if !ok || codec == "" || codec == spec.Placement.CodecContractID() {
		return spec, ok
	}
	selected, ok := aggregate.MCPPlacementForCodec(id, codec)
	if !ok {
		return mcpProjectionLockSpec{}, false
	}
	piContract, ok := profile.PiMCPContractForCodec(codec)
	if !ok {
		return mcpProjectionLockSpec{}, false
	}
	spec.Placement = selected
	spec.ProviderRequired = piContract.RequiresProvider()
	if codec == aggregate.MCPCodecPiSharedStdio {
		spec.Label = "shared Pi MCP"
		spec.WritePreconditions = []string{"ambient-executable", "runtime-env-references", "no-secret-material", "owned-stdio-entry-or-eligible-adoption"}
		spec.RemovePreconditions = []string{"managed_binding_baseline", "shared_config_strict_json"}
		spec.ReplayExclusions = []ReplayExclusion{
			{Component: "Pi MCP reader selection, version and project trust", Reason: ReplayExclusionHostApproval},
			{Component: "launcher executable and runtime environment", Reason: ReplayExclusionRuntimeDependency},
			{Component: "endpoint health and server startup", Reason: ReplayExclusionRuntimeReadiness},
			{Component: "runtime tool inventory", Reason: ReplayExclusionToolInventory},
		}
		return spec, true
	}

	spec.Label = "native Pi MCP"
	spec.WritePreconditions = []string{"ambient-executable", "no-native-install-or-cleanup-step", "native-pi-mcp-host-qualified", "runtime-env-references", "no-secret-material", "no-server-lifecycle-control"}
	spec.RemovePreconditions = []string{
		"managed_binding_baseline",
		"native_config_strict_json",
		"unsupported_managed_fields_absent",
	}
	spec.ReplayExclusions = []ReplayExclusion{
		{Component: "Pi version, builtin/extension selection, and project trust", Reason: ReplayExclusionHostApproval},
		{Component: "launcher executable and runtime environment", Reason: ReplayExclusionRuntimeDependency},
		{Component: "endpoint health and server startup", Reason: ReplayExclusionRuntimeReadiness},
		{Component: "runtime tool inventory", Reason: ReplayExclusionToolInventory},
	}
	return spec, true
}

func (spec mcpProjectionLockSpec) placement() (aggregate.MCPPlacement, error) {
	if err := spec.Placement.Validate(); err != nil {
		return aggregate.MCPPlacement{}, fmt.Errorf("MCP projection lock spec placement: %w", err)
	}
	return spec.Placement, nil
}

func (spec mcpProjectionLockSpec) projectionSubject(
	graph topology.Graph,
	placement aggregate.MCPPlacement,
	id entity.ID,
) (topology.SubjectID, error) {
	subject, err := topologymcp.ProjectionSubject(placement.Target(), placement.Scope(), id.Name())
	if err != nil {
		return topology.SubjectID{}, err
	}
	if !graph.Contains(subject) {
		return topology.SubjectID{}, fmt.Errorf("%s projection subject %q is missing", spec.label(), subject)
	}
	return subject, nil
}

func (spec mcpProjectionLockSpec) replayCoverage() (ReplayCoverage, error) {
	return NewReplayCoverage(ReplayExact, ReplayExact, ReplayNotApplicable, spec.ReplayExclusions)
}

func (spec mcpProjectionLockSpec) operationContracts(placement aggregate.MCPPlacement) ([]OperationContract, error) {
	writeRoute, err := mcpRouteContract(placement, profile.OperationWrite)
	if err != nil {
		return nil, err
	}
	removeRoute, err := mcpRouteContract(placement, profile.OperationRemove)
	if err != nil {
		return nil, err
	}
	observe, err := NewOperationContract(OperationContractInput{
		Operation:       OperationObserve,
		Actuation:       ActuationNoMutation,
		Authority:       AuthorityObserve,
		EffectEnvelope:  EffectEnvelopeNotApplicable,
		Idempotency:     IdempotencyNotApplicable,
		Verification:    VerificationExactProjection,
		TrustActivation: TrustActivationNotRequired,
		Recovery:        OperationRecoveryNotApplicable,
	})
	if err != nil {
		return nil, err
	}
	write, err := NewOperationContract(OperationContractInput{
		Operation:       OperationWriteProjection,
		Actuation:       ActuationDirectProjection,
		Authority:       AuthorityManage,
		Route:           writeRoute,
		Preconditions:   spec.WritePreconditions,
		EffectEnvelope:  EffectEnvelopeComplete,
		Idempotency:     Idempotent,
		Verification:    VerificationExactProjection,
		TrustActivation: TrustActivationNotRequired,
		Recovery:        OperationRecoveryAtomic,
	})
	if err != nil {
		return nil, err
	}
	remove, err := NewOperationContract(OperationContractInput{
		Operation:       OperationRemoveProjection,
		Actuation:       ActuationDirectProjection,
		Authority:       AuthorityRemove,
		Route:           removeRoute,
		Preconditions:   spec.RemovePreconditions,
		EffectEnvelope:  EffectEnvelopeComplete,
		Idempotency:     Idempotent,
		Verification:    VerificationExactProjection,
		TrustActivation: TrustActivationNotRequired,
		Recovery:        OperationRecoveryAtomic,
	})
	if err != nil {
		return nil, err
	}
	return []OperationContract{observe, write, remove}, nil
}

func mcpRouteContract(placement aggregate.MCPPlacement, operation profile.Operation) (RouteContractRef, error) {
	route, ok := profile.Profile(placement.Target()).OperationRoute(entity.KindMCPServer, string(placement.ID()), operation)
	if !ok {
		return RouteContractRef{}, fmt.Errorf("MCP placement %q has no unique %s route", placement.ID(), operation)
	}
	if placement.CodecContractID() == aggregate.MCPCodecPiNativeStdio || placement.CodecContractID() == aggregate.MCPCodecPiSharedStdio {
		return RouteContractRef{RouteID: route.RouteID(), AdapterContractVersion: string(placement.CodecContractID())}, nil
	}
	return RouteContractRef{
		RouteID:                route.RouteID(),
		AdapterContractVersion: route.AdapterContractVersion(),
	}, nil
}

func (spec mcpProjectionLockSpec) label() string {
	if strings.TrimSpace(spec.Label) == "" {
		return "MCP projection"
	}
	return strings.TrimSpace(spec.Label)
}

func (spec mcpProjectionLockSpec) validateLauncherDependency(
	graph topology.Graph,
	projection topology.SubjectID,
	command string,
) error {
	switch spec.LauncherDependencyPolicy {
	case mcpProjectionRejectNonLauncherDependencies, mcpProjectionAllowCredentialDependencies:
	default:
		return fmt.Errorf("%s launcher dependency policy %q is unsupported", spec.label(), spec.LauncherDependencyPolicy)
	}
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("%s launcher command is required", spec.label())
	}
	return validateMCPProjectionCommandDependency(
		spec.label(),
		graph,
		projection,
		command,
		spec.LauncherDependencyPolicy,
	)
}

func (spec mcpProjectionLockSpec) validateCredentialDependencies(
	graph topology.Graph,
	projection topology.SubjectID,
	references []string,
) error {
	if err := validateStringSet(references, "MCP credential reference"); err != nil {
		return err
	}
	references = normalizeStrings(references)
	if spec.LauncherDependencyPolicy != mcpProjectionAllowCredentialDependencies {
		if len(references) != 0 {
			return fmt.Errorf("%s does not admit credential references", spec.label())
		}
		return nil
	}
	expected := make(map[topology.SubjectID]struct{}, len(references))
	for _, reference := range references {
		subject, err := topologymcp.EnvironmentReferenceSubject(reference)
		if err != nil {
			return fmt.Errorf("%s credential reference %q: %w", spec.label(), reference, err)
		}
		expected[subject] = struct{}{}
	}
	actual := make(map[topology.SubjectID]struct{}, len(expected))
	for _, dependency := range graph.DependenciesOf(projection) {
		if dependency.Kind() != topology.SubjectCredentialReference {
			return fmt.Errorf("%s projection %q has unsupported dependency %s", spec.label(), projection, dependency)
		}
		if _, ok := topologymcp.EnvironmentReferenceName(dependency); !ok {
			return fmt.Errorf("%s credential dependency %s is outside the MCP env namespace", spec.label(), dependency)
		}
		actual[dependency] = struct{}{}
	}
	if len(actual) != len(expected) {
		return fmt.Errorf("%s credential dependency count = %d, want %d", spec.label(), len(actual), len(expected))
	}
	for reference := range expected {
		if _, ok := actual[reference]; !ok {
			return fmt.Errorf("%s credential dependency %s is missing", spec.label(), reference)
		}
	}
	return nil
}

func validateMCPProjectionCommandDependency(
	label string,
	graph topology.Graph,
	projection topology.SubjectID,
	command string,
	policy mcpProjectionDependencyPolicy,
) error {
	dependencies := graph.DependenciesOf(projection)
	if len(dependencies) != 0 && policy != mcpProjectionAllowCredentialDependencies {
		return fmt.Errorf("%s projection %q cannot lock credential dependencies", label, projection)
	}
	launchers := graph.LauncherDependenciesOf(projection)
	if len(launchers) != 1 {
		return fmt.Errorf("%s projection %q requires exactly one launcher dependency", label, projection)
	}
	expected, err := topologymcp.ExecutableSubject(command)
	if err != nil {
		return fmt.Errorf("%s launcher command: %w", label, err)
	}
	if launchers[0] != expected {
		return fmt.Errorf("%s launcher %s, want %s", label, launchers[0], expected)
	}
	return nil
}

func mustProfileMCPPlacement(selectedTarget target.Target, id aggregate.MCPPlacementID) aggregate.MCPPlacement {
	placement, ok := profile.Profile(selectedTarget).MCPPlacement(id)
	if !ok {
		panic(fmt.Sprintf("target profile %q is missing MCP placement %q", selectedTarget, id))
	}
	return placement
}

func mcpAggregateRealization(
	placement aggregate.MCPPlacement,
	serverID string,
	canonicalProjection string,
) (realization.RealizationSpec, error) {
	contribution, err := placement.Contribution(serverID, canonicalProjection)
	if err != nil {
		return realization.RealizationSpec{}, err
	}
	return realization.NewManagedAggregateContribution(contribution)
}
