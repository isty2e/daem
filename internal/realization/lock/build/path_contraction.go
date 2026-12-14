package build

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/supply/source"
)

// ContractPathLock applies additional instruction and skill exclusions to a
// prior lock without acquiring sources. The environment is the unexpanded
// declaration before the edit. Other families pass through unchanged.
func ContractPathLock(before desired.Environment, prior lock.File, exclude desired.UnmanagedSet) (lock.File, error) {
	for _, unit := range exclude.Units() {
		if !realization.HasDirectPathUses(unit.Resource()) {
			return lock.File{}, fmt.Errorf("cannot contract %q as an instruction or skill", unit.Resource())
		}
	}
	if err := lock.Validate(prior); err != nil {
		return lock.File{}, err
	}

	children, err := prior.Locked.SkillSetChildren(before.Skills(), before.SkillSets(), before.Unmanaged())
	if err != nil {
		return lock.File{}, err
	}
	expanded, err := before.WithGeneratedSkills(children)
	if err != nil {
		return lock.File{}, err
	}

	// Match every old path and source, including those about to disappear.
	// Otherwise an exclusion could hide a prior edit or erase an orphaned pin.
	var subjects []lock.LockedSubjectContract
	for _, row := range prior.Locked.Subjects() {
		if !realization.HasDirectPathUses(row.EntityID()) {
			subjects = append(subjects, row)
		}
	}
	accounted := len(subjects)
	inactive := prior.Locked.InactiveSkills()

	skills, err := expanded.ManagedSkills()
	if err != nil {
		return lock.File{}, err
	}
	for _, value := range skills {
		paths, err := refine.SkillPathProjections(value)
		if err != nil {
			return lock.File{}, err
		}
		supply, err := matchPathSupply(prior.Locked, value.ID(), value.Source(), paths)
		if err != nil {
			return lock.File{}, err
		}
		if _, repaired := supply.RepairRecipe(); repaired && !value.CompatRepair() {
			return lock.File{}, fmt.Errorf("skill %q no longer permits the locked repair", value.ID().Name())
		}
		accounted += 1 + len(paths)

		active, keep, err := exclude.ManagedSkill(value)
		if err != nil {
			return lock.File{}, err
		}
		if !keep {
			if member, ok := supply.SkillSetMemberCorrelation(); ok {
				inactive = append(inactive, lock.InactiveSkill{ID: value.ID(), Declaration: member.DeclarationIdentity()})
			}
			continue
		}
		paths, err = refine.SkillPathProjections(active)
		if err != nil {
			return lock.File{}, err
		}
		subjects = append(subjects, supply)
		subjects = append(subjects, paths...)
	}

	instructions, err := expanded.ManagedInstructions()
	if err != nil {
		return lock.File{}, err
	}
	for _, value := range instructions {
		paths, err := refine.InstructionsPathProjections(value)
		if err != nil {
			return lock.File{}, err
		}
		supply, err := matchPathSupply(prior.Locked, value.ID(), value.Source(), paths)
		if err != nil {
			return lock.File{}, err
		}
		if use, ok := supply.ExactFileUse(); !ok || use.Scope() != value.Scope() || use.Executable() {
			return lock.File{}, fmt.Errorf("instructions %q do not match the locked file use", value.ID().Name())
		}
		accounted += 1 + len(paths)

		active, keep, err := exclude.ManagedInstruction(value)
		if err != nil {
			return lock.File{}, err
		}
		if !keep {
			continue
		}
		paths, err = refine.InstructionsPathProjections(active)
		if err != nil {
			return lock.File{}, err
		}
		subjects = append(subjects, supply)
		subjects = append(subjects, paths...)
	}

	if accounted != prior.Locked.Len() {
		return lock.File{}, fmt.Errorf("lock contains instruction or skill subjects outside the active recipes")
	}
	section, err := lock.NewLockedSection(subjects, prior.Locked.OrderConstraints(), inactive...)
	if err != nil {
		return lock.File{}, err
	}
	return lock.File{Version: lock.CurrentVersion, Locked: section}, nil
}

func matchPathSupply(
	prior lock.LockedSection,
	id entity.ID,
	declared source.Source,
	paths []lock.LockedSubjectContract,
) (lock.LockedSubjectContract, error) {
	supply, ok := prior.ExactSupplySubject(id)
	if !ok {
		return lock.LockedSubjectContract{}, fmt.Errorf("missing locked source for %q", id)
	}
	identity, _ := supply.ExactSupply()
	if err := source.ValidateResolutionCorrelation(declared, identity.SourceID(), identity.ResolvedRef()); err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("locked source for %q: %w", id, err)
	}
	for _, expected := range paths {
		current, found := prior.Subject(expected.SubjectID())
		if !found || !current.Equal(expected) {
			return lock.LockedSubjectContract{}, fmt.Errorf("missing or stale locked placement %q", expected.SubjectID())
		}
	}
	return supply, nil
}
