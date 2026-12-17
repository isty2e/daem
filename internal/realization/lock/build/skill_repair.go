package build

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/realization/lock"
	skillcompat "github.com/isty2e/daem/internal/supply/compat/skill"
	skillrecipe "github.com/isty2e/daem/internal/supply/compat/skill/recipe"
	skillrepair "github.com/isty2e/daem/internal/supply/compat/skill/repair"
	resourcetopology "github.com/isty2e/daem/internal/topology/resource"
)

func verifyRetainedSkill(ctx context.Context, input skillLockAssemblyInput, supply lock.LockedSubjectContract) (resultErr error) {
	value := input.value
	identity, view, err := input.artifact.exactArtifact(value.ID())
	if err != nil {
		return err
	}
	if recipe, repaired := supply.RepairRecipe(); repaired {
		if !identity.Equal(recipe.Input()) {
			return fmt.Errorf("skill %q: source differs from the locked repair input", value.ID().Name())
		}
		replayed, err := skillrepair.Replay(ctx, recipe, view)
		if err != nil {
			return fmt.Errorf("replay skill %q: %w", value.ID().Name(), err)
		}
		defer func() { resultErr = errors.Join(resultErr, replayed.Release()) }()

		identity = replayed.Identity()
		view, err = replayed.View()
		if err != nil {
			return err
		}
	}

	expected, _ := supply.ExactSupply()
	if !identity.Equal(expected) {
		return fmt.Errorf("skill %q: result differs from locked supply", value.ID().Name())
	}
	if err := skillcompat.ValidateSkillArtifact(ctx, view, identity.SourceID()); err != nil {
		return err
	}
	if err := validateSkillTargetPolicies(ctx, view, identity.SourceID(), value); err != nil {
		return err
	}
	return view.Verify(ctx, identity)
}

func lockRepairedSkill(
	ctx context.Context,
	input skillLockAssemblyInput,
) (locked lock.LockedSubjectContract, resultErr error) {
	value := input.value
	inputIdentity, inputView, err := input.artifact.exactArtifact(value.ID())
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("lock skill %q: %w", value.ID().Name(), err)
	}
	result, err := skillrepair.Repair(
		ctx,
		inputIdentity,
		inputView,
		value.InstallName(),
		value.Targets(),
		input.additionalRepairTargets...,
	)
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("repair skill %q: %w", value.ID().Name(), err)
	}
	defer func() {
		if releaseErr := result.Release(); releaseErr != nil {
			resultErr = errors.Join(
				resultErr,
				fmt.Errorf("release repaired skill %q: %w", value.ID().Name(), releaseErr),
			)
		}
	}()

	repairedView, err := result.View()
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("access repaired skill %q: %w", value.ID().Name(), err)
	}
	repairedIdentity := result.Identity()
	if err := skillcompat.ValidateSkillArtifact(ctx, repairedView, repairedIdentity.SourceID()); err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("validate repaired skill %q: %w", value.ID().Name(), err)
	}
	if err := validateSkillTargetPolicies(ctx, repairedView, repairedIdentity.SourceID(), value); err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("validate repaired skill %q: %w", value.ID().Name(), err)
	}
	if err := repairedView.Verify(ctx, repairedIdentity); err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("verify repaired skill %q before locking: %w", value.ID().Name(), err)
	}

	var (
		derivation   lock.DerivationContract
		repairRecipe *skillrecipe.Recipe
	)
	recipe, repaired := result.Recipe()
	if repaired {
		derivation, err = lock.NewDeterministicTransformDerivation(lock.DeterministicTransform{
			InputIdentity:          inputIdentity,
			RecipeHash:             recipe.Hash(),
			AlgorithmID:            skillrecipe.DerivationAlgorithmID,
			AlgorithmVersion:       fmt.Sprintf("v%d", recipe.Version()),
			ExecutionDomain:        skillrecipe.DerivationExecutionDomain,
			ExpectedOutputIdentity: repairedIdentity,
		})
		if err != nil {
			return lock.LockedSubjectContract{}, fmt.Errorf("lock repaired skill %q derivation: %w", value.ID().Name(), err)
		}
		repairRecipe = &recipe
	} else {
		if !repairedIdentity.Equal(inputIdentity) {
			return lock.LockedSubjectContract{}, fmt.Errorf("repair skill %q changed artifact without a canonical recipe", value.ID().Name())
		}
		derivation, err = lock.NewDirectResolutionDerivation(repairedIdentity)
		if err != nil {
			return lock.LockedSubjectContract{}, fmt.Errorf("lock unchanged skill %q derivation: %w", value.ID().Name(), err)
		}
	}
	correlation, err := skillSetMemberCorrelation(input.skillSetDeclaration)
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("lock repaired skill %q correlation: %w", value.ID().Name(), err)
	}
	subjectID, err := resourcetopology.Subject(value.ID())
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("lower repaired skill %q topology: %w", value.ID().Name(), err)
	}
	locked, err = lock.NewExactSupplySubjectContract(lock.ExactSupplySubjectInput{
		EntityID:                  value.ID(),
		SubjectID:                 subjectID,
		ExactSupply:               repairedIdentity,
		Derivation:                derivation,
		RepairRecipe:              repairRecipe,
		SkillSetMemberCorrelation: correlation,
	})
	if err != nil {
		return lock.LockedSubjectContract{}, fmt.Errorf("lock repaired skill %q: %w", value.ID().Name(), err)
	}
	return locked, nil
}
