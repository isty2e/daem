package managementrelease

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

func (operation *operation) requireStateWritable(ctx context.Context) error {
	if operation.options.RequireControlsWritable == nil {
		return fmt.Errorf("management release State protection was not qualified")
	}
	return operation.options.RequireControlsWritable(ctx, []pathauthority.Exact{operation.release.Owner().StatefileAuthority()})
}

func (operation *operation) inspectStateRelease(ctx context.Context) (inspection recoveryoperation.ManagementReleaseInspection, resultErr error) {
	phase, err := operation.rename.ObserveSettled(ctx, operation.stateDir)
	if err != nil {
		return inspection, err
	}
	inspection.Phase, inspection.Retiring = phase, operation.retiring
	state, err := operation.observeState(ctx)
	if err != nil {
		return inspection, err
	}
	defer func() { resultErr = errors.Join(resultErr, state.close()) }()
	inspection.State, err = operation.stateDecision(phase, state)
	if err != nil {
		return inspection, err
	}
	if inspection.State.Writes() {
		if err := operation.requireStateWritable(ctx); err != nil {
			return inspection, err
		}
	}
	stores, err := operation.bindRegistries()
	if err != nil {
		return inspection, err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	return inspection, stores.qualify(ctx, phase == fileset.CommitPointAfter, operation.retiring)
}

// Only an approved recovery can repair State. Fresh execution and subsequent
// terminal checks must observe a match, even when an image is available.
func (operation *operation) settleStateRelease(ctx context.Context, approved recoveryoperation.ManagementReleaseInspection, filesystem mutationfs.RootedStore, fresh *Progress) (resultErr error) {
	phase := approved.Phase
	if operation.retiring != approved.Retiring || (phase != fileset.CommitPointBefore && phase != fileset.CommitPointAfter) {
		return mutation.StaleSnapshotError{}
	}
	committed := phase == fileset.CommitPointAfter
	stores, err := operation.bindRegistries()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, stores.close()) }()
	if err := stores.qualify(ctx, committed, operation.retiring); err != nil {
		return err
	}
	if fresh == nil && approved.State.Writes() {
		if err := operation.requireStateWritable(ctx); err != nil {
			return err
		}
	}

	if err := operation.confirmReleaseWitness(ctx, phase); err != nil {
		return err
	}
	if fresh == nil {
		if err := operation.applyStateDecision(ctx, approved, filesystem); err != nil {
			return err
		}
	}
	if fresh != nil || approved.State.Writes() {
		if err := operation.confirmState(ctx, phase); err != nil {
			return err
		}
	}
	if committed && !operation.retiring {
		if approved.State.Writes() {
			if err := operation.confirmReleaseWitness(ctx, phase); err != nil {
				return err
			}
		}
		if err := stores.convergeAfterCommit(ctx); err != nil {
			return err
		}
	}

	if err := stores.qualify(ctx, committed, true); err != nil {
		return err
	}
	if err := operation.confirmReleaseWitness(ctx, phase); err != nil {
		return err
	}
	if err := operation.confirmState(ctx, phase); err != nil {
		return err
	}
	if fresh != nil {
		fresh.phase = settled
	}
	return nil
}

func (operation *operation) confirmReleaseWitness(ctx context.Context, phase fileset.CommitPointPhase) error {
	if err := operation.reopen(ctx); err != nil {
		return err
	}
	return operation.rename.ConfirmWitness(ctx, operation.stateDir, phase)
}

func (operation *operation) applyStateDecision(ctx context.Context, approved recoveryoperation.ManagementReleaseInspection, filesystem mutationfs.RootedStore) (resultErr error) {
	state, err := operation.observeState(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, state.close()) }()
	current, err := operation.stateDecision(approved.Phase, state)
	if err != nil {
		return err
	}
	if current != approved.State {
		return mutation.StaleSnapshotError{}
	}
	if !current.Writes() {
		return state.confirm(ctx)
	}

	image := operation.release.RequiredStateImage(approved.Phase == fileset.CommitPointAfter)
	content := operation.source.StateImage(image.Name)
	if state.digest == "" {
		return state.recreate(ctx, filesystem, content)
	}
	_, err = state.replace(ctx, filesystem, content)
	return err
}

func (operation *operation) confirmState(ctx context.Context, phase fileset.CommitPointPhase) (resultErr error) {
	state, err := operation.observeState(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, state.close()) }()
	decision, err := operation.stateDecision(phase, state)
	if err != nil {
		return err
	}
	if decision.Action != recoveryoperation.ConfirmState {
		return fmt.Errorf("management release State no longer matches the required image")
	}
	return state.confirm(ctx)
}
