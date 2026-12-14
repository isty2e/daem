package authoring

import (
	"fmt"

	"github.com/isty2e/daem/internal/declaration"
	declarationcodec "github.com/isty2e/daem/internal/declaration/codec"
	declarationnormalize "github.com/isty2e/daem/internal/declaration/normalize"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/topology/projection"
)

type policyDeclaration struct {
	content     []byte
	blocks      []declarationcodec.UnmanagedBlock
	environment desired.Environment
}

// The ordinary manifest reader still rejects exclusions. Only the policy
// editor separates those blocks and validates them together with the recipes.
func readPolicyDeclaration(content []byte) (policyDeclaration, error) {
	blocks, err := declarationcodec.ScanUnmanagedBlocks(content)
	if err != nil {
		return policyDeclaration{}, err
	}
	recipes := content
	if len(blocks) != 0 {
		recipes, err = declarationcodec.RewriteUnmanaged(content, blocks, desired.UnmanagedSet{})
		if err != nil {
			return policyDeclaration{}, err
		}
	}
	raw, err := declaration.DecodeManifest(recipes)
	if err != nil {
		return policyDeclaration{}, err
	}
	for _, block := range blocks {
		raw.Unmanaged = append(raw.Unmanaged, block.Rows...)
	}
	env, err := declarationnormalize.Manifest(raw)
	if err != nil {
		return policyDeclaration{}, err
	}
	return policyDeclaration{content: content, blocks: blocks, environment: env}, nil
}

func (before policyDeclaration) exclude(selected desired.UnmanagedSet) (policyDeclaration, error) {
	next, err := desired.NewUnmanagedSet(append(before.environment.Unmanaged().Units(), selected.Units()...))
	if err != nil {
		return policyDeclaration{}, err
	}
	return before.edit(next)
}

// Only selector membership and source keys need evidence outside the
// declaration. Supply key contributions before filtering out exclusions.
type policyEvidence struct {
	membership *lock.LockedSection
	sourceKeys []aggregate.SubjectContribution
}

func (before policyDeclaration) manage(selected desired.UnmanagedSet, evidence policyEvidence) (policyDeclaration, error) {
	env := before.environment
	if evidence.membership != nil {
		children, err := evidence.membership.SkillSetChildren(env.Skills(), env.SkillSets(), env.Unmanaged())
		if err != nil {
			return policyDeclaration{}, err
		}
		env, err = env.WithGeneratedSkills(children)
		if err != nil {
			return policyDeclaration{}, err
		}
	}

	keys, err := evidence.suppliedKeys(env, selected)
	if err != nil {
		return policyDeclaration{}, err
	}
	next, err := env.Unmanaged().Lift(selected, append(env.RecipeUnits(), keys...))
	if err != nil {
		return policyDeclaration{}, err
	}
	return before.edit(next)
}

func (evidence policyEvidence) suppliedKeys(env desired.Environment, selected desired.UnmanagedSet) ([]desired.ManagementUnit, error) {
	if len(evidence.sourceKeys) == 0 {
		return nil, nil
	}
	configs := make(map[entity.ID]agentconfig.Config)
	for _, config := range env.AgentConfigs() {
		if config.Ownership() == agentconfig.OwnershipKeys {
			configs[config.ID()] = config
		}
	}
	keys := make(map[topology.SubjectID]bool, len(evidence.sourceKeys))
	for _, item := range evidence.sourceKeys {
		keys[item.SubjectID()] = true
	}

	var supplied []desired.ManagementUnit
	for _, unit := range selected.Units() {
		config, ok := configs[unit.Resource()]
		if !ok || unit.Key().IsRoot() || config.Scope() != unit.Scope() || config.Target() != unit.Target() {
			continue
		}
		subject, err := projection.AgentConfigKeySubject(config.ID(), config.Target(), config.Scope(), unit.Key())
		if err != nil {
			return nil, err
		}
		if keys[subject] {
			supplied = append(supplied, unit)
		}
	}
	return supplied, nil
}

func (before policyDeclaration) edit(next desired.UnmanagedSet) (policyDeclaration, error) {
	if before.environment.Unmanaged().Equal(next) {
		return before, nil
	}

	// Keep every table that still denotes a subset of the new policy.
	// One selection can appear in both retained and split tables.
	var remove []declarationcodec.UnmanagedBlock
	var kept []desired.ManagementUnit
	for _, block := range before.blocks {
		units, err := declarationnormalize.Unmanaged(block.Rows)
		if err != nil {
			return policyDeclaration{}, err
		}
		if block.Inline || !units.Without(next).Empty() {
			remove = append(remove, block)
		} else {
			kept = append(kept, units.Units()...)
		}
	}
	retained, err := desired.NewUnmanagedSet(kept)
	if err != nil {
		return policyDeclaration{}, err
	}

	content, err := declarationcodec.RewriteUnmanaged(before.content, remove, next.Without(retained))
	if err != nil {
		return policyDeclaration{}, err
	}
	after, err := readPolicyDeclaration(content)
	if err != nil {
		return policyDeclaration{}, err
	}
	if !after.environment.Unmanaged().Equal(next) {
		return policyDeclaration{}, fmt.Errorf("edited declaration does not match the requested exclusions")
	}
	return after, nil
}
