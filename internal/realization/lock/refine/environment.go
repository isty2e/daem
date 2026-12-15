package refine

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

// ManagedMCPSubjects selects providers only from extensions that remain
// managed. Provider eligibility does not depend on having a previous lock.
func ManagedMCPSubjects(environment desired.Environment, encoder MCPContributionEncoder) ([]lock.LockedSubjectContract, error) {
	servers, err := environment.ManagedMCPServers()
	if err != nil {
		return nil, err
	}
	return MCPSubjects(servers, environment.ManagedExtensions(), encoder)
}

// ExpectedManagedPaths refines manifest-derived path intent for lock-readiness comparison.
func ExpectedManagedPaths(
	environment desired.Environment,
	locked lock.LockedSection,
) ([]lock.LockedSubjectContract, error) {
	if err := environment.Validate(); err != nil {
		return nil, fmt.Errorf("desired environment: %w", err)
	}
	contracts := make([]lock.LockedSubjectContract, 0)
	for _, config := range environment.AgentConfigs() {
		if config.Ownership() != agentconfig.OwnershipDocument || environment.Unmanaged().ExcludesResource(config.ID(), config.Scope(), config.Target()) {
			continue
		}
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax()})
		if err != nil {
			return nil, err
		}
		contract, err := lock.NewAgentConfigDocumentSubjectContract(config.ID(), placement)
		if err != nil {
			return nil, err
		}
		contracts = append(contracts, contract)
	}
	skills, err := environment.ManagedSkills()
	if err != nil {
		return nil, err
	}
	for _, value := range skills {
		projections, err := SkillPathProjections(value)
		if err != nil {
			return nil, err
		}
		contracts = append(contracts, projections...)
	}
	instructionResources, err := environment.ManagedInstructions()
	if err != nil {
		return nil, err
	}
	for _, value := range instructionResources {
		projections, err := InstructionsPathProjections(value)
		if err != nil {
			return nil, err
		}
		contracts = append(contracts, projections...)
	}
	hooks, err := environment.ManagedHooks()
	if err != nil {
		return nil, err
	}
	assets := environment.ManagedHookAssets()
	hookTopology, err := topologyhook.Lower(assets, hooks)
	if err != nil {
		return nil, err
	}
	hookAssetProjections, err := ExpectedHookAssetPaths(assets, hookTopology, locked)
	if err != nil {
		return nil, err
	}
	contracts = append(contracts, hookAssetProjections...)
	return contracts, nil
}

// ValidateManagedPathIntent checks path placements that need no resolved Supply fact.
func ValidateManagedPathIntent(environment desired.Environment) error {
	if err := environment.Validate(); err != nil {
		return fmt.Errorf("desired environment: %w", err)
	}
	for _, value := range environment.Skills() {
		if _, err := SkillPathProjections(value); err != nil {
			return err
		}
	}
	for _, value := range environment.Instructions() {
		if _, err := InstructionsPathProjections(value); err != nil {
			return err
		}
	}
	_, err := topologyhook.Lower(environment.HookAssets(), environment.Hooks())
	return err
}
