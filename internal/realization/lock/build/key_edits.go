package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ContractKeyLock removes only the selected atomic projections. The source
// remains a discovery input even when its last active key is excluded.
func ContractKeyLock(before desired.Environment, prior lock.File, exclude desired.UnmanagedSet) (lock.File, error) {
	if err := matchKeyRecipes(before, prior, exclude); err != nil {
		return lock.File{}, err
	}
	policy, err := desired.NewUnmanagedSet(append(before.Unmanaged().Units(), exclude.Units()...))
	if err != nil {
		return lock.File{}, err
	}

	rows := slices.DeleteFunc(prior.Locked.Subjects(), func(row lock.LockedSubjectContract) bool {
		id, key, ok := topologyprojection.AgentConfigKeyIdentity(row.SubjectID())
		if !ok {
			return false
		}
		resource, _ := prior.Locked.ExactSupplySubject(id)
		placement, _ := resource.AgentConfigPlacement()
		return exclude.ExcludesExactKey(id, placement.Scope(), placement.Target(), key)
	})
	return withKeyEdits(prior.Locked, rows, policy)
}

// RestoreKeyLock reads only configurations gaining a key. Re-expansion must
// preserve every sibling and must not enroll new working keys incidentally.
func RestoreKeyLock(ctx context.Context, before desired.Environment, prior lock.File, lift desired.UnmanagedSet,
	resolver acquisition.Resolver, options Options, limits configdocument.Limits,
) (lock.File, error) {
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	if err := matchKeyRecipes(before, prior, lift); err != nil {
		return lock.File{}, err
	}
	remaining := before.Unmanaged().Without(lift)
	changed := make(map[entity.ID]bool)
	for _, unit := range before.Unmanaged().Without(remaining).Units() {
		row, _ := prior.Locked.ExactSupplySubject(unit.Resource())
		placement, ok := row.AgentConfigPlacement()
		if !ok || !placement.UsesKeyOwnership() || unit.Scope() != placement.Scope() || unit.Target() != placement.Target() {
			return lock.File{}, fmt.Errorf("no active key source for %q at %s/%s", unit.Resource(), unit.Scope(), unit.Target())
		}
		changed[unit.Resource()] = true
	}

	var documents []nativeDocumentInput
	var tasks []sourceTask
	for _, config := range before.AgentConfigs() {
		if !changed[config.ID()] {
			continue
		}
		row, _ := prior.Locked.ExactSupplySubject(config.ID())
		placement, _ := row.AgentConfigPlacement()
		documents = append(documents, nativeDocumentInput{config: config, placement: placement, policy: remaining})
		tasks = append(tasks, newAgentConfigResolveTask(len(tasks), config))
	}

	candidate := prior
	if len(tasks) > 0 {
		if err := limits.Validate(); err != nil {
			return lock.File{}, err
		}
		resolver, err := resolutionSession(resolver)
		if err != nil {
			return lock.File{}, err
		}
		options.Discovery = &DiscoveryRequest{Previous: &prior}
		results, err := resolveInputs(ctx, resolver, tasks, options)
		if err != nil {
			return lock.File{}, err
		}
		if err := firstSourceTaskError(ctx, results); err != nil {
			return lock.File{}, err
		}
		restored, err := lockResolvedNativeDocuments(ctx, documents, results, limits, options)
		if err != nil {
			return lock.File{}, err
		}

		rows := slices.DeleteFunc(prior.Locked.Subjects(), func(row lock.LockedSubjectContract) bool { return changed[row.EntityID()] })
		candidate, err = withKeyEdits(prior.Locked, append(rows, restored...), remaining)
		if err != nil {
			return lock.File{}, err
		}
	}
	if err := checkKeyRestoration(before.Unmanaged(), lift, prior, candidate); err != nil {
		return lock.File{}, err
	}
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	return candidate, nil
}

func checkKeyRestoration(policy, lift desired.UnmanagedSet, prior, candidate lock.File) error {
	var supplied []desired.ManagementUnit
	for _, entry := range lock.BuildDelta(prior, candidate).Entries() {
		id, key, ok := topologyprojection.AgentConfigKeyIdentity(entry.Key)
		if !ok {
			continue
		}
		row, _ := candidate.Locked.ExactSupplySubject(id)
		placement, _ := row.AgentConfigPlacement()
		unit, err := desired.NewManagementUnit(id, placement.Scope(), placement.Target(), key)
		if err != nil {
			return err
		}
		if entry.Status != lock.DeltaStatusUnchanged && (entry.Status != lock.DeltaStatusAdded || !lift.ExcludesExactKey(id, unit.Scope(), unit.Target(), key)) {
			return fmt.Errorf("restoring keys would also change %q in %q; run daem lock", key, id)
		}
		supplied = append(supplied, unit)
	}
	_, err := policy.Lift(lift, supplied)
	return err
}

func matchKeyRecipes(before desired.Environment, prior lock.File, edit desired.UnmanagedSet) error {
	if err := lock.Validate(prior); err != nil {
		return err
	}
	if err := prior.Locked.CheckKeyExclusions(before.Unmanaged()); err != nil {
		return err
	}
	for _, unit := range edit.Units() {
		if unit.Resource().Kind() != entity.KindAgentConfig || unit.Key().IsRoot() {
			return fmt.Errorf("expected an individual configuration key for %q", unit.Resource())
		}
	}

	matched := make(map[entity.ID]bool)
	for _, config := range before.AgentConfigs() {
		if config.Ownership() != agentconfig.OwnershipKeys || before.Unmanaged().ExcludesResource(config.ID(), config.Scope(), config.Target()) {
			continue
		}
		row, _ := prior.Locked.ExactSupplySubject(config.ID())
		placement, _ := row.AgentConfigPlacement()
		expected, err := nativePlacement(config)
		if err != nil {
			return err
		}
		if placement != expected {
			return fmt.Errorf("missing or stale key source for %q; run daem lock", config.ID())
		}
		identity, _ := row.ExactSupply()
		if err := source.ValidateResolutionCorrelation(config.Source(), identity.SourceID(), identity.ResolvedRef()); err != nil {
			return fmt.Errorf("key source for %q: %w", config.ID(), err)
		}
		matched[config.ID()] = true
	}
	for _, row := range prior.Locked.Subjects() {
		if placement, ok := row.AgentConfigPlacement(); ok && placement.UsesKeyOwnership() && !matched[row.EntityID()] {
			return fmt.Errorf("unmatched locked key source %q; run daem lock", row.EntityID())
		}
	}
	return nil
}

func withKeyEdits(prior lock.LockedSection, rows []lock.LockedSubjectContract, policy desired.UnmanagedSet) (lock.File, error) {
	section, err := lock.NewLockedSection(rows, prior.OrderConstraints(), prior.InactiveSkills()...)
	if err != nil {
		return lock.File{}, err
	}
	return lock.NewDiscoveryFile(section, prior.SkillListings(), policy)
}
