package nativefragment

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	desiredagentconfig "github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// AgentConfigKeyContributions refines loaded source data, not source locators or
// host observations. Limits belong to the calling operation's admission policy.
func AgentConfigKeyContributions(ctx context.Context, config desiredagentconfig.Config, content []byte, limits configdocument.Limits) ([]aggregate.SubjectContribution, error) {
	return ManagedAgentConfigKeyContributions(ctx, config, content, limits, desired.UnmanagedSet{})
}

// ManagedAgentConfigKeyContributions applies exclusions to validated atomic paths,
// leaving the full recipe available for later reactivation.
func ManagedAgentConfigKeyContributions(ctx context.Context, config desiredagentconfig.Config, content []byte, limits configdocument.Limits, policy desired.UnmanagedSet) ([]aggregate.SubjectContribution, error) {
	if ctx == nil {
		return nil, fmt.Errorf("configuration refinement context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if config.Ownership() != desiredagentconfig.OwnershipKeys {
		return nil, fmt.Errorf("native key refinement requires key ownership")
	}
	placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
		Target: config.Target(), Scope: config.Scope(), Path: config.Path(),
		Ownership: config.Ownership(), Syntax: config.Syntax(),
	})
	if err != nil {
		return nil, err
	}
	syntax, err := configdocument.ParseSyntax(string(placement.Grammar()))
	if err != nil {
		return nil, err
	}
	document, err := configdocument.Parse(ctx, content, syntax, limits)
	if err != nil {
		return nil, err
	}
	leaves, err := document.Leaves(ctx, limits.MaximumBytes)
	if err != nil {
		return nil, err
	}

	contributions := make([]aggregate.SubjectContribution, 0, len(leaves))
	for _, leaf := range leaves {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		footprint, err := output.NewKeyFootprint(leaf.Path)
		if err != nil {
			return nil, err
		}
		contract, err := profile.AgentConfigProjectionContract(placement, footprint)
		if err != nil {
			return nil, err
		}
		if policy.ExcludesKey(config.ID(), config.Scope(), config.Target(), leaf.Path) {
			continue
		}
		subject, err := topologyprojection.AgentConfigKeySubject(config.ID(), config.Target(), config.Scope(), leaf.Path)
		if err != nil {
			return nil, err
		}
		canonical, err := leaf.Value.CanonicalContext(ctx, limits)
		if err != nil {
			return nil, err
		}
		contribution, err := aggregate.NewManagedContribution(contract, canonical)
		if err != nil {
			return nil, err
		}
		item, err := aggregate.NewSubjectContribution(subject, contribution)
		if err != nil {
			return nil, err
		}
		contributions = append(contributions, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return contributions, nil
}
