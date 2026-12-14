package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
)

// RestorePathLock lifts exact instruction and skill exclusions in a candidate
// lock. Pass the unexpanded declaration from before the edit. Only resources
// gaining consumers need an input, even when several share a group or source.
func RestorePathLock(
	ctx context.Context,
	before desired.Environment,
	prior lock.File,
	lift desired.UnmanagedSet,
	resolver acquisition.Resolver,
	options Options,
) (lock.File, error) {
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	expanded, err := matchedPathRecipes(before, prior)
	if err != nil {
		return lock.File{}, err
	}
	changed, err := restoredResources(expanded, lift)
	if err != nil {
		return lock.File{}, err
	}
	if len(changed) == 0 {
		return prior, nil
	}

	remaining := before.Unmanaged().Without(lift)
	inactive := prior.Locked.InactiveSkills()
	members := make(map[entity.ID]skill.SkillSetDeclarationIdentity)
	for _, member := range inactive {
		if changed[member.ID] {
			members[member.ID] = member.Declaration
		}
	}

	var skills []lockableSkill
	for _, value := range expanded.Skills() {
		if changed[value.ID()] {
			entry := lockableSkill{Resource: value}
			if declaration, ok := members[value.ID()]; ok {
				entry.SkillSetDeclaration = &declaration
			}
			skills = append(skills, entry)
		}
	}
	skills, _, err = activeLockableSkills(skills, remaining)
	if err != nil {
		return lock.File{}, err
	}

	var notes []instructions.Instructions
	for _, value := range expanded.Instructions() {
		if !changed[value.ID()] {
			continue
		}
		active, _, err := remaining.ManagedInstruction(value)
		if err != nil {
			return lock.File{}, err
		}
		notes = append(notes, active)
	}

	rows, err := restorePathSubjects(ctx, prior.Locked, skills, notes, resolver, options)
	if err != nil {
		return lock.File{}, err
	}
	subjects := slices.DeleteFunc(prior.Locked.Subjects(), func(row lock.LockedSubjectContract) bool {
		return changed[row.EntityID()]
	})
	inactive = slices.DeleteFunc(inactive, func(member lock.InactiveSkill) bool { return changed[member.ID] })
	section, err := lock.NewLockedSection(append(subjects, rows...), prior.Locked.OrderConstraints(), inactive...)
	if err != nil {
		return lock.File{}, err
	}
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	return lock.File{Version: lock.CurrentVersion, Locked: section}, nil
}

func restoredResources(expanded desired.Environment, lift desired.UnmanagedSet) (map[entity.ID]bool, error) {
	supplied := make(map[desired.ManagementUnit]bool)
	for _, unit := range expanded.PathRecipeUnits() {
		supplied[unit] = true
	}
	changed := make(map[entity.ID]bool)
	for _, unit := range lift.Units() {
		if !supplied[unit] {
			return nil, fmt.Errorf("no instruction or skill recipe supplies %q at scope %s for %s", unit.Resource(), unit.Scope(), unit.Target())
		}
		if expanded.Unmanaged().Resolve(unit, true) == desired.ManagementUnmanaged {
			changed[unit.Resource()] = true
		}
	}
	return changed, nil
}

func restorePathSubjects(
	ctx context.Context,
	prior lock.LockedSection,
	skills []lockableSkill,
	notes []instructions.Instructions,
	resolver acquisition.Resolver,
	options Options,
) ([]lock.LockedSubjectContract, error) {
	resolver, err := resolutionSession(resolver)
	if err != nil {
		return nil, err
	}
	tasks := make([]sourceTask, 0, len(skills)+len(notes))
	for i, entry := range skills {
		tasks = append(tasks, newSkillResolveTask(i, entry))
	}
	for i, value := range notes {
		tasks = append(tasks, newInstructionsResolveTask(i, value))
	}

	reads := make(map[entity.ID]acquisition.LockedRead)
	for i, task := range tasks {
		if supply, ok := prior.ExactSupplySubject(task.entityID); ok {
			identity, _ := supply.ExactSupply()
			read, err := acquisition.ReadForComparison(task.sourceSpec, identity)
			if err != nil {
				return nil, err
			}
			reads[task.entityID] = read
			tasks[i].sourceSpec = read.Requested()
		}
	}

	results, err := sourceTaskResults(ctx, resolver, tasks, options)
	if err != nil {
		return nil, err
	}
	if err := firstSourceTaskError(ctx, results); err != nil {
		return nil, err
	}
	for i := range results {
		result := &results[i]
		if read, retained := reads[result.task.entityID]; retained {
			result.task.sourceSpec = read.Declared()
			result.resolution, err = read.Correlate(result.resolution)
		} else if i < len(skills) && skills[i].SkillSetDeclaration != nil {
			// A previously inactive member has a name, not a pinned child
			// address. Pin just this child without rediscovering the group.
			result.task.sourceSpec, result.resolution, err = result.resolution.AtRevision(result.task.sourceSpec)
		}
		if err != nil {
			return nil, result.task.wrapSourceError(err)
		}
	}

	skillInputs, err := newSkillLockAssemblyInputs(skills, results[:len(skills)])
	if err != nil {
		return nil, err
	}
	instructionInputs, err := newInstructionLockAssemblyInputs(notes, results[len(skills):])
	if err != nil {
		return nil, err
	}
	rows, err := lockResolvedSkills(ctx, skillInputs, prior, options)
	if err != nil {
		return nil, err
	}
	files, err := lockResolvedInstructions(ctx, instructionInputs, prior, options)
	if err != nil {
		return nil, err
	}
	return append(rows, files...), nil
}
