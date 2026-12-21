package hostmutation

import (
	"context"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
)

type RestorationAction struct {
	survivingMembers    artifact.TreeMembers
	TreeModes           recovery.TreeModes
	Kind                recovery.ActionKind
	Scope               target.Scope
	Destination         string
	ContentPath         string
	BackupPath          string
	BackupHash          string
	BackupKind          string
	BackupWork          workmeasure.ArtifactWork
	BeforePathMode      *recovery.PermissionMode
	BeforePathExisted   bool
	BeforeParentExisted bool
	ExpectedAfter       recovery.ExpectedPathState
	AggregateContract   *aggregate.ProjectionContract
}

type RestorationOwnershipGuard func(context.Context, RestorationAction, mutationnamespace.Destination, recovery.RestorationEffects) error

func ParseRestorationDestination(scope target.Scope, value string) (output.Destination, error) {
	destination, err := output.Parse(value)
	if err != nil {
		return output.Destination{}, fmt.Errorf("recovery destination: %w", err)
	}
	if err := destination.ValidateScope(scope); err != nil {
		return output.Destination{}, fmt.Errorf("recovery destination: %w", err)
	}
	return destination, nil
}

func (action RestorationAction) validateAggregateCorrelation() error {
	if action.ContentPath == "" {
		return fmt.Errorf("rollback stage mixes aggregate and whole-path recovery actions")
	}
	if action.AggregateContract == nil {
		return fmt.Errorf("content path %q has no aggregate contract", action.ContentPath)
	}
	contract := *action.AggregateContract
	if err := contract.Validate(); err != nil {
		return fmt.Errorf("aggregate contract: %w", err)
	}
	address := contract.Address()
	contentPath, err := address.LegacyContentPath()
	if err != nil {
		return err
	}
	document := address.Document()
	if action.Scope != document.Scope() {
		return fmt.Errorf(
			"scope %q does not match aggregate contract scope %q",
			action.Scope,
			document.Scope(),
		)
	}
	if action.Destination != document.AggregateRoot().String() ||
		action.ContentPath != string(contentPath) {
		return fmt.Errorf(
			"aggregate address %q%q does not match contract address %q%q",
			action.Destination,
			action.ContentPath,
			document.AggregateRoot(),
			contentPath,
		)
	}
	return nil
}

// OrderRestorationActions restores providers before switching dependent
// projections and removes newly published paths only after those projections
// no longer reference them. Canonical journal order remains stable within each
// phase.
func OrderRestorationActions(actions []RestorationAction) []RestorationAction {
	pathRestores := make([]RestorationAction, 0, len(actions))
	projectionRestores := make([]RestorationAction, 0, len(actions))
	pathDeletes := make([]RestorationAction, 0, len(actions))
	for _, action := range actions {
		switch {
		case action.ContentPath != "" || action.AggregateContract != nil:
			projectionRestores = append(projectionRestores, action)
		case action.Kind == recovery.ActionKindRestoreWrite:
			pathRestores = append(pathRestores, action)
		default:
			pathDeletes = append(pathDeletes, action)
		}
	}
	ordered := make([]RestorationAction, 0, len(actions))
	ordered = append(ordered, pathRestores...)
	ordered = append(ordered, projectionRestores...)
	ordered = append(ordered, pathDeletes...)
	return ordered
}

func (authority *Restoration) Execute(
	ctx context.Context,
	budget *physicalwork.Budget,
	beforeAction func(int) error,
	ownershipGuard RestorationOwnershipGuard,
	gate applyprogram.VisibilityGate,
) error {
	if authority == nil || authority.operation == nil {
		return fmt.Errorf("recovery restoration stage is unavailable")
	}
	if budget == nil {
		return fmt.Errorf("recovery restoration requires its selected execution allocation")
	}
	for index, entry := range authority.entries {
		if index != entry.members[0].actionIndex {
			continue
		}
		action := entry.members[0].action
		if action.ContentPath != "" {
			if err := authority.executeAggregate(ctx, budget, entry, beforeAction, ownershipGuard, gate); err != nil {
				return err
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if beforeAction != nil {
			if err := beforeAction(index); err != nil {
				return fmt.Errorf("before recovery host action %d: %w", index, err)
			}
		}
		if err := gate.ValidateBefore(ctx); err != nil {
			return fmt.Errorf("validate recovery host action %d authority: %w", index, err)
		}

		destination := entry.destination
		// An existing tree is revalidated after its replacement has been prepared.
		if !(action.Kind == recovery.ActionKindRestoreWrite && action.BackupKind == recovery.PathKindDirectory && entry.stagedState.kind == recovery.PathKindDirectory) {
			if err := refreshStagedRecoveryDestination(ctx, authority, budget, entry); err != nil {
				return fmt.Errorf("validate recovery host action %d baseline: %w", index, err)
			}
		}
		switch action.Kind {
		case recovery.ActionKindRestoreWrite:
			backup, err := authority.sources.For(action.backupRequest(index))
			if err != nil {
				return fmt.Errorf("open backup for %q: %w", action.Destination, err)
			}

			switch action.BackupKind {
			case recovery.PathKindFile:
				fileMode, err := requiredBeforeFileMode(action)
				if err != nil {
					return err
				}
				if entry.stagedState.existed {
					fileMode = entry.stagedState.fileMode
				}
				content, err := backup.ReadFile(ctx)
				if err != nil {
					return fmt.Errorf("read backup for %q: %w", action.Destination, err)
				}
				if ownershipGuard != nil {
					current := aggregate.AbsentDocument()
					var mode *recovery.PermissionMode
					if entry.stagedState.existed {
						if err := admitRecoveryObservation(budget, entry.stagedState.kind, entry.stagedWork); err != nil {
							return err
						}
						baseline, err := entry.backup.ReadFile(ctx, max(int64(1), entry.stagedWork.Bytes()))
						if err != nil {
							return fmt.Errorf("read staged restoration baseline: %w", err)
						}
						current = aggregate.ExistingDocument(baseline)
						mode = recovery.NewPermissionMode(entry.stagedState.fileMode)
					}
					effects, err := recovery.NewFileRestorationEffects(current, mode, aggregate.ExistingDocument(content), recovery.NewPermissionMode(fileMode))
					if err != nil {
						return err
					}
					if err := ownershipGuard(ctx, action.clone(), destination, effects); err != nil {
						return fmt.Errorf("validate recovery host action %d ownership: %w", index, err)
					}
				}
				if err := authority.control.Validate(ctx); err != nil {
					return fmt.Errorf("validate recovery host action %d semantics: %w", index, err)
				}
				entry.attempted = true
				entry.effectState = recoveryFileState(content, fileMode)
				entry.effectKnown = true
				published, err := authority.operation.CommitFileAgainst(
					ctx,
					destination,
					content,
					fileMode,
					entry.stagedState.existed,
					entry.identity,
				)
				entry.publishedFile = published
				if err != nil {
					return fmt.Errorf("restore file %q: %w", action.Destination, err)
				}
			case recovery.PathKindDirectory:
				if ownershipGuard != nil {
					effects, err := recovery.NewWholePathRestorationEffects(entry.stagedState.existed, true)
					if err != nil {
						return err
					}
					if err := ownershipGuard(ctx, action.clone(), destination, effects); err != nil {
						return fmt.Errorf("validate recovery host action %d ownership: %w", index, err)
					}
				}
				if err := authority.control.Validate(ctx); err != nil {
					return fmt.Errorf("validate recovery host action %d semantics: %w", index, err)
				}
				entry.attempted = true
				if err := authority.operation.restoreDirectoryAgainst(
					ctx,
					destination,
					entry.stagedState,
					entry.identity,
					action.survivingMembers,
					func(writer mutationfs.RootedTreeWriter) error {
						hash, err := backup.restoreDirectory(ctx, writer, action.TreeModes)
						if err == nil {
							entry.effectState = recoveryWholePathState{existed: true, kind: recovery.PathKindDirectory, contentHash: string(hash)}
							entry.effectKnown = true
						}
						return err
					},
				); err != nil {
					return fmt.Errorf("restore directory %q: %w", action.Destination, err)
				}
			default:
				return fmt.Errorf("backup kind %q for %q is not supported", action.BackupKind, action.Destination)
			}
		case recovery.ActionKindRestoreDelete:
			if ownershipGuard != nil {
				effects, err := recovery.NewWholePathRestorationEffects(entry.stagedState.existed, false)
				if err != nil {
					return err
				}
				if err := ownershipGuard(ctx, action.clone(), destination, effects); err != nil {
					return fmt.Errorf("validate recovery host action %d ownership: %w", index, err)
				}
			}
			if err := authority.control.Validate(ctx); err != nil {
				return fmt.Errorf("validate recovery host action %d semantics: %w", index, err)
			}
			entry.attempted = true
			entry.effectState = recoveryWholePathState{}
			entry.effectKnown = true
			if err := authority.operation.RemoveAgainst(ctx, destination, entry.identity, entry.stagedState.fileHash()); err != nil {
				return fmt.Errorf("delete restored path %q: %w", action.Destination, err)
			}
		}
		if !entry.effectKnown {
			return fmt.Errorf("recovery action for %q did not produce an exact whole-path postcondition", action.Destination)
		}
		if err := gate.AcceptAfter(ctx); err != nil {
			return fmt.Errorf("accept recovery host action %d visibility: %w", index, err)
		}
	}

	return nil
}

func requiredBeforeFileMode(action RestorationAction) (os.FileMode, error) {
	if action.BeforePathMode == nil {
		return 0, fmt.Errorf("recovery action for %q requires before path mode", action.Destination)
	}
	return action.BeforePathMode.FileMode(), nil
}

func (authority *Restoration) executeAggregate(
	ctx context.Context,
	budget *physicalwork.Budget,
	group *hostRollbackEntry,
	beforeAction func(int) error,
	ownershipGuard RestorationOwnershipGuard,
	gate applyprogram.VisibilityGate,
) error {
	codecs := authority.codecs
	firstIndex, firstAction := group.members[0].actionIndex, group.members[0].action
	baselineWholeState := group.stagedState
	contracts := make([]aggregate.ProjectionContract, 0, len(group.members))
	states := make([]aggregate.ProjectionState, 0, len(group.members))
	for _, member := range group.members {
		index, action := member.actionIndex, member.action
		if err := ctx.Err(); err != nil {
			return err
		}
		if beforeAction != nil {
			if err := beforeAction(index); err != nil {
				return fmt.Errorf("before recovery host action %d: %w", index, err)
			}
		}
		if action.BeforePathExisted != firstAction.BeforePathExisted ||
			action.BeforeParentExisted != firstAction.BeforeParentExisted ||
			action.ExpectedAfter.PathExisted != firstAction.ExpectedAfter.PathExisted {
			return fmt.Errorf(
				"aggregate recovery group for %q has inconsistent document facts",
				firstAction.Destination,
			)
		}
		contract := *action.AggregateContract
		projectionPresent := action.Kind == recovery.ActionKindRestoreWrite
		var projection []byte
		switch action.Kind {
		case recovery.ActionKindRestoreWrite:
			backup, err := authority.sources.For(action.backupRequest(index))
			if err != nil {
				return fmt.Errorf(
					"open projection backup for %q content path %q: %w",
					action.Destination,
					action.ContentPath,
					err,
				)
			}
			projection, err = backup.ReadFile(ctx)
			if err != nil {
				return fmt.Errorf(
					"read projection backup for %q content path %q: %w",
					action.Destination,
					action.ContentPath,
					err,
				)
			}
		case recovery.ActionKindRestoreDelete:
		default:
			return fmt.Errorf(
				"aggregate recovery action %d has unsupported kind %q",
				index,
				action.Kind,
			)
		}
		state, err := aggregate.NewProjectionState(
			contract,
			action.BeforeParentExisted,
			projectionPresent,
			string(projection),
		)
		if err != nil {
			return fmt.Errorf("aggregate recovery action %d baseline: %w", index, err)
		}
		contracts = append(contracts, contract)
		states = append(states, state)
	}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		return fmt.Errorf("aggregate recovery selection: %w", err)
	}
	baseline, err := aggregate.NewSnapshot(firstAction.BeforePathExisted, selection, states)
	if err != nil {
		return fmt.Errorf("aggregate recovery baseline: %w", err)
	}
	codec, ok := codecs.Lookup(selection.CodecContractID())
	if !ok {
		return fmt.Errorf("aggregate recovery codec %q is not admitted", selection.CodecContractID())
	}
	fileMode := aggregate.DocumentFileMode
	if firstAction.BeforePathExisted {
		fileMode, err = requiredBeforeFileMode(firstAction)
		if err != nil {
			return err
		}
	}
	for _, member := range group.members[1:] {
		action := member.action
		if action.BeforePathExisted &&
			(action.BeforePathMode == nil || action.BeforePathMode.FileMode().Perm() != fileMode.Perm()) {
			return fmt.Errorf(
				"aggregate recovery group for %q has inconsistent document mode",
				firstAction.Destination,
			)
		}
	}
	if err := gate.ValidateBefore(ctx); err != nil {
		return fmt.Errorf(
			"validate aggregate recovery group at action %d authority: %w",
			firstIndex,
			err,
		)
	}
	if err := admitRecoveryObservation(
		budget,
		recovery.PathKindFile,
		group.stagedWork,
	); err != nil {
		return fmt.Errorf(
			"admit aggregate recovery baseline observation: %w",
			err,
		)
	}
	if baselineWholeState.existed {
		fileMode = baselineWholeState.fileMode
	}
	var expected aggregate.RenderedDocument
	expectedKnown := false
	published, mutationErr := authority.operation.MutateFile(
		ctx,
		group.destination,
		fileMode,
		!firstAction.ExpectedAfter.PathExisted,
		max(int64(1), group.stagedWork.Bytes()),
		func(existing []byte, mode os.FileMode, identity mutationfs.EntryIdentity) ([]byte, bool, error) {
			exists := identity != nil
			if err := validateRecoveryWholeFileInput(
				firstAction.Destination,
				baselineWholeState,
				existing,
				mode,
				exists,
			); err != nil {
				return nil, true, err
			}
			if exists && !mutationfs.SameEntryObject(group.identity, identity) {
				return nil, true, fmt.Errorf("aggregate recovery document %q changed entry identity after staging", firstAction.Destination)
			}
			for _, member := range group.members {
				if err := validateRecoveryExpectedContentPath(member.action, existing, exists, codecs); err != nil {
					return nil, true, err
				}
			}
			current := aggregate.AbsentDocument()
			if exists {
				current = aggregate.ExistingDocument(existing)
			}
			var currentMode *recovery.PermissionMode
			if exists {
				currentMode = recovery.NewPermissionMode(mode)
				fileMode = mode.Perm()
			}
			rendered, effects, err := recovery.RestoreProjectionDocument(current, currentMode, baseline, recovery.NewPermissionMode(fileMode), codecs)
			if err != nil {
				return nil, true, err
			}
			if ownershipGuard != nil {
				for _, member := range group.members {
					if err := ownershipGuard(ctx, member.action.clone(), group.destination, effects); err != nil {
						return nil, true, fmt.Errorf("validate recovery host action %d ownership: %w", member.actionIndex, err)
					}
				}
			}
			if err := authority.control.Validate(ctx); err != nil {
				return nil, true, fmt.Errorf("validate aggregate recovery group at action %d semantics: %w", firstIndex, err)
			}
			group.attempted = true
			expected = rendered
			expectedKnown = true
			candidate := expected.Document()
			return candidate.Content(), candidate.Exists(), nil
		},
	)
	group.publishedFile = published
	if mutationErr != nil {
		if expectedKnown {
			group.effectState = recoveryDocumentWholeState(expected.Document(), fileMode)
			group.effectKnown = true
		}
		return mutationErr
	}
	expectedWork, err := workmeasure.NewArtifactWork(0, int64(len(expected.Document().Content())))
	if err != nil {
		return err
	}
	if err := admitRecoveryObservation(
		budget,
		recovery.PathKindFile,
		expectedWork,
	); err != nil {
		return fmt.Errorf(
			"admit aggregate recovery postcondition observation: %w",
			err,
		)
	}
	current, _, err := authority.operation.ReadDocument(
		ctx,
		group.destination,
		max(int64(1), expectedWork.Bytes()),
	)
	group.effectState = recoveryDocumentWholeState(expected.Document(), fileMode)
	group.effectKnown = true
	if err != nil {
		return err
	}
	if !current.Equal(expected.Document()) {
		return fmt.Errorf("aggregate recovery document postcondition failed")
	}
	postSnapshot, failure := codec.Read(current, selection)
	if failure != nil {
		return failure
	}
	if !postSnapshot.Equal(expected.Expected()) {
		return fmt.Errorf("aggregate recovery selected postcondition failed")
	}
	if err := gate.AcceptAfter(ctx); err != nil {
		return fmt.Errorf(
			"accept aggregate recovery group at action %d visibility: %w",
			firstIndex,
			err,
		)
	}
	return nil
}
