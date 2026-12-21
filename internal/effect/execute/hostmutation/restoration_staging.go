package hostmutation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/supply/artifact"
)

const (
	recoveryBaselineObservationAccesses = 3
	recoveryHostMutationAccesses        = 4
	recoveryRollbackObservationAccesses = 3
	recoveryRollbackMutationAccesses    = 4
	recoveryPostconditionAccesses       = 2
	recoveryHostDestinationAccesses     = recoveryBaselineObservationAccesses +
		recoveryHostMutationAccesses +
		recoveryRollbackObservationAccesses +
		recoveryRollbackMutationAccesses +
		recoveryPostconditionAccesses
)

type hostRollbackEntry struct {
	// A document has one publication and one compensation, even when several
	// selected values in it need separate validation.
	members          []rollbackStageAction
	destination      mutationnamespace.Destination
	maximumFileBytes int64
	backupPath       string
	backup           RollbackBackup
	identity         mutationfs.EntryIdentity
	stagedState      recoveryWholePathState
	stagedWork       workmeasure.ArtifactWork
	rollbackLimits   map[string]workmeasure.ArtifactWork
	effectState      recoveryWholePathState
	publishedFile    mutationfs.EntryIdentity
	effectKnown      bool
	attempted        bool
}

type rollbackStageAction struct {
	actionIndex int
	action      RestorationAction
}

type recoveryWholePathState struct {
	existed     bool
	kind        string
	contentHash string
	fileMode    os.FileMode
}

func (state recoveryWholePathState) sameContent(other recoveryWholePathState) bool {
	return state.existed == other.existed && state.kind == other.kind && state.contentHash == other.contentHash
}

func (state recoveryWholePathState) fileHash() artifact.ContentHash {
	if state.kind != recovery.PathKindFile {
		return ""
	}
	return artifact.ContentHash(state.contentHash)
}

type recoveryGeneralPathReservation struct {
	budget *physicalwork.Budget
}

func (reservation recoveryGeneralPathReservation) AdmitPathComponents(count int) error {
	return reservation.budget.ReserveGeneralPathComponents(count)
}

func reserveRecoveryHostExecution(
	authority *Restoration,
	destination mutationnamespace.Destination,
	baseline *hostRollbackEntry,
	actions []rollbackStageAction,
) error {
	if authority == nil || authority.original == nil ||
		baseline == nil || !destination.IsRooted() {
		return fmt.Errorf("recovery host execution reservation requires bounded destination authority")
	}
	reservation := recoveryGeneralPathReservation{budget: authority.original}
	for range recoveryHostDestinationAccesses {
		if err := authority.operation.destinations.ReserveDestinationAccess(destination, reservation); err != nil {
			return fmt.Errorf("reserve recovery host destination access: %w", err)
		}
	}

	if baseline.stagedState.existed {
		for range 2 {
			if err := reserveRecoveryObservation(
				authority.original,
				baseline.stagedState.kind,
				baseline.stagedWork,
			); err != nil {
				return err
			}
		}
	} else if actions[0].action.ContentPath != "" {
		// Restoring selected values probes the root even when staging found no file.
		if err := reserveRecoveryObservation(authority.original, recovery.PathKindFile, workmeasure.ArtifactWork{}); err != nil {
			return err
		}
	}

	effectKinds := make(map[string]workmeasure.ArtifactWork)
	for _, action := range actions {
		kind, work, present, err := recoveryActionMaximumWork(action.action, baseline.maximumFileBytes)
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		effectKinds[kind] = maximumRecoveryArtifactWork(effectKinds[kind], work)
	}
	for kind, work := range effectKinds {
		// One postcondition read is used only by aggregate documents. Reserving it
		// for every group keeps the certificate independent of branch order.
		if err := reserveRecoveryObservation(authority.original, kind, work); err != nil {
			return err
		}
	}

	// A failed or indeterminate mutation can leave either the staged baseline or
	// any admitted effect kind visible. Reserve one fresh rollback observation
	// for every structurally possible kind before the first host effect.
	if baseline.stagedState.existed {
		kind := baseline.stagedState.kind
		effectKinds[kind] = maximumRecoveryArtifactWork(effectKinds[kind], baseline.stagedWork)
	}
	baseline.rollbackLimits = effectKinds
	for kind, work := range baseline.rollbackLimits {
		if err := reserveRecoveryObservation(authority.original, kind, work); err != nil {
			return err
		}
		if kind == recovery.PathKindDirectory && baseline.stagedState.kind == recovery.PathKindDirectory {
			// Compensation also verifies the live tree just before retiring it.
			if err := reserveRecoveryObservation(authority.original, kind, work); err != nil {
				return err
			}
		}
	}
	return nil
}

func recoveryActionMaximumWork(
	action RestorationAction,
	maximumDocumentBytes int64,
) (string, workmeasure.ArtifactWork, bool, error) {
	if action.ContentPath != "" {
		maximumBytes := maximumDocumentBytes
		if !action.BeforePathExisted {
			maximumBytes = 0
		}
		work, err := workmeasure.NewArtifactWork(0, maximumBytes)
		return recovery.PathKindFile, work, true, err
	}
	switch action.Kind {
	case recovery.ActionKindRestoreDelete:
		return "", workmeasure.ArtifactWork{}, false, nil
	case recovery.ActionKindRestoreWrite:
		return action.BackupKind, action.BackupWork, true, nil
	default:
		return "", workmeasure.ArtifactWork{}, false, fmt.Errorf(
			"recovery action %q has no execution work model",
			action.Kind,
		)
	}
}

func reserveRecoveryObservation(
	budget *physicalwork.Budget,
	kind string,
	work workmeasure.ArtifactWork,
) error {
	switch kind {
	case recovery.PathKindFile:
		return budget.ReserveGeneralFileObservation(work)
	case recovery.PathKindDirectory:
		return budget.ReserveGeneralDirectoryObservation(work)
	default:
		return fmt.Errorf("recovery observation kind %q is unsupported", kind)
	}
}

func admitRecoveryObservation(
	budget *physicalwork.Budget,
	kind string,
	work workmeasure.ArtifactWork,
) error {
	if budget == nil {
		return fmt.Errorf("general recovery execution budget is unavailable")
	}
	switch kind {
	case recovery.PathKindFile:
		readerBytes := max(int64(1), work.Bytes())
		readerWork, err := workmeasure.NewArtifactWork(0, readerBytes)
		if err != nil {
			return err
		}
		return budget.AdmitIndeterminateTreeWork(work, readerWork)
	case recovery.PathKindDirectory:
		readerWork, err := workmeasure.NewArtifactWork(work.Entries()+1, work.Bytes())
		if err != nil {
			return err
		}
		return budget.AdmitIndeterminateDirectoryWork(work, readerWork)
	default:
		return fmt.Errorf("recovery observation kind %q is unsupported", kind)
	}
}

func recoveryTraversalLimits(work workmeasure.ArtifactWork) (mutationfs.TreeTraversalLimits, error) {
	return mutationfs.NewTreeTraversalLimits(
		work.Entries(),
		recovery.MaximumArtifactTreeDepth,
		work.Bytes(),
	)
}

func maximumRecoveryArtifactWork(
	left workmeasure.ArtifactWork,
	right workmeasure.ArtifactWork,
) workmeasure.ArtifactWork {
	work, err := workmeasure.NewArtifactWork(
		max(left.Entries(), right.Entries()),
		max(left.Bytes(), right.Bytes()),
	)
	if err != nil {
		panic(err)
	}
	return work
}

func (authority *Restoration) stage(ctx context.Context, actions []RestorationAction) (resultErr error) {
	scratch, err := CreateRollbackScratch(authority.operation.filesystem)
	if err != nil {
		return err
	}
	authority.scratch = scratch
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, scratch.Abort(context.WithoutCancel(ctx), authority.scratchArtifacts()))
		}
	}()

	authority.entries = make([]*hostRollbackEntry, len(actions))
	groups := make(map[string][]rollbackStageAction, len(actions))
	destinations := make([]mutationnamespace.Destination, 0, len(actions))
	for index, action := range actions {
		logical, err := ParseRestorationDestination(action.Scope, action.Destination)
		if err != nil {
			return err
		}
		destination, err := authority.operation.destinations.Resolve(action.Scope, logical)
		if err != nil {
			return err
		}
		if !destination.IsRooted() {
			return fmt.Errorf("rollback destination is invalid")
		}
		key := destination.HostPath()
		if len(groups[key]) == 0 {
			destinations = append(destinations, destination)
		}
		groups[key] = append(groups[key], rollbackStageAction{actionIndex: index, action: action.clone()})
	}
	for index, destination := range destinations {
		group := groups[destination.HostPath()]
		entry, err := stageRootedRollbackDestinations(ctx, authority, destination, group, index)
		if err != nil {
			return err
		}
		for _, member := range group {
			authority.entries[member.actionIndex] = entry
		}
	}

	return scratch.PrepareCleanup(ctx, authority.original, authority.scratchArtifacts())
}

func (authority *Restoration) scratchArtifacts() []ScratchArtifact {
	artifacts := make([]ScratchArtifact, 0, len(authority.entries))
	for i, entry := range authority.entries {
		if entry != nil && i == entry.members[0].actionIndex && entry.stagedState.existed {
			artifacts = append(artifacts, ScratchArtifact{Path: entry.backupPath, Work: entry.stagedWork})
		}
	}
	return artifacts
}

func (authority *Restoration) Restore(ctx context.Context, budget *physicalwork.Budget, gate applyprogram.VisibilityGate) error {
	if authority == nil || authority.operation == nil {
		return nil
	}
	if budget == nil {
		return fmt.Errorf("recovery restoration requires its selected execution allocation")
	}
	var failures []error
	// Preserve reverse action order, restoring each physical path at its last member.
	for index, entry := range slices.Backward(authority.entries) {
		if !entry.attempted || index != entry.members[len(entry.members)-1].actionIndex {
			continue
		}
		if err := gate.ValidateBefore(ctx); err != nil {
			failures = append(failures, fmt.Errorf("validate recovery rollback authority: %w", err))
			continue
		}
		if err := authority.restoreGroup(ctx, budget, entry); err != nil {
			failures = append(failures, err)
			continue
		}
		if err := gate.AcceptAfter(ctx); err != nil {
			failures = append(failures, fmt.Errorf("accept recovery rollback visibility: %w", err))
		}
	}
	return errors.Join(failures...)
}

func (authority *Restoration) restoreGroup(
	ctx context.Context,
	budget *physicalwork.Budget,
	baseline *hostRollbackEntry,
) error {
	current, identity, err := observeRecoveryWholePathState(
		ctx,
		authority,
		budget,
		baseline.destination,
		baseline.maximumFileBytes,
		baseline.rollbackLimits,
	)
	if err != nil {
		return fmt.Errorf(
			"rollback destination %q changed outside the recovery attempt: %w",
			baseline.destination.Logical(),
			err,
		)
	}
	if current.sameContent(baseline.stagedState) {
		return nil
	}
	if !baseline.effectKnown || !current.sameContent(baseline.effectState) ||
		(current.kind == recovery.PathKindFile && !mutationfs.SameEntryObject(baseline.publishedFile, identity)) {
		return fmt.Errorf("rollback destination %q changed outside the recovery attempt", baseline.destination.Logical())
	}
	if !baseline.stagedState.existed {
		if err := authority.control.Validate(ctx); err != nil {
			return fmt.Errorf("validate recovery compensation semantics: %w", err)
		}
		if err := authority.operation.RemoveAgainst(ctx, baseline.destination, identity, current.fileHash()); err != nil {
			return fmt.Errorf("rollback remove %q: %w", baseline.destination.Logical(), err)
		}
		return nil
	}
	switch baseline.stagedState.kind {
	case recovery.PathKindFile:
		if err := admitRecoveryObservation(
			budget,
			baseline.stagedState.kind,
			baseline.stagedWork,
		); err != nil {
			return err
		}
		content, err := baseline.backup.ReadFile(ctx, max(int64(1), baseline.stagedWork.Bytes()))
		if err != nil {
			return fmt.Errorf("read rollback file for %q: %w", baseline.destination.Logical(), err)
		}
		if err := authority.control.Validate(ctx); err != nil {
			return fmt.Errorf("validate recovery compensation semantics: %w", err)
		}
		mode := baseline.stagedState.fileMode
		if current.kind == recovery.PathKindFile {
			mode = current.fileMode
		}
		if _, err := authority.operation.CommitFileAgainst(
			ctx,
			baseline.destination,
			content,
			mode,
			current.existed,
			identity,
		); err != nil {
			return fmt.Errorf("rollback restore file %q: %w", baseline.destination.Logical(), err)
		}
	case recovery.PathKindDirectory:
		if err := admitRecoveryObservation(
			budget,
			baseline.stagedState.kind,
			baseline.stagedWork,
		); err != nil {
			return err
		}
		if err := authority.control.Validate(ctx); err != nil {
			return fmt.Errorf("validate recovery compensation semantics: %w", err)
		}
		if err := authority.operation.restoreDirectoryAgainst(
			ctx,
			baseline.destination,
			current,
			identity,
			baseline.members[0].action.survivingMembers,
			func(writer mutationfs.RootedTreeWriter) error {
				return baseline.backup.CopyDirectory(ctx, writer, baseline.stagedWork)
			},
		); err != nil {
			return fmt.Errorf("rollback restore directory %q: %w", baseline.destination.Logical(), err)
		}
	default:
		return fmt.Errorf("rollback kind %q for %q is not supported", baseline.stagedState.kind, baseline.destination.Logical())
	}
	return nil
}
