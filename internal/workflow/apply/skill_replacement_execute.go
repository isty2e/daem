package apply

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/execute/controlentry"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/target"
)

func (r *selectedSkillRepair) journal(id string, current durable.Snapshot, codec durable.SnapshotEncoder) (journalrecord.Skill, error) {
	placements := make([]journalrecord.SkillPlacement, 0, len(r.plans))
	for _, plan := range r.plans {
		placements = append(placements, plan.Placement())
	}
	return journalrecord.NewSkill(id, current, r.successor, placements, codec)
}

// Require the physical registry exclusion for both project and global roots.
// Directory ownership does not permit clobbering a different workspace's alias.
func (p commandPlan) requireReplacementWriteExclusion(ctx context.Context, outputs []ReplacementOutput) error {
	registry, err := ownershipstore.ReadProtectionRegistryBounded(ctx, p.context.Paths.OwnershipRegistryPath, physicalwork.MaximumPhysicalPathDepth, p.context.physicalBudget)
	if err != nil {
		return err
	}
	var observations []mutation.DirectoryEntryAuthorityObservation
	var exact []pathauthority.Exact
	var missing []pathauthority.Provisional
	for _, o := range outputs {
		observation, err := mutation.ObserveDirectoryEntryAuthorityBounded(o.File, physicalwork.MaximumPhysicalPathDepth, p.context.physicalBudget)
		if err != nil {
			return err
		}
		observations = append(observations, observation)
		if v, ok := observation.Exact(); ok {
			if o.Scope == target.ScopeGlobal {
				if err := registry.RequireActiveWholePath(p.assessment.Owner.Key(), v); err != nil {
					return err
				}
			}
			exact = append(exact, v)
		} else if v, ok := observation.Provisional(); ok {
			if o.Scope == target.ScopeGlobal {
				return fmt.Errorf("global selected path has no exact placement")
			}
			missing = append(missing, v)
		} else {
			return fmt.Errorf("skill placement has no qualified namespace")
		}
	}
	scope, err := recoverygate.DocumentScopeForObservations(observations)
	if err != nil {
		return err
	}
	if err = scope.RequireWritable(registry); err != nil {
		return err
	}
	return registry.RequireWriteExclusion(p.assessment.Owner.Key(), nil, exact, nil, missing)
}

type selectedRepairEffect interface {
	Execute(context.Context, journalinventory.ActiveJournal) error
	RequirePublished(context.Context) error
}
type selectedRepairRecord interface {
	OperationID() string
	RequireTerminalState(durable.Snapshot, durable.SnapshotEncoder, bool) error
}
type repairRetirement interface {
	Complete(context.Context, func(context.Context) error) error
	Close() error
}

func checkSelectedPathWrites(ctx context.Context, p commandPlan, outputs []ReplacementOutput) error {
	return p.requireReplacementWriteExclusion(ctx, outputs)
}

type selectedRepairBatch[P selectedRepairEffect, R selectedRepairRecord, T repairRetirement] struct {
	plans       []P
	outputs     []ReplacementOutput
	successor   durable.Snapshot
	journal     func(string, durable.Snapshot, durable.SnapshotEncoder) (R, error)
	capture     func(context.Context, journalpublication.Paths, R, *rootedpath.EntryAuthority, *physicalwork.Budget) (journalinventory.ActiveJournal, error)
	retire      func(context.Context, journalinventory.ActiveJournal, *physicalwork.Budget, mutationfs.RootedStore, durable.SnapshotCodec) (T, error)
	checkWrites func(context.Context, commandPlan, []ReplacementOutput) error
}

func (r *selectedSkillRepair) batch() selectedRepairBatch[skillrepair.Plan, journalrecord.Skill, *recoveryoperation.SelectedRetirement] {
	return selectedRepairBatch[skillrepair.Plan, journalrecord.Skill, *recoveryoperation.SelectedRetirement]{
		r.plans, r.outputs, r.successor, r.journal,
		func(ctx context.Context, paths journalpublication.Paths, record journalrecord.Skill, authority *rootedpath.EntryAuthority, budget *physicalwork.Budget) (journalinventory.ActiveJournal, error) {
			return journalpublication.CaptureSkill(ctx, paths, record, journalpublication.SkillPublicationOptions{OperationAuthority: authority, Filesystem: storagecommit.Adapter{}, Budget: budget, Plans: r.plans})
		}, recoveryoperation.PrepareSkillRetirement, checkSelectedPathWrites,
	}
}

func (p commandPlan) repairJournalPaths() journalpublication.Paths {
	return journalpublication.Paths{RecoveryDir: p.context.Paths.RecoveryDir, StatefilePath: p.context.Paths.StatefilePath, ManifestRoot: p.context.Paths.ManifestRoot, DataDir: p.context.Paths.DataDir}
}

func executeSelectedReplacement[P selectedRepairEffect, R selectedRepairRecord, T repairRetirement](ctx context.Context, p commandPlan, repair selectedRepairBatch[P, R, T], leases *mutation.LeaseSet, guard applyExecutionGuard, options ExecuteOptions, markAttempt func()) (count int, retErr error) {
	for _, o := range repair.outputs {
		if o.Action != "current" {
			count++
		}
	}
	if count == 0 {
		return 0, nil
	}
	paths := p.context.Paths
	budget := p.context.physicalBudget
	fs := storagecommit.Adapter{}
	_, codec, physical, err := nativePersistenceCodecs(ctx)
	if err != nil {
		return 0, err
	}
	physical, err = p.context.PersistenceEpoch.PhysicalStateCodec(physical)
	if err != nil {
		return 0, err
	}
	before := p.assessment.CurrentState
	afterBytes, err := physical.EncodeState(repair.successor)
	if err != nil {
		return 0, err
	}
	record, err := repair.journal(journalpublication.OperationID(time.Now()), before, codec)
	if err != nil {
		return 0, err
	}
	phase, err := physicalwork.NewTraversalPhase(budget)
	if err != nil {
		return 0, err
	}
	var journal controlentry.JournalEntries
	if err = journal.Bind(p.projectRoot, paths.ManifestRoot, filepath.Join(paths.RecoveryDir, record.OperationID()), phase); err != nil {
		return 0, err
	}
	defer func() { retErr = journal.CloseInto(retErr) }()
	state, err := controlentry.BindStatefileEntry(p.projectRoot, paths.ManifestRoot, paths.StatefilePath, fs, phase, budget)
	if err != nil {
		return 0, err
	}
	defer func() { retErr = errors.Join(retErr, state.Close()) }()

	validate := func(ctx context.Context, published bool) error {
		if _, err := p.barrier.ExistingStateDir(ctx); err != nil {
			return err
		}
		if err := guard.requireDeclarationsCurrent(ctx, "selected replacement"); err != nil {
			return err
		}
		if _, err := projectRootFingerprint(p); err != nil {
			return err
		}
		matches, err := leases.DomainsMatchCurrent(ctx)
		if err != nil {
			return err
		}
		if !matches {
			return ErrReplacementPlanChanged
		}
		if err = repair.checkWrites(ctx, p, repair.outputs); err != nil {
			return err
		}
		snapshot, err := state.Read(ctx, physical, budget)
		if err != nil {
			return err
		}
		return record.RequireTerminalState(snapshot, codec, published)
	}
	accept := func() error {
		ok, err := leases.AcceptVisibilityChanges(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return ErrReplacementPlanChanged
		}
		return nil
	}
	if err = validate(ctx, false); err != nil {
		return 0, err
	}
	if err = p.barrier.Validate(ctx); err != nil {
		return 0, err
	}

	events := executionevent.NewEmitter(options.ExecuteEvents, count)
	events.Emit(executionevent.JournalCaptureStarted, executionevent.StageJournalCapture, nil, nil)
	markAttempt()
	journalPaths := p.repairJournalPaths()
	active, err := repair.capture(ctx, journalPaths, record, journal.Directory(), budget)
	if err != nil {
		return 0, err
	}
	// Once active, only this exact record can authorize recovery. On failure do
	// not clean it up or overwrite a member whose live state is unrecognized.
	defer func() {
		if retErr != nil {
			retErr = fmt.Errorf("selected replacement: inspect daem recover before retrying: %w", retErr)
		}
	}()
	events.Emit(executionevent.JournalCaptured, executionevent.StageJournalCapture, nil, nil)
	if err = accept(); err != nil {
		return 0, err
	}
	retirement, err := repair.retire(ctx, active, budget, fs, codec)
	if err != nil {
		return 0, err
	}
	defer func() { retErr = errors.Join(retErr, retirement.Close()) }()
	for i, plan := range repair.plans {
		if err = validate(ctx, false); err != nil {
			return 0, err
		}
		if err = plan.Execute(ctx, active); err != nil {
			return 0, err
		}
		if err = accept(); err != nil {
			return 0, err
		}
		if repair.outputs[i].Action != "current" {
			events.Emit(executionevent.ActionDone, executionevent.StageAction, nil, nil)
		}
	}
	verifyMembers := func(ctx context.Context) error {
		for _, plan := range repair.plans {
			if err := plan.RequirePublished(ctx); err != nil {
				return err
			}
		}
		return nil
	}
	if err = verifyMembers(ctx); err != nil {
		return 0, err
	}
	if err = validate(ctx, false); err != nil {
		return 0, err
	}
	if !repair.successor.Equal(before) {
		events.Emit(executionevent.StatefileWriteStarted, executionevent.StageStatefileWrite, nil, nil)
		outcome := state.Commit(ctx, afterBytes, 0o600)
		if !outcome.Committed() {
			return 0, outcome.Failure()
		}
		if err = accept(); err != nil {
			return 0, err
		}
		events.Emit(executionevent.StatefileWritten, executionevent.StageStatefileWrite, nil, nil)
	}
	err = retirement.Complete(ctx, func(ctx context.Context) error {
		if err := validate(ctx, true); err != nil {
			return err
		}
		return verifyMembers(ctx)
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
