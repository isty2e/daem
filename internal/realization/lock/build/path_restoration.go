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
	remaining, err := before.Unmanaged().Lift(lift, expanded.PathRecipeUnits())
	if err != nil {
		return lock.File{}, err
	}

	changed := make(map[entity.ID]bool)
	for _, unit := range before.Unmanaged().Without(remaining).Units() {
		changed[unit.Resource()] = true
	}
	if len(changed) == 0 {
		return prior, nil
	}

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
				if git, ok := value.Source().Git(); ok && !git.Ref().IsCommit() {
					return lock.File{}, fmt.Errorf("skill %q has no recorded group listing revision; explicitly select a version", value.ID().Name())
				}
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

	options.Discovery = &DiscoveryRequest{Previous: &prior}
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
	return withPathEdits(prior, section)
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

	results, err := resolveInputs(ctx, resolver, tasks, options)
	if err != nil {
		return nil, err
	}
	if err := firstSourceTaskError(ctx, results); err != nil {
		return nil, err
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
